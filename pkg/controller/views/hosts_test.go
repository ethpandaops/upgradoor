package views

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ethpandaops/upgradoor/pkg/controller/controllertest"
	"github.com/ethpandaops/upgradoor/pkg/controller/fleet"
	"github.com/ethpandaops/upgradoor/pkg/controller/scheduler"
	"github.com/ethpandaops/upgradoor/pkg/identity"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// A host's validator count is the plan's count of its active validators;
// the counted range only before the first plan.
func TestSummarizeCountsActiveValidators(t *testing.T) {
	host := &fleet.Host{Name: "a", Validators: []identity.ValidatorRange{{Start: 0, End: 100}}}
	now := time.Unix(1800000000, 0)

	assert.Equal(t, uint64(100), Summarize(host, nil, now, time.Minute).Validators)

	plan := &scheduler.Plan{Hosts: map[string]scheduler.HostPlan{"a": {Weight: 40}}}
	assert.Equal(t, uint64(40), Summarize(host, plan, now, time.Minute).Validators)
}

// The host row carries the agent's protocol version and, for one the
// controller does not serve, why.
func TestSummarizeAgentProtocol(t *testing.T) {
	now := time.Unix(1800000000, 0)
	host := &fleet.Host{Name: "a", Status: &protocol.SyncRequest{ProtocolVersion: protocol.Version}}

	sum := Summarize(host, nil, now, time.Minute)
	assert.Equal(t, protocol.Version, sum.AgentProtocol)
	assert.Empty(t, sum.Incompatible)

	host.Status.ProtocolVersion = protocol.Version + 1
	sum = Summarize(host, nil, now, time.Minute)
	listing := Listing(&sum)
	assert.Equal(t, protocol.Version+1, listing.AgentProtocol)
	assert.Equal(t, fleet.Unsupported(protocol.Version+1), listing.Incompatible)
	assert.NotEmpty(t, listing.Incompatible)
}

// A host carries its group, its busy and health checks, and the plan's busy
// reason; the listing its failing checks by name.
func TestSummarizeHostGroupBusyAndChecks(t *testing.T) {
	now := time.Unix(1800000000, 0)
	host := &fleet.Host{Name: "a", Group: "ci", Status: &protocol.SyncRequest{
		Busy:   []protocol.BusyState{{Name: "job", Busy: true, Reason: "build", Scope: protocol.BusyScopeHost}},
		Checks: []protocol.CheckResult{{Name: "api", Error: "503"}, {Name: "disk", Healthy: true}},
	}}
	plan := &scheduler.Plan{Hosts: map[string]scheduler.HostPlan{"a": {Busy: "job: build"}}}

	sum := Summarize(host, plan, now, time.Minute)
	assert.Equal(t, "ci", sum.Group)
	assert.Equal(t, host.Status.Busy, sum.Busy)
	assert.Equal(t, host.Status.Checks, sum.Checks)

	listing := Listing(&sum)
	assert.Equal(t, "ci", listing.Group)
	assert.Equal(t, "job: build", listing.Plan.Busy)
	assert.Equal(t, 2, listing.ChecksTotal)
	assert.Equal(t, []string{"api"}, listing.ChecksFailing)

	host.Status.Checks = nil
	sum = Summarize(host, plan, now, time.Minute)
	listing = Listing(&sum)
	assert.Zero(t, listing.ChecksTotal)
	assert.Nil(t, listing.ChecksFailing)
}

func TestNewHostUsage(t *testing.T) {
	busy := 37.46
	res := &protocol.Resources{
		CPU:    protocol.CPUStats{Busy: &busy},
		Memory: protocol.MemoryStats{Total: 1000, Available: 250},
	}

	got := NewHostUsage(res)
	assert.Equal(t, 37, *got.CPU)
	assert.Equal(t, 75, *got.Memory)

	assert.Nil(t, NewHostUsage(nil))
	assert.Nil(t, NewHostUsage(&protocol.Resources{}), "nothing known")
	assert.Equal(t, &HostUsage{Memory: got.Memory}, NewHostUsage(&protocol.Resources{Memory: res.Memory}),
		"no busy share before the agent's second reading")
	assert.Nil(t, got.Disk, "an older agent reports no disks")

	res.Disks = []protocol.DiskStats{
		{Mount: "/", Total: 100, Used: 40, Available: 55},
		{Mount: "/data", Total: 1000, Used: 900, Available: 50},
		{Mount: "/empty"},
	}
	got = NewHostUsage(res)
	require.NotNil(t, got.Disk)
	assert.Equal(t, 95, *got.Disk, "the fullest, as df rounds it")
	assert.Equal(t, []DiskUsage{{Mount: "/", Used: 43}, {Mount: "/data", Used: 95}}, got.Disks)
}

// An image rollout names what its policy comes from; other rollouts name
// none.
func TestRolloutsPolicySource(t *testing.T) {
	st, sched := controllertest.NewStore(), controllertest.NewScheduler()
	sched.CurrentSettings.PolicyClients = fleet.ClientPolicies{"el": {"geth": fleet.PolicyManual}}
	sched.CurrentSettings.PolicyKinds = fleet.KindPolicies{"cl": fleet.PolicyManual}

	st.Rollouts = []*fleet.Rollout{
		{ID: "geth", Kind: fleet.RolloutGroup, ContainerKind: protocol.KindEL, Team: "geth", State: fleet.RolloutActive},
		{ID: "teku", Kind: fleet.RolloutGroup, ContainerKind: protocol.KindCL, Team: "teku", State: fleet.RolloutActive},
		{ID: "tools", Kind: fleet.RolloutGroup, State: fleet.RolloutActive},
		{
			ID: "deploy", Kind: fleet.RolloutGroup, ContainerKind: protocol.KindEL, Team: "geth",
			State: fleet.RolloutActive, Targets: []fleet.RolloutTarget{{Image: "geth:v1", Spec: "k1"}},
		},
		{ID: "reboot", Kind: fleet.RolloutReboot, State: fleet.RolloutActive},
		{
			ID: "ci-geth", Kind: fleet.RolloutGroup, ContainerKind: protocol.KindEL, Team: "geth",
			State: fleet.RolloutActive, HostGroup: "ci",
		},
		{ID: "ci-reboot", Kind: fleet.RolloutReboot, State: fleet.RolloutActive, HostGroup: "ci"},
		{
			ID: "bare-geth", Kind: fleet.RolloutGroup, ContainerKind: protocol.KindEL, Team: "geth",
			State: fleet.RolloutActive, HostGroup: "bare",
		},
	}

	manual, auto := fleet.PolicyManual, fleet.PolicyAuto
	sched.HostGroupLayers = map[string]fleet.HostGroupSettings{
		"ci": {PolicyImage: &auto, PolicyReboot: &auto},
	}
	sched.CurrentSettings.PolicyReboot = manual

	v := New(Options{Store: st, Scheduler: sched, Now: time.Now})

	out, err := v.Rollouts(context.Background(), 10)
	require.NoError(t, err)

	got := make(map[string]fleet.PolicySource, len(out.Open))
	policies := make(map[string]fleet.Policy, len(out.Open))

	for _, r := range out.Open {
		got[r.ID] = r.PolicySource
		policies[r.ID] = r.Policy
	}

	assert.Equal(t, map[string]fleet.PolicySource{
		"geth": fleet.PolicySourceClient, "teku": fleet.PolicySourceKind,
		"tools": fleet.PolicySourceDefault, "deploy": fleet.PolicySourceDeploy, "reboot": "",
		"ci-geth": fleet.PolicySourceHostGroup, "ci-reboot": "", "bare-geth": fleet.PolicySourceClient,
	}, got)
	assert.Equal(t, manual, policies["geth"])
	assert.Equal(t, auto, policies["ci-geth"], "the host group's policyImage before the client's")
	assert.Equal(t, manual, policies["reboot"])
	assert.Equal(t, auto, policies["ci-reboot"], "the host group's policyReboot")
	assert.Equal(t, manual, policies["bare-geth"], "a group without settings inherits")
}
