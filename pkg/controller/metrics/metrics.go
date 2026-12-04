// Package metrics is the controller's Prometheus collector: agent API
// request counters and the fleet state read at scrape time.
package metrics

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"

	"github.com/ethpandaops/upgradoor/pkg/controller/fleet"
	"github.com/ethpandaops/upgradoor/pkg/controller/scheduler"
	"github.com/ethpandaops/upgradoor/pkg/controller/store"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

const (
	// collectTimeout bounds the store reads of one scrape.
	collectTimeout = 10 * time.Second
	// maxHostGroupLabels bounds the host_group label values: the lexically
	// first host groups keep their name, the rest are summed under
	// otherHostGroup.
	maxHostGroupLabels = 64
	otherHostGroup     = "other"
)

// metrics are the controller's Prometheus metrics. Fleet state is read from
// the store and the last plan at scrape time, so the numbers are never stale
// and nothing has to be kept in step by hand.
//
// /metrics is unauthenticated. Label values are endpoint names, status
// codes, rollout states and host group names, the latter bounded by
// maxHostGroupLabels: never a host name, a package version, a kernel or an
// address.
type metrics struct {
	log  logrus.FieldLogger
	opts Options

	agentRequests *prometheus.CounterVec
	agentDuration *prometheus.HistogramVec

	hosts               *prometheus.Desc
	hostsStale          *prometheus.Desc
	hostsRebootRequired *prometheus.Desc
	hostsBusy           *prometheus.Desc
	leasesOpen          *prometheus.Desc
	rollouts            *prometheus.Desc
	gateOK              *prometheus.Desc
	participation       *prometheus.Desc
	finalityLag         *prometheus.Desc
	budgetUnavailable   *prometheus.Desc
	budgetAllowed       *prometheus.Desc
}

// Metrics counts agent API requests and collects the fleet state.
type Metrics interface {
	prometheus.Collector
	// AgentRequest counts an agent API request by endpoint and status code.
	AgentRequest(endpoint string, status int)
	// AgentAnswered observes the time to answer a request that succeeded.
	AgentAnswered(endpoint string, took time.Duration)
}

// Store is what the collector reads of the fleet.
type Store interface {
	ListHosts(ctx context.Context) ([]*fleet.Host, error)
	ListRollouts(ctx context.Context, filter store.RolloutFilter) ([]*fleet.Rollout, error)
	ListLeases(ctx context.Context, filter store.LeaseFilter) ([]*fleet.Lease, error)
}

// Options are the collector's sources.
type Options struct {
	Store     Store
	Scheduler scheduler.Service
	// Gate is the network gate as the controller reports it.
	Gate func() scheduler.Gate
	// Network: a network is configured; without one the network series
	// are left out.
	Network bool
	Now     func() time.Time
}

var _ Metrics = (*metrics)(nil)

// groupLabel is the label of the series counted per host group.
var groupLabel = []string{"host_group"}

// New registers the controller's metrics with reg.
func New(log logrus.FieldLogger, reg prometheus.Registerer, opts Options) (Metrics, error) {
	m := &metrics{
		log:  log,
		opts: opts,
		agentRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "upgradoor_agent_requests_total",
			Help: "Agent API requests by endpoint and HTTP status code.",
		}, []string{"endpoint", "code"}),
		agentDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "upgradoor_agent_request_duration_seconds",
			Help: "Time to answer an agent API request that succeeded, by endpoint.",
			Buckets: []float64{
				0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5,
			},
		}, []string{"endpoint"}),
		hosts: prometheus.NewDesc("upgradoor_hosts",
			"Number of hosts known to the controller.", groupLabel, nil),
		hostsStale: prometheus.NewDesc("upgradoor_hosts_stale",
			"Number of hosts whose agent has been silent for longer than hostStaleAfter.",
			groupLabel, nil),
		hostsRebootRequired: prometheus.NewDesc("upgradoor_hosts_reboot_required",
			"Number of hosts that report a required reboot.", groupLabel, nil),
		hostsBusy: prometheus.NewDesc("upgradoor_hosts_busy",
			"Number of hosts with a busy check that is busy.", groupLabel, nil),
		leasesOpen: prometheus.NewDesc("upgradoor_leases_open",
			"Number of open leases.", groupLabel, nil),
		rollouts: prometheus.NewDesc("upgradoor_rollouts",
			"Number of open rollouts by state.", []string{"host_group", "state"}, nil),
		gateOK: prometheus.NewDesc("upgradoor_network_gate_ok",
			"1 when the network gate allows new leases, 0 otherwise.", nil, nil),
		participation: prometheus.NewDesc("upgradoor_network_participation_ratio",
			"Share of tracked validators that attested in the last complete epoch.", nil, nil),
		finalityLag: prometheus.NewDesc("upgradoor_network_finality_lag_epochs",
			"Epochs between the current and the finalized epoch.", nil, nil),
		budgetUnavailable: prometheus.NewDesc("upgradoor_budget_unavailable_weight",
			"Validator weight that is unavailable or held by a lease.", groupLabel, nil),
		budgetAllowed: prometheus.NewDesc("upgradoor_budget_allowed_weight",
			"Validator weight that may be unavailable at once.", groupLabel, nil),
	}

	if err := reg.Register(m.agentRequests); err != nil {
		return nil, fmt.Errorf("api: register metrics: %w", err)
	}

	if err := reg.Register(m.agentDuration); err != nil {
		return nil, fmt.Errorf("api: register metrics: %w", err)
	}

	if err := reg.Register(m); err != nil {
		return nil, fmt.Errorf("api: register metrics: %w", err)
	}

	return m, nil
}

// agentRequest counts one answered agent request.
func (m *metrics) AgentRequest(endpoint string, status int) {
	m.agentRequests.WithLabelValues(endpoint, strconv.Itoa(status)).Inc()
}

// agentAnswered records the time a successful agent request took.
func (m *metrics) AgentAnswered(endpoint string, took time.Duration) {
	m.agentDuration.WithLabelValues(endpoint).Observe(took.Seconds())
}

// Describe implements prometheus.Collector.
func (m *metrics) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range []*prometheus.Desc{
		m.hosts, m.hostsStale, m.hostsRebootRequired, m.hostsBusy, m.leasesOpen, m.rollouts,
		m.gateOK, m.participation, m.finalityLag, m.budgetUnavailable, m.budgetAllowed,
	} {
		ch <- desc
	}
}

// Collect implements prometheus.Collector. A group whose source fails is
// left out of the scrape and logged; the other groups are still served.
func (m *metrics) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), collectTimeout)
	defer cancel()

	if m.opts.Network {
		m.collectNetwork(ch)
	}

	plan := m.opts.Scheduler.Plan()

	hosts, hostsErr := m.opts.Store.ListHosts(ctx)
	if hostsErr != nil {
		m.log.WithError(hostsErr).Warn("Cannot collect host metrics")
	}

	leases, rollouts, rolloutsErr := m.listOpen(ctx)
	if rolloutsErr != nil {
		m.log.WithError(rolloutsErr).Warn("Cannot collect rollout metrics")
	}

	labels := hostGroupLabels(plan, hosts, rollouts)

	if plan != nil {
		m.collectBudget(ch, plan, labels)
	}

	if hostsErr == nil {
		if err := m.collectHosts(ctx, ch, hosts, labels); err != nil {
			m.log.WithError(err).Warn("Cannot collect host metrics")
		}
	}

	if hostsErr == nil && rolloutsErr == nil {
		m.collectRollouts(ch, hosts, leases, rollouts, labels)
	}
}

func gauge(ch chan<- prometheus.Metric, desc *prometheus.Desc, value float64, labels ...string) {
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, value, labels...)
}

// hostGroupLabels maps the default group and every host group of the plan,
// the hosts and the rollouts to its host_group label value.
func hostGroupLabels(
	plan *scheduler.Plan, hosts []*fleet.Host, rollouts []*fleet.Rollout,
) map[string]string {
	names := map[string]string{"": ""}

	if plan != nil {
		for name := range plan.HostGroups {
			names[name] = name
		}
	}

	for _, host := range hosts {
		names[host.Group] = host.Group
	}

	for _, rollout := range rollouts {
		names[rollout.HostGroup] = rollout.HostGroup
	}

	for i, name := range slices.Sorted(maps.Keys(names)) {
		if i >= maxHostGroupLabels {
			names[name] = otherHostGroup
		}
	}

	return names
}

// zeroCounts is a count of zero for every host_group label value.
func zeroCounts(labels map[string]string) map[string]float64 {
	counts := make(map[string]float64, min(len(labels), maxHostGroupLabels+1))
	for _, label := range labels {
		counts[label] = 0
	}

	return counts
}

func gauges(ch chan<- prometheus.Metric, desc *prometheus.Desc, counts map[string]float64) {
	for label, n := range counts {
		gauge(ch, desc, n, label)
	}
}

func (m *metrics) collectNetwork(ch chan<- prometheus.Metric) {
	gate := m.opts.Gate()

	ok := 0.0
	if gate.OK {
		ok = 1
	}

	gauge(ch, m.gateOK, ok)
	gauge(ch, m.participation, gate.Network.Participation())
	gauge(ch, m.finalityLag, float64(gate.Network.FinalityLagEpochs))
}

func (m *metrics) collectBudget(
	ch chan<- prometheus.Metric, plan *scheduler.Plan, labels map[string]string,
) {
	unavailable := make(map[string]float64, len(plan.HostGroups))
	allowed := make(map[string]float64, len(plan.HostGroups))

	for name, group := range plan.HostGroups {
		unavailable[labels[name]] += float64(group.Budget.UnavailableWeight)
		allowed[labels[name]] += group.Budget.AllowedWeight
	}

	gauges(ch, m.budgetUnavailable, unavailable)
	gauges(ch, m.budgetAllowed, allowed)
}

func (m *metrics) collectHosts(
	ctx context.Context, ch chan<- prometheus.Metric, hosts []*fleet.Host, labels map[string]string,
) error {
	settings, err := m.opts.Scheduler.Settings(ctx)
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}

	now := m.opts.Now()
	total, stale, reboot, busy := zeroCounts(labels), zeroCounts(labels), zeroCounts(labels),
		zeroCounts(labels)

	for _, host := range hosts {
		label := labels[host.Group]
		total[label]++

		if host.Stale(now, settings.HostStaleAfter.Std()) {
			stale[label]++
		}

		if host.Status == nil {
			continue
		}

		if host.Status.OS.RebootRequired {
			reboot[label]++
		}

		if slices.ContainsFunc(host.Status.Busy, func(b protocol.BusyState) bool { return b.Busy }) {
			busy[label]++
		}
	}

	gauges(ch, m.hosts, total)
	gauges(ch, m.hostsStale, stale)
	gauges(ch, m.hostsRebootRequired, reboot)
	gauges(ch, m.hostsBusy, busy)

	return nil
}

// listOpen lists the open leases and rollouts. Closed ones accumulate
// without bound, so only open ones are counted.
func (m *metrics) listOpen(ctx context.Context) ([]*fleet.Lease, []*fleet.Rollout, error) {
	leases, err := m.opts.Store.ListLeases(ctx, store.LeaseFilter{OpenOnly: true})
	if err != nil {
		return nil, nil, fmt.Errorf("list leases: %w", err)
	}

	rollouts, err := m.opts.Store.ListRollouts(ctx, store.RolloutFilter{OpenOnly: true})
	if err != nil {
		return nil, nil, fmt.Errorf("list rollouts: %w", err)
	}

	return leases, rollouts, nil
}

func (m *metrics) collectRollouts(
	ch chan<- prometheus.Metric, hosts []*fleet.Host, leases []*fleet.Lease,
	rollouts []*fleet.Rollout, labels map[string]string,
) {
	groups := make(map[string]string, len(hosts))
	for _, host := range hosts {
		groups[host.Name] = host.Group
	}

	open := zeroCounts(labels)

	for _, lease := range leases {
		// A lease of a host that is not listed counts in the default group.
		open[labels[groups[lease.Host]]]++
	}

	gauges(ch, m.leasesOpen, open)

	// Both open states are always present for every host group.
	counts := map[fleet.RolloutState]map[string]float64{
		fleet.RolloutActive: zeroCounts(labels),
		fleet.RolloutHalted: zeroCounts(labels),
	}

	for _, rollout := range rollouts {
		if counts[rollout.State] == nil {
			counts[rollout.State] = zeroCounts(labels)
		}

		counts[rollout.State][labels[rollout.HostGroup]]++
	}

	for state, byGroup := range counts {
		for label, n := range byGroup {
			gauge(ch, m.rollouts, n, label, string(state))
		}
	}
}
