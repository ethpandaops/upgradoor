package resources

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

const (
	pathStat      = "/proc/stat"
	pathLoadavg   = "/proc/loadavg"
	pathMeminfo   = "/proc/meminfo"
	pathMountinfo = "/proc/self/mountinfo"
)

// cpuTimes are the aggregate CPU counters of /proc/stat in clock ticks.
type cpuTimes struct {
	busy, total uint64
}

// readCPU reads the cores, the load and the busy share since the previous
// reading.
func (s *sampler) readCPU(out *protocol.CPUStats) error {
	raw, err := os.ReadFile(s.path(pathStat))
	if err != nil {
		return fmt.Errorf("read stat: %w", err)
	}

	times, cores, err := parseStat(raw)
	if err != nil {
		return err
	}

	out.Cores = cores

	if prev := s.cpu; prev.total > 0 && times.total > prev.total && times.busy >= prev.busy {
		busy := round1(float64(times.busy-prev.busy) / float64(times.total-prev.total) * 100)
		out.Busy = &busy
	}

	s.cpu = times

	raw, err = os.ReadFile(s.path(pathLoadavg))
	if err != nil {
		return fmt.Errorf("read loadavg: %w", err)
	}

	load, err := parseLoadavg(raw)
	out.Load1, out.Load5, out.Load15 = load[0], load[1], load[2]

	return err
}

// parseStat reads the aggregate "cpu" line of /proc/stat and counts the
// per-CPU lines. Busy is everything but idle and iowait; guest time is
// already part of user time.
func parseStat(raw []byte) (cpuTimes, int, error) {
	var (
		times cpuTimes
		found bool
		cores int
	)

	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 || !strings.HasPrefix(fields[0], "cpu") {
			continue
		}

		if fields[0] != "cpu" {
			cores++

			continue
		}

		if len(fields) < 9 {
			return cpuTimes{}, 0, errors.New("parse stat: short cpu line")
		}

		for i, f := range fields[1:9] {
			v, err := strconv.ParseUint(f, 10, 64)
			if err != nil {
				return cpuTimes{}, 0, fmt.Errorf("parse stat: %w", err)
			}

			times.total += v

			// idle and iowait
			if i != 3 && i != 4 {
				times.busy += v
			}
		}

		found = true
	}

	if !found {
		return cpuTimes{}, 0, errors.New("parse stat: no cpu line")
	}

	return times, cores, nil
}

// parseLoadavg reads the 1, 5 and 15 minute load averages of /proc/loadavg.
func parseLoadavg(raw []byte) ([3]float64, error) {
	var load [3]float64

	fields := strings.Fields(string(raw))
	if len(fields) < len(load) {
		return load, errors.New("parse loadavg: short")
	}

	for i := range load {
		v, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			return [3]float64{}, fmt.Errorf("parse loadavg: %w", err)
		}

		load[i] = v
	}

	return load, nil
}

// readMemory reads /proc/meminfo.
func (s *sampler) readMemory(out *protocol.MemoryStats) error {
	raw, err := os.ReadFile(s.path(pathMeminfo))
	if err != nil {
		return fmt.Errorf("read meminfo: %w", err)
	}

	*out = parseMeminfo(raw)

	return nil
}

// parseMeminfo reads the memory and swap totals of /proc/meminfo, in bytes.
func parseMeminfo(raw []byte) protocol.MemoryStats {
	var (
		out      protocol.MemoryStats
		swapFree uint64
	)

	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		key, rest, ok := strings.Cut(scanner.Text(), ":")
		if !ok {
			continue
		}

		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}

		v, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}

		if len(fields) > 1 && fields[1] == "kB" {
			v *= 1024
		}

		switch key {
		case "MemTotal":
			out.Total = v
		case "MemAvailable":
			out.Available = v
		case "SwapTotal":
			out.SwapTotal = v
		case "SwapFree":
			swapFree = v
		}
	}

	out.SwapUsed = out.SwapTotal - min(swapFree, out.SwapTotal)

	return out
}

// readDisks reads the filesystems of /proc/self/mountinfo that diskMounts
// keeps; a mount point statfs cannot read is left out. The largest
// MaxDisks are kept, sorted by mount point.
func (s *sampler) readDisks() ([]protocol.DiskStats, error) {
	raw, err := os.ReadFile(s.path(pathMountinfo))
	if err != nil {
		return nil, fmt.Errorf("read mountinfo: %w", err)
	}

	mounts := diskMounts(raw)
	out := make([]protocol.DiskStats, 0, len(mounts))

	for _, mount := range mounts {
		var st syscall.Statfs_t
		if err := syscall.Statfs(s.path(mount), &st); err != nil || st.Blocks == 0 {
			continue
		}

		size := uint64(st.Bsize)
		out = append(out, protocol.DiskStats{
			Mount:     mount,
			Total:     st.Blocks * size,
			Used:      (st.Blocks - min(st.Bfree, st.Blocks)) * size,
			Available: st.Bavail * size,
		})
	}

	slices.SortStableFunc(out, func(a, b protocol.DiskStats) int { return cmp.Compare(b.Total, a.Total) })
	out = out[:min(len(out), protocol.MaxDisks)]
	slices.SortFunc(out, func(a, b protocol.DiskStats) int { return strings.Compare(a.Mount, b.Mount) })

	return out, nil
}

// diskMounts are the mount points of the writable block-backed filesystems
// of a mountinfo: a source below /dev/ and a superblock that is not
// read-only. Pseudo filesystems (proc, tmpfs, overlay, nsfs, fuse, ...) have
// no such source. Of the mounts of one device the shortest mount point is
// kept. The result is sorted.
func diskMounts(raw []byte) []string {
	byDevice := make(map[string]string, 8)

	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		// id parent major:minor root mount options [optional...] - type source super
		fields := strings.Fields(scanner.Text())

		sep := slices.Index(fields, "-")
		if sep < 6 || len(fields) < sep+4 {
			continue
		}

		source, super := fields[sep+2], fields[sep+3]
		if !strings.HasPrefix(source, "/dev/") || slices.Contains(strings.Split(super, ","), "ro") {
			continue
		}

		mount := unescapeMount(fields[4])
		if prev, ok := byDevice[source]; !ok || len(mount) < len(prev) || (len(mount) == len(prev) && mount < prev) {
			byDevice[source] = mount
		}
	}

	out := make([]string, 0, len(byDevice))
	for _, mount := range byDevice {
		out = append(out, mount)
	}

	slices.Sort(out)

	return out
}

// unescapeMount undoes the octal escapes of a mountinfo path (\040 for a
// space, \011, \012, \134).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}

	var b strings.Builder

	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))

				i += 3

				continue
			}
		}

		b.WriteByte(s[i])
	}

	return b.String()
}
