package host

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// Each status file is read on its own: a good one is compacted, every other
// one says why it cannot be shown, and none keeps the others from being read.
func TestStatusFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))

		return path
	}

	written := time.Date(2026, 12, 16, 8, 29, 41, 0, time.UTC)
	good := write("good.json", "{\n  \"phase\": \"idle\",\n  \"attempt\": 0\n}\n")
	require.NoError(t, os.Chtimes(good, written, written))

	fifo := filepath.Join(dir, "fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o644))

	files := newStatusFiles(map[string]string{
		"good":    good,
		"missing": filepath.Join(dir, "missing.json"),
		"broken":  write("broken.json", `{"phase": `),
		"array":   write("array.json", `["idle"]`),
		"large":   write("large.json", `{"x":"`+strings.Repeat("a", protocol.MaxStatusFileSize)+`"}`),
		"fifo":    fifo,
	}).StatusFiles()

	require.Len(t, files, 6)

	byName := make(map[string]protocol.StatusFile, len(files))
	for _, f := range files {
		byName[f.Name] = f
	}

	assert.Equal(t, []string{"array", "broken", "fifo", "good", "large", "missing"},
		[]string{files[0].Name, files[1].Name, files[2].Name, files[3].Name, files[4].Name, files[5].Name})

	assert.Equal(t, protocol.StatusFile{Name: "good", Content: []byte(`{"phase":"idle","attempt":0}`), ModTime: written},
		byName["good"])

	for name, want := range map[string]string{
		"missing": "no such file or directory",
		"broken":  "invalid JSON",
		"array":   "not a JSON object",
		"large":   "larger than 16384 bytes",
		"fifo":    "not a regular file",
	} {
		assert.Nil(t, byName[name].Content, name)
		assert.Contains(t, byName[name].Error, want, name)
	}

	assert.Nil(t, newStatusFiles(nil).StatusFiles(), "nothing configured, nothing sent")
}
