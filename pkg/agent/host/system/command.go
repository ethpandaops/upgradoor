package system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// The closed set of programs; the runner refuses everything else.
const (
	cmdDpkgQuery = "dpkg-query"
	cmdDpkg      = "dpkg"
	cmdAptGet    = "apt-get"
	cmdSystemctl = "systemctl"
)

const (
	// maxCommandStdout bounds the captured standard output of one command.
	maxCommandStdout = 64 << 20
	// maxCommandErrorOutput is how much combined output a failed command's error keeps.
	maxCommandErrorOutput = 8 << 10
	// commandWaitDelay is how long a cancelled command gets after SIGTERM before it is killed.
	commandWaitDelay = 10 * time.Second
)

// commandDirs are searched, in order, for the programs; the agent's PATH is not.
var commandDirs = []string{"/usr/bin", "/usr/sbin", "/bin", "/sbin"}

// commandEnv is the whole environment of every command.
var commandEnv = []string{
	"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
	"LC_ALL=C",
	"LANG=C",
	"DEBIAN_FRONTEND=noninteractive",
	"APT_LISTCHANGES_FRONTEND=none",
}

// errCommandNotAllowed is returned for a command outside the closed set.
var errCommandNotAllowed = errors.New("system: command not allowed")

// commandRunner runs a program with an argument vector, never through a
// shell, and returns its standard output; a failure is a *commandError.
type commandRunner interface {
	// Run runs one of the fixed programs.
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
	// RunHead runs one of the fixed programs and stops it once it wrote
	// limit bytes: out is then the complete lines of those, and more is true.
	RunHead(ctx context.Context, limit int, name string, args ...string) (out []byte, more bool, err error)
	// Exec runs a configured command: argv[0] is the program's path.
	Exec(ctx context.Context, argv []string) ([]byte, error)
}

// commandError describes a command that failed.
type commandError struct {
	Name string
	Args []string
	// ExitCode is the exit status, or -1 when the program did not exit by itself.
	ExitCode int
	// Signal is the signal that ended the program, if any.
	Signal syscall.Signal
	// Output is the tail of the combined standard output and error.
	Output string
	Err    error
}

// Error implements error.
func (e *commandError) Error() string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s: %v", strings.Join(append([]string{e.Name}, e.Args...), " "), e.Err)

	if out := strings.TrimSpace(e.Output); out != "" {
		b.WriteString("; output: ")
		b.WriteString(out)
	}

	return b.String()
}

// Unwrap returns the underlying error.
func (e *commandError) Unwrap() error {
	return e.Err
}

// commandAllowed reports whether name with args is inside the closed set.
// systemctl is limited to "systemctl reboot" and "systemctl is-active
// <unit>", journalctl to the reads of journalArgs.
func commandAllowed(name string, args []string) bool {
	switch name {
	case cmdDpkgQuery, cmdDpkg, cmdAptGet:
		return true
	case cmdSystemctl:
		return slices.Equal(args, []string{"reboot"}) ||
			(len(args) == 2 && args[0] == "is-active" && ValidUnit(args[1]))
	case cmdJournalctl:
		return journalAllowed(args)
	default:
		return false
	}
}

// execRunner is the commandRunner used outside tests.
type execRunner struct{}

var _ commandRunner = execRunner{}

// Run implements commandRunner.
func (r execRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	out, _, err := r.RunHead(ctx, 0, name, args...)

	return out, err
}

// RunHead implements commandRunner; without a limit it is Run.
func (execRunner) RunHead(
	ctx context.Context, limit int, name string, args ...string,
) (out []byte, more bool, err error) {
	fail := func(err error) *commandError {
		return &commandError{Name: name, Args: args, ExitCode: -1, Err: err}
	}

	if !commandAllowed(name, args) {
		return nil, false, fail(errCommandNotAllowed)
	}

	path, err := lookupCommand(name)
	if err != nil {
		return nil, false, fail(err)
	}

	return execute(ctx, path, name, args, limit)
}

// Exec implements commandRunner.
func (execRunner) Exec(ctx context.Context, argv []string) ([]byte, error) {
	if len(argv) == 0 || !filepath.IsAbs(argv[0]) {
		return nil, &commandError{Name: strings.Join(argv, " "), ExitCode: -1, Err: errCommandNotAllowed}
	}

	out, _, err := execute(ctx, argv[0], argv[0], argv[1:], 0)

	return out, err
}

// execute runs the program at path; name and args are for the error. With
// head above zero the program is stopped once it wrote head bytes, and the
// complete lines of those are returned with more set.
func execute(
	ctx context.Context, path, name string, args []string, head int,
) (out []byte, more bool, err error) {
	fail := func(err error) *commandError {
		return &commandError{Name: name, Args: args, ExitCode: -1, Err: err}
	}

	if err = ctx.Err(); err != nil {
		return nil, false, fail(err)
	}

	cctx, stop := context.WithCancel(ctx)
	defer stop()

	var (
		stdout   = &cappedBuffer{limit: maxCommandStdout}
		first    = &headBuffer{limit: head, stop: stop}
		combined = &tailBuffer{limit: maxCommandErrorOutput}
	)

	cmd := exec.CommandContext(cctx, path, args...)
	cmd.Env = commandEnv
	cmd.Stdout = &teeWriter{stdout, combined}
	cmd.Stderr = combined
	cmd.WaitDelay = commandWaitDelay
	cmd.Cancel = func() error {
		return cmd.Process.Signal(syscall.SIGTERM)
	}

	if head > 0 {
		cmd.Stdout = first
	}

	err = cmd.Run()

	// Stopped on purpose: how the program ended does not matter.
	if first.full && ctx.Err() == nil {
		out = first.buf.Bytes()

		end := bytes.LastIndexByte(out, '\n')
		if end < 0 {
			return nil, false, fail(fmt.Errorf("a line of the output exceeds %d bytes", head))
		}

		return out[:end+1], true, nil
	}

	if err != nil {
		cerr := fail(err)
		cerr.Output = combined.String()

		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			cerr.ExitCode = exitErr.ExitCode()

			if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				cerr.Signal = ws.Signal()
			}
		}

		if ctxErr := ctx.Err(); ctxErr != nil {
			cerr.Err = fmt.Errorf("%w (%w)", ctxErr, err)
		}

		return nil, false, cerr
	}

	if head > 0 {
		return first.buf.Bytes(), false, nil
	}

	if stdout.truncated {
		return nil, false, fail(fmt.Errorf("output exceeds %d bytes", maxCommandStdout))
	}

	return stdout.buf.Bytes(), false, nil
}

// lookupCommand finds one of the fixed programs in the fixed directories.
func lookupCommand(name string) (string, error) {
	for _, dir := range commandDirs {
		path := filepath.Join(dir, name)

		info, err := os.Stat(path)
		if err != nil || info.IsDir() || info.Mode().Perm()&0o111 == 0 {
			continue
		}

		return path, nil
	}

	return "", fmt.Errorf("%w in %s", exec.ErrNotFound, strings.Join(commandDirs, ":"))
}

// cappedBuffer stores up to limit bytes and remembers whether more arrived.
type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room < len(p) {
		b.truncated = true
		b.buf.Write(p[:max(room, 0)])
	} else {
		b.buf.Write(p)
	}

	return len(p), nil
}

// errHeadFull ends the copy of a program's output into a full headBuffer.
var errHeadFull = errors.New("head is full")

// headBuffer stores the first limit bytes; more than that sets full, calls
// stop and fails the write, which ends the program that writes.
type headBuffer struct {
	buf   bytes.Buffer
	limit int
	full  bool
	stop  func()
}

func (b *headBuffer) Write(p []byte) (int, error) {
	room := max(b.limit-b.buf.Len(), 0)
	if room >= len(p) {
		return b.buf.Write(p)
	}

	b.buf.Write(p[:room])
	b.full = true
	b.stop()

	return room, errHeadFull
}

// tailBuffer keeps the last limit bytes written to it; locked because stdout
// and stderr are copied by separate goroutines.
type tailBuffer struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.buf = append(b.buf, p...)
	if over := len(b.buf) - b.limit; over > 0 {
		b.buf = append(b.buf[:0], b.buf[over:]...)
	}

	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return string(b.buf)
}

// teeWriter writes to both of its writers, which never fail.
type teeWriter struct {
	first  *cappedBuffer
	second *tailBuffer
}

func (t *teeWriter) Write(p []byte) (int, error) {
	if _, err := t.first.Write(p); err != nil {
		return 0, err
	}

	return t.second.Write(p)
}

// RunAction runs a configured action's argument vector, argv[0] an absolute
// path, without a shell and with the fixed environment, until it exits or
// timeout passes (SIGTERM, then a kill after commandWaitDelay). The result
// carries the exit code and the tail of the combined output.
func RunAction(ctx context.Context, argv []string, timeout time.Duration) protocol.ActionResult {
	out := &tailBuffer{limit: protocol.MaxActionOutput}
	code, timedOut, err := runArgv(ctx, argv, timeout, out, out)

	res := protocol.ActionResult{ExitCode: code, Output: out.String(), TimedOut: timedOut}
	if err != nil {
		res.Output = strings.TrimPrefix(res.Output+"\n"+err.Error(), "\n")
	}

	return res
}

// RunCheck runs argv as RunAction does and returns its exit code and the
// first line of its standard output (of the first protocol.MaxCheckText
// bytes); standard error is discarded. err is set when it did not start.
func RunCheck(
	ctx context.Context, argv []string, timeout time.Duration,
) (exitCode int, firstLine string, timedOut bool, err error) {
	head := &cappedBuffer{limit: protocol.MaxCheckText}
	exitCode, timedOut, err = runArgv(ctx, argv, timeout, head, nil)
	firstLine, _, _ = strings.Cut(head.buf.String(), "\n")

	return exitCode, strings.TrimSpace(firstLine), timedOut, err
}

// runArgv runs argv for RunAction and RunCheck. exitCode is -1 when the
// program did not exit by itself; err is set only when it did not start.
func runArgv(
	ctx context.Context, argv []string, timeout time.Duration, stdout, stderr io.Writer,
) (exitCode int, timedOut bool, err error) {
	if len(argv) == 0 || !filepath.IsAbs(argv[0]) {
		return -1, false, errCommandNotAllowed
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // agent.yaml's argv, never the controller's.
	cmd.Env = commandEnv
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = commandWaitDelay
	cmd.Cancel = func() error {
		return cmd.Process.Signal(syscall.SIGTERM)
	}

	err = cmd.Run()
	timedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)

	var exitErr *exec.ExitError

	switch {
	case err == nil:
		return 0, timedOut, nil
	case errors.As(err, &exitErr):
		return exitErr.ExitCode(), timedOut, nil
	default:
		return -1, timedOut, err
	}
}

// UnitActive runs "systemctl is-active <unit>": active is its verdict,
// state the state it printed. unit must pass ValidUnit.
func UnitActive(ctx context.Context, unit string) (active bool, state string, err error) {
	out, err := execRunner{}.Run(ctx, cmdSystemctl, "is-active", unit)
	if err == nil {
		return true, strings.TrimSpace(string(out)), nil
	}

	var cmdErr *commandError
	if errors.As(err, &cmdErr) && cmdErr.ExitCode > 0 {
		state, _, _ = strings.Cut(strings.TrimSpace(cmdErr.Output), "\n")

		return false, state, nil
	}

	return false, "", err
}

// unitRe is a systemd unit name without globs; it cannot start with "-".
var unitRe = regexp.MustCompile(`^[A-Za-z0-9@_.:][A-Za-z0-9@_.:-]{0,254}$`)

// ValidUnit reports whether s is a unit name UnitActive accepts.
func ValidUnit(s string) bool {
	return unitRe.MatchString(s)
}
