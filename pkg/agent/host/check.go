package host

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/ethpandaops/upgradoor/pkg/agent/host/system"
	"github.com/ethpandaops/upgradoor/pkg/agent/plan"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// checkCacheFor is how long Busy and Checks serve the last evaluation; syncs
// can be a second apart during a lease.
const checkCacheFor = 10 * time.Second

// checker runs the busy checks and the health checks, every entry of a set
// at the same time. One run of a set at a time: the loop and the lease runner
// never run the same command concurrently.
type checker struct {
	busy   []BusyCheck
	checks map[string]Check
	names  []string
	// getURL is the http check: nil for a 2xx answer.
	getURL func(ctx context.Context, target string, timeout time.Duration) error
	now    func() time.Time

	busyMu   sync.Mutex
	busyAt   time.Time
	busyLast []protocol.BusyState

	checksMu   sync.Mutex
	checksAt   time.Time
	checksLast []protocol.CheckResult
}

func newChecker(
	cfg *Config, getURL func(ctx context.Context, target string, timeout time.Duration) error,
) *checker {
	return &checker{
		busy:   slices.Clone(cfg.Busy),
		checks: maps.Clone(cfg.Checks),
		names:  slices.Sorted(maps.Keys(cfg.Checks)),
		getURL: getURL,
		now:    time.Now,
	}
}

// Busy implements Host.
func (c *checker) Busy(ctx context.Context) []protocol.BusyState {
	return c.evalBusy(ctx, true)
}

// BusyNow implements Host.
func (c *checker) BusyNow(ctx context.Context) []protocol.BusyState {
	return c.evalBusy(ctx, false)
}

func (c *checker) evalBusy(ctx context.Context, cached bool) []protocol.BusyState {
	if len(c.busy) == 0 {
		return nil
	}

	c.busyMu.Lock()
	defer c.busyMu.Unlock()

	if cached && c.busyLast != nil && c.now().Sub(c.busyAt) < checkCacheFor {
		return slices.Clone(c.busyLast)
	}

	out := make([]protocol.BusyState, len(c.busy))

	var wg sync.WaitGroup

	for i := range c.busy {
		wg.Go(func() { out[i] = runBusy(ctx, &c.busy[i]) })
	}

	wg.Wait()

	if ctx.Err() == nil {
		c.busyAt, c.busyLast = c.now(), out
	}

	return slices.Clone(out)
}

// Checks implements Host.
func (c *checker) Checks(ctx context.Context) []protocol.CheckResult {
	if len(c.names) == 0 {
		return nil
	}

	c.checksMu.Lock()
	defer c.checksMu.Unlock()

	if c.checksLast != nil && c.now().Sub(c.checksAt) < checkCacheFor {
		return slices.Clone(c.checksLast)
	}

	out := make([]protocol.CheckResult, len(c.names))

	var wg sync.WaitGroup

	for i, name := range c.names {
		wg.Go(func() { out[i] = c.runCheck(ctx, name, c.checks[name]) })
	}

	wg.Wait()

	if ctx.Err() == nil {
		c.checksAt, c.checksLast = c.now(), out
	}

	return slices.Clone(out)
}

// runBusy runs one busy check: exit 0 is idle, any other exit busy with the
// first line of output as the reason; a command that did not run to its end
// is busy with Error set.
func runBusy(ctx context.Context, b *BusyCheck) protocol.BusyState {
	st := protocol.BusyState{Name: b.Name, Scope: b.Scope}

	code, line, timedOut, err := system.RunCheck(ctx, b.Command, b.Timeout)

	switch {
	case err != nil:
		st.Busy, st.Error = true, plan.Line(err.Error())
	case timedOut:
		st.Busy, st.Error = true, fmt.Sprintf("timed out after %s", b.Timeout)
	case code != 0:
		st.Busy, st.Reason = true, lineOrCode(line, code)
	}

	return st
}

// runCheck runs one health check.
func (c *checker) runCheck(ctx context.Context, name string, ch Check) protocol.CheckResult {
	res := protocol.CheckResult{Name: name}

	var problem string

	switch {
	case ch.HTTP != "":
		if err := c.getURL(ctx, ch.HTTP, ch.Timeout); err != nil {
			problem = err.Error()
		}
	case ch.Unit != "":
		problem = unitProblem(ctx, ch.Unit, ch.Timeout)
	default:
		code, line, timedOut, err := system.RunCheck(ctx, ch.Command, ch.Timeout)

		switch {
		case err != nil:
			problem = err.Error()
		case timedOut:
			problem = fmt.Sprintf("timed out after %s", ch.Timeout)
		case code != 0:
			problem = lineOrCode(line, code)
		}
	}

	res.Healthy, res.Error = problem == "", plan.Line(problem)

	return res
}

// unitProblem is why unit is not active, empty when it is.
func unitProblem(ctx context.Context, unit string, timeout time.Duration) string {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	active, state, err := system.UnitActive(ctx, unit)

	switch {
	case err != nil:
		return err.Error()
	case active:
		return ""
	case state == "":
		return "not active"
	default:
		return state
	}
}

// lineOrCode is a failed command's first line of output, or its exit code
// when it printed none.
func lineOrCode(line string, code int) string {
	if line = plan.Line(line); line != "" {
		return line
	}

	return fmt.Sprintf("exit code %d", code)
}
