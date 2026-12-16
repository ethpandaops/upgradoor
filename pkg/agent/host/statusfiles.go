package host

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"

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

// readStatusFile reads one status file. Only a regular file is opened, so a
// FIFO or a device in its place cannot block or flood the agent.
func readStatusFile(name, path string) protocol.StatusFile {
	out := protocol.StatusFile{Name: name}

	info, err := os.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a regular file")
	}

	var raw []byte

	if err == nil {
		out.ModTime = info.ModTime().UTC()
		// One byte more than the bound tells a file that is too large.
		raw, err = readAtMost(path, protocol.MaxStatusFileSize+1)
	}

	if err == nil {
		out.Content, err = protocol.StatusContent(raw)
	}

	if err != nil {
		out.Content, out.Error = nil, plan.Line(err.Error())
	}

	return out
}

// readAtMost reads up to n bytes of a file.
func readAtMost(path string, n int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	defer func() { _ = f.Close() }()

	raw, err := io.ReadAll(io.LimitReader(f, n))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	return raw, nil
}
