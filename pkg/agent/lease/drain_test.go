package lease

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ethpandaops/upgradoor/pkg/agent/agenttest"
	"github.com/ethpandaops/upgradoor/pkg/agent/host"
	"github.com/ethpandaops/upgradoor/pkg/agent/plan"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

const (
	drainHook   = "/usr/local/lib/upgradoor/hooks/drain"
	restoreHook = "/usr/local/lib/upgradoor/hooks/restore"
)

// hooks gives the policy a drain and a restore hook (nil leaves one out)
// that end with the given results; call it before start.
func (e *env) hooks(drain, restore *protocol.ActionResult) {
	if drain != nil {
		e.policy.Hooks.Drain = &plan.Hook{Command: []string{drainHook}, Timeout: time.Minute}
		e.host.SetAction([]string{drainHook}, drain, agenttest.EffectNone)
	}

	if restore != nil {
		e.policy.Hooks.Restore = &plan.Hook{Command: []string{restoreHook}, Timeout: time.Minute}
		e.host.SetAction([]string{restoreHook}, restore, agenttest.EffectNone)
	}
}

// ok is a hook run that exits 0.
func ok() *protocol.ActionResult { return &protocol.ActionResult{} }

func TestRebootOrder(t *testing.T) {
	t.Parallel()

	sc := agenttest.BaseScenario()
	sc.Packages.Upgradable = agenttest.DockerUpgrade()
	sc.RebootRequired = true
	sc.NewestKernel = "6.12.48-amd64"

	e := newEnv(t, sc)
	e.pull(agenttest.GethImage, agenttest.GethV2)
	e.pull(agenttest.TekuImage, agenttest.TekuV2)
	e.start(t.Context())

	e.grant("lease-reboot", tekuNeed(), agenttest.RebootNeed(), gethNeed(agenttest.GethV2),
		agenttest.PackagesNeed())

	op := e.awaitFinished("lease-reboot")
	require.Equal(t, protocol.PhaseDone, op.Phase, op.Error)
	assert.True(t, op.Disrupted)

	for _, s := range op.Steps {
		assert.Equal(t, protocol.StepDone, s.Status, s.NeedID)
	}

	// One downtime: drain VC, CL, EL; upgrade; recreate stopped; reboot; start EL, CL, VC.
	assert.Equal(t, []string{
		"stop validator", "stop teku", "stop geth",
		"upgrade docker-ce",
		"recreate geth " + agenttest.GethV2 + " start=false",
		"recreate teku " + agenttest.TekuV2 + " start=false",
		"reboot",
		"start geth", "start teku", "start validator",
	}, e.disruptive())

	assert.Equal(t, "boot-1", e.host.BootID())

	for _, name := range []string{"geth", "teku", "validator", "dora"} {
		assert.Equal(t, protocol.StateRunning, e.host.Container(name).State, name)
	}

	e.assertPhases("lease-reboot", protocol.PhasePulling, protocol.PhaseDraining, protocol.PhaseApplying,
		protocol.PhaseRebooting, protocol.PhaseStarting, protocol.PhaseVerifying, protocol.PhaseDone)
}

// timeoutHost records the stop timeout of every stop and recreate.
type timeoutHost struct {
	*agenttest.Host

	mu    sync.Mutex
	calls []string
}

func (h *timeoutHost) note(call string, timeout time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.calls = append(h.calls, fmt.Sprintf("%s %s", call, timeout))
}

func (h *timeoutHost) got() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return slices.Clone(h.calls)
}

func (h *timeoutHost) Stop(ctx context.Context, name string, timeout time.Duration) error {
	h.note("stop "+name, timeout)

	return h.Host.Stop(ctx, name, timeout)
}

func (h *timeoutHost) Recreate(
	ctx context.Context, name, digest string, timeout time.Duration, start bool, change *host.Change,
) error {
	h.note("recreate "+name, timeout)

	return h.Host.Recreate(ctx, name, digest, timeout, start, change)
}

// Drain and recreate use the container's own stop timeout.
func TestStopTimeoutsOfTheContainer(t *testing.T) {
	t.Parallel()

	sc := agenttest.BaseScenario()
	sc.RebootRequired = true
	sc.Containers[1].StopTimeout = 30 * time.Second

	e := newEnv(t, sc)

	recording := &timeoutHost{Host: e.host}
	e.machine = recording
	e.pull(agenttest.GethImage, agenttest.GethV2)
	e.start(t.Context())

	e.grant("lease-1", agenttest.RebootNeed(), gethNeed(agenttest.GethV2))

	op := e.awaitFinished("lease-1")
	require.Equal(t, protocol.PhaseDone, op.Phase, op.Error)
	assert.Equal(t, []string{
		"stop validator 5m0s", "stop teku 5m0s", "stop geth 30s", "recreate geth 30s",
	}, recording.got())
}

// The drain hook runs after the pulls and a second busy check, before the
// first disruptive step. A busy host defers the lease; a failed drain hook
// defers it when the host became busy meanwhile and fails it otherwise.
// Either way nothing is touched.
func TestDrainHook(t *testing.T) {
	t.Parallel()

	geth := gethNeed(agenttest.GethV2)
	recreate := "recreate geth " + agenttest.GethV2 + " start=true"
	exit3 := &protocol.ActionResult{ExitCode: 3, Output: "jobs still running"}
	failedDrain := []string{
		"busy now ci", "busy now ci", "action " + drainHook, "busy now ci", "action " + restoreHook,
	}
	restored := []protocol.Phase{
		protocol.PhasePulling, protocol.PhaseDraining, protocol.PhaseRestoring, protocol.PhaseDone,
	}

	tests := []struct {
		name string
		// busyAfter is the call after which the host is busy; "" never.
		busyAfter string
		drain     *protocol.ActionResult
		phase     protocol.Phase
		failure   string
		status    protocol.StepStatus
		reason    string
		calls     []string
		phases    []protocol.Phase
	}{
		{
			name: "drained", drain: ok(), phase: protocol.PhaseDone, status: protocol.StepDone,
			calls: []string{
				"busy now ci", "busy now ci", "action " + drainHook, recreate, "start geth",
				"start teku", "start validator", "action " + restoreHook,
			},
			phases: []protocol.Phase{
				protocol.PhasePulling, protocol.PhaseDraining, protocol.PhaseApplying, protocol.PhaseStarting,
				protocol.PhaseVerifying, protocol.PhaseRestoring, protocol.PhaseDone,
			},
		},
		{
			name: "drain fails", drain: exit3,
			phase: protocol.PhaseFailed, failure: "drain hook exited with code 3",
			status: protocol.StepPending, reason: "not attempted: drain hook exited with code 3",
			calls: failedDrain, phases: append(restored[:3:3], protocol.PhaseFailed),
		},
		{
			name: "drain times out", drain: &protocol.ActionResult{ExitCode: -1, TimedOut: true},
			phase: protocol.PhaseFailed, failure: "drain hook timed out after 1m0s",
			status: protocol.StepPending, reason: "not attempted: drain hook timed out after 1m0s",
			calls: failedDrain, phases: append(restored[:3:3], protocol.PhaseFailed),
		},
		{
			name: "drain fails as the host becomes busy", busyAfter: "action " + drainHook, drain: exit3,
			phase: protocol.PhaseDone, status: protocol.StepDeferred, reason: "drain hook exited with code 3",
			calls: failedDrain, phases: restored,
		},
		{
			name: "busy after the pulls", busyAfter: "busy now ci", drain: ok(),
			phase: protocol.PhaseDone, status: protocol.StepDeferred, reason: "host is busy: ci: job 42 running",
			calls:  []string{"busy now ci", "busy now ci"},
			phases: []protocol.Phase{protocol.PhasePulling, protocol.PhaseDone},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newEnv(t, agenttest.BaseScenario())
			e.pull(agenttest.GethImage, agenttest.GethV2)
			e.hooks(tt.drain, ok())
			e.host.SetBusy(protocol.BusyState{Name: "ci", Scope: protocol.BusyScopeHost})

			if tt.busyAfter != "" {
				e.host.OnCall(func(call string) {
					if call == tt.busyAfter {
						e.host.SetBusy(protocol.BusyState{
							Name: "ci", Busy: true, Reason: "job 42 running", Scope: protocol.BusyScopeHost,
						})
					}
				})
			}

			e.start(t.Context())
			e.grant("lease-hook", geth)

			op := e.awaitFinished("lease-hook")
			require.Equal(t, tt.phase, op.Phase, op.Error)
			assert.Equal(t, tt.failure, op.Error)
			assert.Equal(t, tt.status, stepOf(t, op, geth.ID).Status)
			assert.Equal(t, tt.reason, stepOf(t, op, geth.ID).Error)
			assert.Equal(t, tt.status == protocol.StepDone, op.Disrupted)
			assert.Equal(t, tt.calls, e.disruptive())
			e.assertPhases("lease-hook", tt.phases...)

			if tt.busyAfter == "busy now ci" {
				assert.Nil(t, op.Hooks)

				return
			}

			require.NotNil(t, op.Hooks)
			assert.Equal(t, tt.drain, op.Hooks.Drain)
			assert.Equal(t, ok(), op.Hooks.Restore)
		})
	}
}

// A crash during the drain hook fails the operation; the restore hook runs.
func TestKilledDrainHookIsResumedAsFailed(t *testing.T) {
	t.Parallel()

	e := newEnv(t, agenttest.BaseScenario())
	e.pull(agenttest.GethImage, agenttest.GethV2)
	e.hooks(ok(), ok())

	entered, _ := e.block("action " + drainHook)

	e.start(t.Context())

	geth := gethNeed(agenttest.GethV2)
	e.grant("lease-cut", geth)

	agenttest.AwaitParked(t, entered, "action "+drainHook)
	assert.Equal(t, true, field(t, e.onDisk(), "current", "drainStarted"), "on disk before the hook")

	// The first runner stays parked in the hook.
	e.start(t.Context())

	op := e.awaitFinished("lease-cut")
	assert.Equal(t, protocol.PhaseFailed, op.Phase)
	assert.Equal(t, "the agent restarted during phase draining", op.Error)
	assert.False(t, op.Disrupted)
	assert.Equal(t, "not attempted: "+op.Error, stepOf(t, op, geth.ID).Error)
	assert.Equal(t, []string{"action " + drainHook, "action " + restoreHook}, e.disruptive())
	require.NotNil(t, op.Hooks)
	assert.Equal(t, ok(), op.Hooks.Restore)
}
