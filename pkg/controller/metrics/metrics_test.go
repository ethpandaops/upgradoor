package metrics_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ethpandaops/upgradoor/pkg/controller/controllertest"
	"github.com/ethpandaops/upgradoor/pkg/controller/fleet"
	"github.com/ethpandaops/upgradoor/pkg/controller/metrics"
	"github.com/ethpandaops/upgradoor/pkg/controller/scheduler"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// The metric names are what the chart's PrometheusRule and the dashboards
// read: every one is served, and every one passes the linter.
func TestMetricNames(t *testing.T) {
	st, sched, beacon := controllertest.NewStore(), controllertest.NewScheduler(), &controllertest.Beacon{}
	controllertest.LeakFixture(t, st, sched, beacon)

	st.Leases = append(st.Leases, &fleet.Lease{ID: "l-open", Host: "lighthouse-geth-2", State: fleet.LeaseRunning})
	st.Rollouts = []*fleet.Rollout{{ID: "r1", State: fleet.RolloutActive}}
	sched.Set(func(f *controllertest.Scheduler) {
		f.CurrentPlan.HostGroups = map[string]scheduler.HostGroupPlan{
			"": {Hosts: 2, Budget: f.CurrentPlan.Budget},
		}
	})

	reg := prometheus.NewRegistry()
	m := newMetrics(t, reg, st, sched, true)

	// What the agent API records for a sync.
	m.AgentRequest("sync", http.StatusOK)
	m.AgentAnswered("sync", 5*time.Millisecond)

	problems, err := testutil.GatherAndLint(reg)
	require.NoError(t, err)
	assert.Empty(t, problems)

	families, err := reg.Gather()
	require.NoError(t, err)

	names := make([]string, 0, len(families))
	for _, family := range families {
		names = append(names, family.GetName())
	}

	assert.ElementsMatch(t, []string{
		"upgradoor_agent_requests_total",
		"upgradoor_agent_request_duration_seconds",
		"upgradoor_hosts",
		"upgradoor_hosts_stale",
		"upgradoor_hosts_reboot_required",
		"upgradoor_hosts_busy",
		"upgradoor_leases_open",
		"upgradoor_rollouts",
		"upgradoor_network_gate_ok",
		"upgradoor_network_participation_ratio",
		"upgradoor_network_finality_lag_epochs",
		"upgradoor_budget_unavailable_weight",
		"upgradoor_budget_allowed_weight",
	}, names)
}

func newMetrics(
	t *testing.T, reg *prometheus.Registry, st *controllertest.Store, sched *controllertest.Scheduler,
	network bool,
) metrics.Metrics {
	t.Helper()

	log := logrus.New()
	log.SetOutput(io.Discard)

	m, err := metrics.New(log, reg, metrics.Options{
		Store: st, Scheduler: sched,
		Gate:    func() scheduler.Gate { return scheduler.Gate{OK: true} },
		Network: network,
		Now:     func() time.Time { return controllertest.Epoch },
	})
	require.NoError(t, err)

	return m
}

// Without a network the network series are left out; the fleet series are
// labelled by host group, the default group as "".
func TestHostGroups(t *testing.T) {
	st, sched := controllertest.NewStore(), controllertest.NewScheduler()
	busy := &protocol.SyncRequest{Busy: []protocol.BusyState{
		{Name: "idle", Scope: protocol.BusyScopeHost},
		{Name: "sync", Busy: true, Scope: protocol.BusyScopeHost},
	}}
	busy.OS.RebootRequired = true

	st.Hosts = map[string]*fleet.Host{
		"a": {Name: "a", LastSeen: controllertest.Epoch},
		"b": {Name: "b", Group: "ci", LastSeen: controllertest.Epoch, Status: busy},
		"c": {Name: "c", Group: "ci"},
	}
	st.Leases = []*fleet.Lease{{ID: "l1", Host: "b", State: fleet.LeaseRunning}}
	st.Rollouts = []*fleet.Rollout{
		{ID: "r1", State: fleet.RolloutActive, HostGroup: "ci"},
		{ID: "r2", State: fleet.RolloutHalted},
	}
	sched.Set(func(f *controllertest.Scheduler) {
		f.CurrentPlan = &scheduler.Plan{HostGroups: map[string]scheduler.HostGroupPlan{
			"":   {Hosts: 1, Budget: scheduler.Budget{AllowedWeight: 10, UnavailableWeight: 1}},
			"ci": {Hosts: 2, Budget: scheduler.Budget{AllowedWeight: 20, UnavailableWeight: 2}},
		}}
	})

	reg := prometheus.NewRegistry()
	newMetrics(t, reg, st, sched, false)

	require.NoError(t, testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP upgradoor_hosts Number of hosts known to the controller.
# TYPE upgradoor_hosts gauge
upgradoor_hosts{host_group=""} 1
upgradoor_hosts{host_group="ci"} 2
# HELP upgradoor_hosts_stale Number of hosts whose agent has been silent for longer than hostStaleAfter.
# TYPE upgradoor_hosts_stale gauge
upgradoor_hosts_stale{host_group=""} 0
upgradoor_hosts_stale{host_group="ci"} 1
# HELP upgradoor_hosts_reboot_required Number of hosts that report a required reboot.
# TYPE upgradoor_hosts_reboot_required gauge
upgradoor_hosts_reboot_required{host_group=""} 0
upgradoor_hosts_reboot_required{host_group="ci"} 1
# HELP upgradoor_hosts_busy Number of hosts with a busy check that is busy.
# TYPE upgradoor_hosts_busy gauge
upgradoor_hosts_busy{host_group=""} 0
upgradoor_hosts_busy{host_group="ci"} 1
# HELP upgradoor_leases_open Number of open leases.
# TYPE upgradoor_leases_open gauge
upgradoor_leases_open{host_group=""} 0
upgradoor_leases_open{host_group="ci"} 1
# HELP upgradoor_rollouts Number of open rollouts by state.
# TYPE upgradoor_rollouts gauge
upgradoor_rollouts{host_group="",state="active"} 0
upgradoor_rollouts{host_group="",state="halted"} 1
upgradoor_rollouts{host_group="ci",state="active"} 1
upgradoor_rollouts{host_group="ci",state="halted"} 0
# HELP upgradoor_budget_unavailable_weight Validator weight that is unavailable or held by a lease.
# TYPE upgradoor_budget_unavailable_weight gauge
upgradoor_budget_unavailable_weight{host_group=""} 1
upgradoor_budget_unavailable_weight{host_group="ci"} 2
# HELP upgradoor_budget_allowed_weight Validator weight that may be unavailable at once.
# TYPE upgradoor_budget_allowed_weight gauge
upgradoor_budget_allowed_weight{host_group=""} 10
upgradoor_budget_allowed_weight{host_group="ci"} 20
`)))

	families, err := reg.Gather()
	require.NoError(t, err)

	for _, family := range families {
		assert.NotContains(t, family.GetName(), "upgradoor_network_")
	}
}

// Host groups past the lexically first 64, the default group included, are
// summed under "other".
func TestHostGroupCap(t *testing.T) {
	st, sched := controllertest.NewStore(), controllertest.NewScheduler()

	for i := range 66 {
		name := fmt.Sprintf("h%02d", i)
		st.Hosts[name] = &fleet.Host{Name: name, Group: fmt.Sprintf("g%02d", i)}
	}

	reg := prometheus.NewRegistry()
	newMetrics(t, reg, st, sched, false)

	families, err := reg.Gather()
	require.NoError(t, err)

	counts := make(map[string]float64, 66)

	for _, family := range families {
		if family.GetName() != "upgradoor_hosts" {
			continue
		}

		for _, metric := range family.GetMetric() {
			counts[metric.GetLabel()[0].GetValue()] = metric.GetGauge().GetValue()
		}
	}

	assert.Len(t, counts, 65)
	assert.InDelta(t, 0, counts[""], 0)
	assert.InDelta(t, 1, counts["g62"], 0)
	assert.InDelta(t, 3, counts["other"], 0)
	assert.NotContains(t, counts, "g63")
}
