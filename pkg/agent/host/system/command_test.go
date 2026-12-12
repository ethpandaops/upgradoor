package system

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// Only the closed set of programs runs.
func TestCommandAllowed(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{"dpkg-query", []string{"-W"}, true},
		{"dpkg", []string{"--print-architecture"}, true},
		{"apt-get", []string{"update"}, true},
		{"systemctl", []string{"reboot"}, true},
		{"systemctl", []string{"is-active", "actions.runner.ethpandaops.sync-test-ci-1.service"}, true},
		{"systemctl", []string{"is-active", "getty@tty1.service"}, true},

		{"systemctl", nil, false},
		{"systemctl", []string{"poweroff"}, false},
		{"systemctl", []string{"reboot", "--force"}, false},
		{"systemctl", []string{"stop", "docker"}, false},
		{"systemctl", []string{"is-active"}, false},
		{"systemctl", []string{"is-active", "--user"}, false},
		{"systemctl", []string{"is-active", "actions.runner.*"}, false},
		{"systemctl", []string{"is-active", "a.service", "b.service"}, false},
		{"systemctl", []string{"is-active", "a b"}, false},
		{"sh", []string{"-c", "id"}, false},
		{"bash", nil, false},
		{"/usr/bin/apt-get", []string{"update"}, false},
		{"../bin/sh", nil, false},
		{"apt", []string{"install", "x"}, false},
		{"apt-cache", []string{"policy", "docker-ce"}, false},
		{"uname", []string{"-r"}, false},
		{"reboot", nil, false},
		{"", nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name+" "+strings.Join(tt.args, " "), func(t *testing.T) {
			assert.Equal(t, tt.want, commandAllowed(tt.name, tt.args))
		})
	}
}

func TestExecRunnerRefusesOtherCommands(t *testing.T) {
	marker := t.TempDir() + "/ran"

	for _, cmd := range [][]string{
		{"sh", "-c", "touch " + marker},
		{"touch", marker},
		{"/bin/touch", marker},
		{"systemctl", "poweroff"},
		{"systemctl", "reboot", "--force"},
	} {
		_, err := execRunner{}.Run(t.Context(), cmd[0], cmd[1:]...)
		require.ErrorIs(t, err, errCommandNotAllowed, "%v", cmd)

		var cmdErr *commandError

		require.ErrorAs(t, err, &cmdErr)
		assert.Equal(t, cmd[0], cmdErr.Name)
	}

	_, err := os.Stat(marker)
	require.ErrorIs(t, err, os.ErrNotExist)
}

// Skipped where dpkg does not exist.
func TestExecRunnerRunsDpkg(t *testing.T) {
	if _, err := lookupCommand(cmdDpkg); err != nil {
		t.Skip("dpkg not found")
	}

	out, err := execRunner{}.Run(t.Context(), cmdDpkg, "--print-architecture")
	require.NoError(t, err)
	assert.Regexp(t, `^[a-z0-9]+\n$`, string(out))

	t.Run("failure carries exit code and output", func(t *testing.T) {
		_, err := execRunner{}.Run(t.Context(), cmdDpkg, "--no-such-option")

		var cmdErr *commandError

		require.ErrorAs(t, err, &cmdErr)
		assert.Positive(t, cmdErr.ExitCode)
		assert.Zero(t, cmdErr.Signal)
		assert.Contains(t, cmdErr.Output, "no-such-option")
		assert.Contains(t, err.Error(), "dpkg --no-such-option: exit status")
		assert.Contains(t, err.Error(), "output: ")

		var exitErr *exec.ExitError

		require.ErrorAs(t, err, &exitErr)
	})

	t.Run("cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := execRunner{}.Run(ctx, cmdDpkg, "--print-architecture")
		require.ErrorIs(t, err, context.Canceled)
	})
}

func TestLookupCommandIgnoresPath(t *testing.T) {
	// A program of the right name early in PATH is not picked up.
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(dir+"/dpkg", []byte("#!/bin/sh\necho hijacked\n"), 0o755))
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	path, err := lookupCommand(cmdDpkg)
	if err != nil {
		t.Skip("dpkg not found")
	}

	assert.NotContains(t, path, dir)

	out, err := execRunner{}.Run(t.Context(), cmdDpkg, "--print-architecture")
	require.NoError(t, err)
	assert.NotContains(t, string(out), "hijacked")

	_, err = lookupCommand("no-such-program-anywhere")
	require.ErrorIs(t, err, exec.ErrNotFound)
}

func TestCommandErrorMessage(t *testing.T) {
	err := &commandError{
		Name: "apt-get", Args: []string{"install", "docker-ce"}, ExitCode: 100,
		Err: errors.New("exit status 100"), Output: "\nE: Broken packages\n",
	}

	assert.Equal(t, "apt-get install docker-ce: exit status 100; output: E: Broken packages",
		err.Error())

	err.Output = ""
	assert.Equal(t, "apt-get install docker-ce: exit status 100", err.Error())
}

// Command output is bounded.
func TestExecuteHead(t *testing.T) {
	t.Parallel()

	seq, err := lookupCommand("seq")
	if err != nil {
		t.Skip("no seq on this machine")
	}

	// More output than the head: the program is stopped, the lines are whole.
	start := time.Now()
	out, more, err := execute(t.Context(), seq, "seq", []string{"1", "100000000"}, 1000)
	require.NoError(t, err)
	assert.True(t, more)
	assert.Less(t, time.Since(start), 5*time.Second, "not run to its end")
	assert.LessOrEqual(t, len(out), 1000)
	assert.True(t, strings.HasPrefix(string(out), "1\n2\n3\n"))
	assert.True(t, strings.HasSuffix(string(out), "\n"))

	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	assert.Equal(t, strconv.Itoa(len(lines)), lines[len(lines)-1], "no line is cut or missing")

	// Less than the head: all of it.
	out, more, err = execute(t.Context(), seq, "seq", []string{"1", "3"}, 1000)
	require.NoError(t, err)
	assert.False(t, more)
	assert.Equal(t, "1\n2\n3\n", string(out))

	// A line longer than the head cannot be returned.
	_, _, err = execute(t.Context(), seq, "seq", []string{"1000000", "1000009"}, 4)
	require.ErrorContains(t, err, "a line of the output exceeds 4 bytes")

	// A cancelled caller is an error, also with a full head.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, _, err = execute(ctx, seq, "seq", []string{"1", "100000000"}, 1000)
	require.ErrorIs(t, err, context.Canceled)
}

func TestOutputBuffers(t *testing.T) {
	tail := &tailBuffer{limit: 8}
	for _, chunk := range []string{"abc", "defgh", "ij", "0123456789abcdef", "Z"} {
		n, err := tail.Write([]byte(chunk))
		require.NoError(t, err)
		assert.Equal(t, len(chunk), n)
	}

	assert.Equal(t, "9abcdefZ", tail.String())

	capped := &cappedBuffer{limit: 5}

	n, err := capped.Write([]byte("abc"))
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	assert.False(t, capped.truncated)

	n, err = capped.Write([]byte("defg"))
	require.NoError(t, err)
	assert.Equal(t, 4, n, "writes never fail, so the program is not blocked")
	assert.True(t, capped.truncated)

	_, err = capped.Write([]byte("more"))
	require.NoError(t, err)
	assert.Equal(t, "abcde", capped.buf.String())
}

// An action runs without a shell around it, by its argv, until it exits or
// its timeout passes; the result keeps the tail of the combined output.
func TestRunAction(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}

	long := strings.Repeat("x", protocol.MaxActionOutput) + "tail"

	tests := []struct {
		name    string
		argv    []string
		timeout time.Duration
		want    protocol.ActionResult
	}{
		{
			name: "success", argv: []string{sh, "-c", "echo out; echo err >&2"}, timeout: time.Minute,
			want: protocol.ActionResult{ExitCode: 0, Output: "out\nerr\n"},
		},
		{
			name: "exit code", argv: []string{sh, "-c", "echo locked >&2; exit 3"}, timeout: time.Minute,
			want: protocol.ActionResult{ExitCode: 3, Output: "locked\n"},
		},
		{
			name: "timeout", argv: []string{sh, "-c", "echo started; exec sleep 30"}, timeout: 200 * time.Millisecond,
			want: protocol.ActionResult{ExitCode: -1, Output: "started\n", TimedOut: true},
		},
		{
			name: "output tail", argv: []string{sh, "-c", "printf %s " + long}, timeout: time.Minute,
			want: protocol.ActionResult{ExitCode: 0, Output: long[len(long)-protocol.MaxActionOutput:]},
		},
		{
			name: "no shell", argv: []string{sh, "-c", "echo $0", "a;b"}, timeout: time.Minute,
			want: protocol.ActionResult{ExitCode: 0, Output: "a;b\n"},
		},
		{
			name: "relative program", argv: []string{"sh", "-c", "true"}, timeout: time.Minute,
			want: protocol.ActionResult{ExitCode: -1, Output: errCommandNotAllowed.Error()},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RunAction(t.Context(), tt.argv, tt.timeout)
			assert.Equal(t, tt.want, got)
		})
	}
}

// A check keeps the exit code and the first line of the standard output.
func TestRunCheck(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}

	type result struct {
		code     int
		line     string
		timedOut bool
		err      bool
	}

	tests := []struct {
		name    string
		argv    []string
		timeout time.Duration
		want    result
	}{
		{"idle", []string{sh, "-c", "echo err >&2"}, time.Minute, result{}},
		{"busy", []string{sh, "-c", "echo err >&2; printf ' job 42 \\nmore'; exit 1"}, time.Minute,
			result{code: 1, line: "job 42"}},
		{"head only", []string{sh, "-c", "head -c 100000 /dev/zero | tr '\\0' x; exit 2"}, time.Minute,
			result{code: 2, line: strings.Repeat("x", protocol.MaxCheckText)}},
		{"timeout", []string{sh, "-c", "echo started; exec sleep 30"}, 200 * time.Millisecond,
			result{code: -1, line: "started", timedOut: true}},
		{"relative program", []string{"sh", "-c", "true"}, time.Minute, result{code: -1, err: true}},
		{"missing program", []string{"/nonexistent/check"}, time.Minute, result{code: -1, err: true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, line, timedOut, err := RunCheck(t.Context(), tt.argv, tt.timeout)
			assert.Equal(t, tt.want, result{code: code, line: line, timedOut: timedOut, err: err != nil})
		})
	}
}

// Skipped where systemd does not run.
func TestUnitActive(t *testing.T) {
	if _, err := lookupCommand(cmdSystemctl); err != nil {
		t.Skip("systemctl not found")
	}

	if _, err := os.Stat("/run/systemd/system"); err != nil {
		t.Skip("systemd is not running")
	}

	active, state, err := UnitActive(t.Context(), "upgradoor-no-such-unit.service")
	require.NoError(t, err)
	assert.False(t, active)
	assert.Equal(t, "inactive", state)

	_, _, err = UnitActive(t.Context(), "-h")
	require.ErrorIs(t, err, errCommandNotAllowed)
}
