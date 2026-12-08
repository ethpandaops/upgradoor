package lease

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ethpandaops/upgradoor/pkg/agent/agenttest"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

func TestFailedStepStillRestartsContainers(t *testing.T) {
	t.Parallel()

	e := newEnv(t, agenttest.BaseScenario())
	e.pull(agenttest.GethImage, agenttest.GethV2)
	e.pull(agenttest.TekuImage, agenttest.TekuV2)
	e.pull(agenttest.VCImage, agenttest.VCV2)
	e.host.Fail("recreate:teku", errors.New("port is already allocated"))
	e.start(t.Context())

	needs := []protocol.Need{vcNeed(), tekuNeed(), gethNeed(agenttest.GethV2)}
	e.grant("lease-broken", needs...)

	op := e.awaitFinished("lease-broken")
	assert.Equal(t, protocol.PhaseFailed, op.Phase)
	assert.True(t, op.Disrupted)
	assert.Contains(t, op.Error, "recreate container teku")
	assert.Contains(t, op.Error, "port is already allocated")

	assert.Equal(t, protocol.StepDone, stepOf(t, op, needs[2].ID).Status, "geth came first and worked")

	teku := stepOf(t, op, needs[1].ID)
	assert.Equal(t, protocol.StepFailed, teku.Status)
	assert.Contains(t, teku.Error, "port is already allocated")

	vc := stepOf(t, op, needs[0].ID)
	assert.Equal(t, protocol.StepPending, vc.Status, "nothing is attempted after a failure")
	assert.Contains(t, vc.Error, "not attempted")

	// Everything that ran before is started; nothing is rolled back.
	assert.Equal(t, []string{
		"recreate geth " + agenttest.GethV2 + " start=true",
		"recreate teku " + agenttest.TekuV2 + " start=true",
		"start geth", "start teku", "start validator",
	}, e.disruptive())

	assert.Equal(t, protocol.StateRunning, e.host.Container("teku").State)
	assert.Equal(t, agenttest.GethV2, e.host.Container("geth").Digest, "no rollback")
	assert.Equal(t, agenttest.VCV1, e.host.Container("validator").Digest)

	// No verifying after a failed step.
	e.assertPhases("lease-broken", protocol.PhasePulling, protocol.PhaseApplying, protocol.PhaseStarting, protocol.PhaseFailed)
}

// A crashed container comes back with its roll; a stopped one stays down.
func TestRollStartsACrashedContainerButNotAStoppedOne(t *testing.T) {
	t.Parallel()

	e := newEnv(t, agenttest.BaseScenario())

	require.NoError(t, e.host.Exit("teku", 1))
	require.NoError(t, e.host.Exit("validator", 143))

	e.pull(agenttest.TekuImage, agenttest.TekuV2)
	e.pull(agenttest.VCImage, agenttest.VCV2)
	e.start(t.Context())

	e.grant("lease-repair", tekuNeed(), vcNeed())

	op := e.awaitFinished("lease-repair")
	require.Equal(t, protocol.PhaseDone, op.Phase, op.Error)

	calls := e.disruptive()
	assert.Contains(t, calls, "recreate teku "+agenttest.TekuV2+" start=true")
	assert.Contains(t, calls, "recreate validator "+agenttest.VCV2+" start=false")
	assert.NotContains(t, calls, "start validator")

	assert.Equal(t, protocol.StateRunning, e.host.Container("teku").State)
	assert.Equal(t, "created", e.host.Container("validator").State, "recreated, not started")
	assert.Equal(t, agenttest.VCV2, e.host.Container("validator").Digest, "rolled all the same")
}

// Ending an operation closes the manual needs it served; a decline or an empty plan does not.
func TestFinishClosesTheServedManualNeeds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// container is the one the manual roll is for.
		container string
		failed    bool
		expired   bool
		open      bool
	}{
		{name: "done", container: "geth"},
		{name: "failed", container: "geth", failed: true},
		{name: "declined", container: "geth", expired: true, open: true},
		{name: "empty plan", container: "dora", open: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newEnv(t, agenttest.BaseScenario())
			e.pull(agenttest.GethImage, agenttest.GethV2)

			if tt.failed {
				e.host.Fail("recreate:geth", errors.New("no space left on device"))
			}

			need := protocol.Need{
				ID: protocol.LocalNeedID("r-1"), Kind: protocol.NeedImage, Local: true,
				Image: &protocol.ImageNeed{
					Container: tt.container, Image: agenttest.GethImage,
					FromDigest: agenttest.GethV1, ToDigest: agenttest.GethV2,
				},
			}
			e.addManual(need)
			e.start(t.Context())

			l := e.lease("lease-1", need)
			if tt.expired {
				l.ExpiresAt = e.now().Add(-time.Second)
			}

			require.True(t, e.follow(l))
			e.awaitFinished("lease-1")

			want := []protocol.Need{need}
			if !tt.open {
				want = nil
			}

			assert.ElementsMatch(t, want, e.state.Manual())

			reopened, err := OpenState(quietLog(), e.dir)
			require.NoError(t, err)
			assert.ElementsMatch(t, want, reopened.Manual())
		})
	}
}

// The restore hook runs on every way out of an operation that started its
// drain, and its failure fails the operation.
func TestRestoreHook(t *testing.T) {
	t.Parallel()

	const upgradeFailed = "upgrade packages docker-ce: agenttest: upgrade packages: dpkg was interrupted"

	// Upgrading docker-ce restarts the daemon: the containers are brought back first.
	upgraded := []string{"upgrade docker-ce", "start geth", "start teku", "start validator"}
	hooked := func(calls ...string) []string {
		return append(append([]string{"action " + drainHook}, calls...), "action "+restoreHook)
	}

	tests := []struct {
		name string
		// noDrain configures the restore hook alone.
		noDrain bool
		restore *protocol.ActionResult
		upgrade error
		cancel  bool
		phase   protocol.Phase
		status  protocol.StepStatus
		failure string
		calls   []string
		audited []string
	}{
		{
			name: "after the steps", restore: ok(), phase: protocol.PhaseDone, status: protocol.StepDone,
			calls: hooked(upgraded...), audited: []string{"hook.drain 0 ", "hook.restore 0 "},
		},
		{
			name: "after a failed package step", restore: ok(), upgrade: errors.New("dpkg was interrupted"),
			phase: protocol.PhaseFailed, status: protocol.StepFailed, failure: upgradeFailed,
			calls: hooked(upgraded...), audited: []string{"hook.drain 0 ", "hook.restore 0 "},
		},
		{
			name: "after a cancel", restore: ok(), cancel: true,
			phase: protocol.PhaseDone, status: protocol.StepCancelled,
			calls: hooked(), audited: []string{"hook.drain 0 ", "hook.restore 0 "},
		},
		{
			name: "restore fails", restore: &protocol.ActionResult{ExitCode: 2},
			phase: protocol.PhaseFailed, status: protocol.StepDone, failure: "restore hook exited with code 2",
			calls: hooked(upgraded...), audited: []string{"hook.drain 0 ", "hook.restore 2 restore hook exited with code 2"},
		},
		{
			name: "restore hook alone", noDrain: true, restore: ok(),
			phase: protocol.PhaseDone, status: protocol.StepDone,
			calls:   append(slices.Clone(upgraded), "action "+restoreHook),
			audited: []string{"hook.restore 0 "},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sc := agenttest.BaseScenario()
			sc.Packages.Upgradable = agenttest.DockerUpgrade()

			e := newEnv(t, sc)

			drain := ok()
			if tt.noDrain {
				drain = nil
			}

			e.hooks(drain, tt.restore)

			if tt.upgrade != nil {
				e.host.Fail("upgrade", tt.upgrade)
			}

			var entered <-chan struct{}

			release := func() {}
			if tt.cancel {
				entered, release = e.block("action " + drainHook)
			}

			e.start(t.Context())

			need := agenttest.PackagesNeed()
			l := e.grant("lease-restore", need)

			if tt.cancel {
				agenttest.AwaitParked(t, entered, "action "+drainHook)
				e.cancel(l)
				release()
			}

			op := e.awaitFinished("lease-restore")
			require.Equal(t, tt.phase, op.Phase, op.Error)
			assert.Equal(t, tt.failure, op.Error)
			assert.Equal(t, tt.status, stepOf(t, op, need.ID).Status)
			assert.Equal(t, tt.calls, e.disruptive())
			require.NotNil(t, op.Hooks)
			assert.Equal(t, tt.restore, op.Hooks.Restore)

			// The hook runs come first, then the results of the needs.
			assert.Equal(t, tt.audited, e.audit.got()[:len(tt.audited)])

			assert.Eventually(t, func() bool {
				p := e.phasesOf("lease-restore")

				return len(p) > 1 && p[len(p)-2] == protocol.PhaseRestoring && p[len(p)-1] == tt.phase
			}, agenttest.AwaitTimeout, awaitPoll, "restoring right before the end")
		})
	}
}

// A crash during the restore hook runs it again; once it ended it does not.
func TestKilledRestoreHookRunsAgain(t *testing.T) {
	t.Parallel()

	e := newEnv(t, agenttest.BaseScenario())
	e.pull(agenttest.GethImage, agenttest.GethV2)
	e.hooks(ok(), ok())

	entered, _ := e.block("action " + restoreHook)

	e.start(t.Context())

	geth := gethNeed(agenttest.GethV2)
	e.grant("lease-cut", geth)

	agenttest.AwaitParked(t, entered, "action "+restoreHook)
	assert.Equal(t, "restoring", field(t, e.onDisk(), "current", "operation", "phase"))

	// The first runner stays parked in the hook.
	r := e.start(t.Context())

	op := e.awaitFinished("lease-cut")
	require.Equal(t, protocol.PhaseDone, op.Phase, op.Error)
	assert.Equal(t, protocol.StepDone, stepOf(t, op, geth.ID).Status)
	require.NotNil(t, op.Hooks)
	assert.Equal(t, ok(), op.Hooks.Restore)

	restores := func() int {
		return len(slices.DeleteFunc(e.host.Calls(), func(c string) bool { return c != "action "+restoreHook }))
	}
	assert.Equal(t, 2, restores())

	// Ended, the restore is on record: a later resume does not run it again.
	require.NoError(t, r.Stop())
	require.NoError(t, e.state.file().update(func(c *content) { c.Current.Operation.Phase = protocol.PhaseRestoring }))
	e.start(t.Context())
	e.awaitFinished("lease-cut")
	assert.Equal(t, 2, restores())
}
