package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Bounds of SyncRequest.StatusFiles.
const (
	// MaxStatusFiles bounds the number of status files.
	MaxStatusFiles = 4
	// MaxStatusFileSize bounds the size of one status file, in bytes.
	MaxStatusFileSize = 16 << 10
)

// StatusFile is one status file of the host: a small JSON object that a
// program on the host writes, such as a deployment daemon saying what it
// applied. The agent forwards it as it is and acts on nothing of it.
type StatusFile struct {
	// Name is the file's name in the agent configuration.
	Name string `json:"name"`
	// Content is the file's JSON object, compacted; absent with Error.
	Content json.RawMessage `json:"content,omitempty"`
	// ModTime is when the file was last written; zero when it cannot be
	// read.
	ModTime time.Time `json:"modTime"`
	// Error says why the file cannot be shown: it is missing, cannot be
	// read, is too large or holds no JSON object. At most MaxCheckText
	// bytes.
	Error string `json:"error,omitempty"`
}

// StatusContent returns raw as the compacted JSON object a StatusFile
// carries, or why it is not one.
func StatusContent(raw []byte) (json.RawMessage, error) {
	if len(raw) > MaxStatusFileSize {
		return nil, fmt.Errorf("larger than %d bytes", MaxStatusFileSize)
	}

	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}

	if buf.Len() == 0 || buf.Bytes()[0] != '{' {
		return nil, errors.New("not a JSON object")
	}

	return buf.Bytes(), nil
}
