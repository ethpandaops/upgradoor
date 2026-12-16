package host

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/ethpandaops/upgradoor/pkg/agent/plan"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// statusFiles reads the configured status files.
type statusFiles struct {
	paths map[string]string
	names []string
}

func newStatusFiles(paths map[string]string) statusFiles {
	return statusFiles{paths: maps.Clone(paths), names: slices.Sorted(maps.Keys(paths))}
}

// StatusFiles implements Host.
func (s statusFiles) StatusFiles() []protocol.StatusFile {
	if len(s.names) == 0 {
		return nil
	}

	out := make([]protocol.StatusFile, 0, len(s.names))
	for _, name := range s.names {
		out = append(out, readStatusFile(name, s.paths[name]))
	}

	return out
}

// readStatusFile reads one status file. The file is opened without blocking
// and without following a symbolic link, and read only when the opened file
// is a regular one with one name: a FIFO or a device in its place, even one
// swapped in at any moment, cannot block or flood the agent, and a link
// cannot point the agent, which runs as root, at a file only root may read.
func readStatusFile(name, path string) protocol.StatusFile {
	out := protocol.StatusFile{Name: name}

	modTime, raw, err := readRegular(path, protocol.MaxStatusFileSize+1)
	if err == nil {
		out.ModTime = modTime
		out.Content, err = protocol.StatusContent(raw)
	}

	if err != nil {
		out.Content, out.Error = nil, plan.Line(err.Error())
	}

	return out
}

// readRegular reads up to n bytes of a regular file, and its modification
// time. One byte more than a bound tells a file that is too large.
func readRegular(path string, n int64) (time.Time, []byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)

	switch {
	case errors.Is(err, syscall.ELOOP):
		return time.Time{}, nil, errors.New("a symbolic link")
	case err != nil:
		return time.Time{}, nil, err
	}

	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return time.Time{}, nil, err
	}

	if !info.Mode().IsRegular() {
		return time.Time{}, nil, errors.New("not a regular file")
	}

	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink != 1 {
		return time.Time{}, nil, errors.New("more than one name (hard link)")
	}

	raw, err := io.ReadAll(io.LimitReader(f, n))
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("read %s: %w", path, err)
	}

	return info.ModTime().UTC(), raw, nil
}
