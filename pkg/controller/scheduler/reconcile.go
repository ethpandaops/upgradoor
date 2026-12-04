package scheduler

import (
	"cmp"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/ethpandaops/upgradoor/pkg/controller/discovery"
	"github.com/ethpandaops/upgradoor/pkg/controller/fleet"
	"github.com/ethpandaops/upgradoor/pkg/controller/store"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

const (
	// actorScheduler is the audit actor of the scheduler's own decisions. A
	// person can never carry the name: actorName rewrites it.
	actorScheduler = "scheduler"
	// leaseStartGrace is how long after a lease's expiry a sync without an
	// operation is not yet taken as proof that the agent did not start. The
	// agent may start until its own deadline, which lies up to one response
	// latency after the controller's, and a sync that was built before the
	// start can arrive after it.
	leaseStartGrace = time.Minute
)

// operatorSkipped reports whether a person skipped the member.
func operatorSkipped(m *fleet.RolloutHost) bool {
	return m.State == fleet.HostSkipped && m.SkippedBy != ""
}

// needKey is the key of the rollout an observed need belongs to; empty for
// the need of a manual directive, a local need and a group need (which
// belongs to its unit's rollout when that holds it: assignGroupNeeds).
func needKey(n *protocol.Need) string {
	switch {
	case n.DirectiveID != "", isLocal(n), isGroupNeed(n):
		return ""
	case n.Kind == protocol.NeedPackages && n.Packages != nil:
		return prefixPackages + protocol.PackagesKey(n.Packages.Packages)
	case n.Kind == protocol.NeedReboot:
		return keyReboot
	case n.Kind == protocol.NeedAction && n.Action != nil:
		return prefixAction + n.Action.Name
	default:
		return ""
	}
}

// World is everything one reconcile depends on. Reconcile does not change
// anything a World points at.
type World struct {
	Now time.Time
	// Since is when this scheduler started. An agent can only have been heard
	// from then on, so silence (a stale host, a silent lease, an expected host
	// that never reported) is measured from the later of the last sync and
	// Since: a controller outage is not the agents' silence. The zero value
	// measures from the last sync alone.
	Since    time.Time
	Settings fleet.Settings
	// HostGroupSettings are the stored settings layers of the named host
	// groups.
	HostGroupSettings map[string]fleet.HostGroupSettings
	// NetworkBinds reports whether a host group is bound to the network;
	// nil binds every host group.
	NetworkBinds func(hostGroup string) bool
	// DeployWindow is the stored initial deployment window; the zero value
	// is none.
	DeployWindow fleet.DeployWindowState
	Health       fleet.NetworkHealth
	// Liveness holds the rows of the newest stored epochs.
	Liveness []fleet.Liveness
	// Attested holds per host the newest slots, ascending, for which a
	// canonical block carries an attestation of its validators. Reconcile
	// does not change it.
	Attested map[string][]uint64
	// Hosts are all known hosts with their last sync.
	Hosts []*fleet.Host
	// Rollouts are the non-terminal rollouts, and the aborted ones that an
	// open lease still serves: the end of the lease settles their member.
	// No other decision reads a rollout that is closed.
	Rollouts []*fleet.Rollout
	// AbortedKeys are the keys of the aborted rollouts: their cause is not
	// opened again.
	AbortedKeys map[string]bool
	// Leases are the non-terminal leases.
	Leases []*fleet.Lease
	// Directives are the pending directives plus every directive that
	// belongs to a non-terminal rollout.
	Directives []*fleet.Directive
	// NewID returns a new unique ID.
	NewID func() string
	// TagMoves are Outcome.TagMoves of the pass before.
	TagMoves []TagMove
	// LookedUp returns the newest lookup of a tag
	// (discovery.Tracker.LookedUp). Without it no tag move is noted.
	LookedUp func(ref string) (discovery.Lookup, bool)
}

// Outcome is the result of one reconcile: the rows to write and the plan.
type Outcome struct {
	// Rollouts, Leases and Directives are the new and changed rows.
	Rollouts []*fleet.Rollout
	// Dropped are the rollouts deleted because every member left them.
	Dropped    []string
	Leases     []*fleet.Lease
	Directives []*fleet.Directive
	// Broken are the broken marks of the hosts on which a lease failed or
	// was released in this pass, as they are from now on.
	Broken []store.HostBroken
	// Unproven are the hosts whose fleet.Host.Unproven this pass set or
	// cleared, as it is from now on.
	Unproven []store.HostUnproven
	Audit    []fleet.AuditEntry
	Plan     *Plan
	// TagMoves are the tag moves that hold after the pass; Refresh the tags
	// to look up now for the moves it noted.
	TagMoves []TagMove
	Refresh  []string
}

// Changes returns the outcome as one store transaction.
func (o *Outcome) Changes() *store.Changes {
	return &store.Changes{
		Rollouts:   o.Rollouts,
		Dropped:    o.Dropped,
		Leases:     o.Leases,
		Directives: o.Directives,
		Broken:     o.Broken,
		Unproven:   o.Unproven,
		Audit:      o.Audit,
	}
}

// Reconcile applies every scheduling rule once. It is pure: no
// I/O, no clock, no randomness; the same World gives the same Outcome as
// long as NewID does.
func Reconcile(w *World) *Outcome {
	p := newPass(w)

	p.syncDirectives()
	p.proveHosts()
	p.advanceLeases()
	p.syncRollouts()
	p.syncWithdrawals()

	return p.outcome(p.grant())
}

// hostGroup is one host group with what the pass derives about it. The
// default host group is named "".
type hostGroup struct {
	name string
	// set are the effective settings: World.Settings with the group's layer.
	set fleet.Settings
	// network: the group is bound to the network.
	network bool
	// hosts are the group's hosts, by name.
	hosts []*hostView
	// budget is the group's budget while grants are made; before is the
	// budget as the pass found it (budgetBefore).
	budget, before *budgetState
	// windowOpen: the grant window is open; windowNext is its next opening,
	// nil when it has none.
	windowOpen bool
	windowNext *time.Time
	// busy is the first busy reason a group-scope check of one of the
	// group's hosts gives the others; empty when none does.
	busy string
	// peers is minPeers, once it was asked for.
	peers int
	// refs are the hosts that a host of the group under a readiness check is
	// compared with, as the pass found them (references); medians their
	// median peer count per client, -1 where too few of them probe it
	// (fleetMedian).
	refs    []*hostView
	medians map[string]int
}

// busyCheckReason says what keeps a busy check busy: its name and its
// reason, or that it could not run. The error text stays in the host's
// status: plan strings reach every login.
func busyCheckReason(b *protocol.BusyState) string {
	switch {
	case b.Error != "":
		return b.Name + ": check failed"
	case b.Reason != "":
		return b.Name + ": " + b.Reason
	default:
		return b.Name
	}
}

// hostBusy is the reason of the host's first busy check that is busy,
// whatever its scope; empty when none is.
func hostBusy(h *fleet.Host) string {
	if h.Status == nil {
		return ""
	}

	for i := range h.Status.Busy {
		if b := &h.Status.Busy[i]; b.Busy {
			return busyCheckReason(b)
		}
	}

	return ""
}

// groupScopeBusy is what the host's group-scope checks say to the other
// hosts of its group: the first one that is busy, or, when the host is
// stale and has one, that its busy state is unknown; empty when neither.
func groupScopeBusy(hv *hostView) string {
	if hv.h.Status == nil {
		return ""
	}

	for i := range hv.h.Status.Busy {
		b := &hv.h.Status.Busy[i]

		switch {
		case b.Scope != protocol.BusyScopeGroup:
		case hv.stale:
			return "state unknown (" + hv.h.Name + " is stale)"
		case b.Busy:
			return busyCheckReason(b) + " (on " + hv.h.Name + ")"
		}
	}

	return ""
}

// settleBusy gives every host its busy reason: its own busy check, else the
// busy group-scope check of another host of the group, else, when another
// host that has a group-scope check is stale, that its busy state is unknown.
func (hg *hostGroup) settleBusy() {
	type groupBusy struct {
		host, reason string
	}

	var reasons []groupBusy

	for _, hv := range hg.hosts {
		hv.busy = hostBusy(hv.h)

		if reason := groupScopeBusy(hv); reason != "" {
			reasons = append(reasons, groupBusy{hv.h.Name, reason})
		}
	}

	if len(reasons) == 0 {
		return
	}

	hg.busy = reasons[0].reason

	for _, hv := range hg.hosts {
		if hv.busy != "" {
			continue
		}

		for _, gb := range reasons {
			if gb.host != hv.h.Name {
				hv.busy = gb.reason

				break
			}
		}
	}
}

// hostView is one host with what the pass derives about it.
type hostView struct {
	h *fleet.Host
	// g is the host's host group.
	g *hostGroup
	// weight is the host's validators that are active on chain: those of its
	// counted range with an attestation duty in the newest stored liveness
	// epoch, the whole range while there is no row. Validators without a
	// duty (pending, exited, unknown to the beacon state) count for nothing.
	weight uint64
	// duty is the weight, live how many of the host's validators attested in
	// the newest stored liveness epoch (the weight when there is no row).
	duty      uint64
	live      uint64
	liveKnown bool
	// held: a hold, a hold the host was asked for and has not answered
	// (holdRequested), or a known-offline mark (offline), keeps the host
	// from every lease.
	held          bool
	holdRequested bool
	offline       bool
	// stale: no sync for hostStaleAfter, measured from World.Since at the
	// earliest, or an agent the controller does not serve (incompatible):
	// either way nothing it reports is acted on.
	stale bool
	// incompatible says why the host's agent is not served
	// (fleet.Host.Incompatible); empty when it is.
	incompatible string
	// lease is the host's non-terminal lease.
	lease *fleet.Lease
	// broken are the host's broken marks as the pass leaves them
	// (fleet.Host.Broken); never changed in place.
	broken map[string]string
	// unproven is fleet.Host.Unproven as the pass leaves it.
	unproven *time.Time
	// root and unready are what the host is not ready for by its last sync,
	// as the pass begins (pass.readiness); empty when it is ready.
	root    protocol.ContainerKind
	unready string
	// busy says what keeps the host busy (hostGroup.settleBusy); empty when
	// nothing does.
	busy string
}

// heldReason says what holds the host: its holds, else the hold it was
// asked for.
func (hv *hostView) heldReason() string {
	if !hv.h.Held() && hv.holdRequested {
		return reasonHoldRequested
	}

	return hv.h.HeldReason()
}

func (hv *hostView) allows(verb protocol.Verb) bool {
	return hv.h.Status != nil && slices.Contains(hv.h.Status.Verbs, verb)
}

func (hv *hostView) needs() []protocol.Need {
	if hv.h.Status == nil {
		return nil
	}

	return hv.h.Status.Needs
}

// operation returns the operation of the host's last sync, or nil.
func (hv *hostView) operation() *protocol.Operation {
	if hv.h.Status == nil {
		return nil
	}

	return hv.h.Status.Operation
}

// working reports whether the host works on an operation that no open lease
// of it covers: its agent reports an operation that is not over, and the host
// holds no lease. That is a host whose lease this controller closed without
// the agent's word (it was silent for leaseTtl and is back), or never knew
// (the database was lost). It is down, or about to be, all the same: it
// counts as leased for the budget, the host limit and the gate, and is
// granted nothing until the operation is over. A terminal state of a lease is
// terminal: the lease is not opened again. A stale host reports nothing; what
// it said last is not counted.
func (hv *hostView) working() bool {
	op := hv.operation()

	return hv.lease == nil && !hv.stale && op != nil && !op.Phase.Terminal()
}

// charged reports whether the host counts as down because a lease of it
// failed after it may have disrupted it, and nothing has proven it back since
// (proveHosts). It counts like a host that works without a lease, with its
// full weight, whatever lighter lease it holds. A stale host reports
// nothing; what it said last is not counted.
func (hv *hostView) charged() bool {
	return hv.unproven != nil && !hv.stale
}

// occupied reports whether the host takes a slot: it holds a lease, is
// working without one or is charged.
func (hv *hostView) occupied() bool {
	return hv.lease != nil || hv.working() || hv.charged()
}

// pass is the working state of one reconcile.
type pass struct {
	w   *World
	now time.Time
	set *fleet.Settings

	hosts map[string]*hostView
	names []string
	// hostGroups are the host groups of the hosts, hostGroupNames their
	// names, sorted.
	hostGroups     map[string]*hostGroup
	hostGroupNames []string

	// rollouts are working copies of the open rollouts, oldest first, plus
	// the ones created in this pass.
	rollouts     []*fleet.Rollout
	rolloutByID  map[string]*fleet.Rollout
	origRollouts map[string]*fleet.Rollout
	// dropped are the IDs of the stored rollouts this pass deleted.
	dropped []string

	leases     []*fleet.Lease
	origLeases map[string]*fleet.Lease

	directives     []*fleet.Directive
	origDirectives map[string]*fleet.Directive
	// byHost indexes the directives by host, and members the members of each
	// rollout by host: a pass looks both up per host, and a fleet has many.
	byHost  map[string][]*fleet.Directive
	members map[*fleet.Rollout]*memberIndex

	audit []fleet.AuditEntry

	// rows indexes liveness by host and epoch; newestEpoch is the newest
	// epoch with any row.
	rows        map[string]map[uint64]fleet.Liveness
	newestEpoch uint64
	haveRows    bool

	// needs holds the reported needs per rollout ID and host.
	needs map[string]map[string][]protocol.Need
	// marked names the hosts whose broken marks this pass changed.
	marked map[string]bool
	// first maps a rollout to the lease whose release in this pass was its
	// first success (pauseAfterCanary).
	first map[string]*fleet.Lease
	// moves are the tag moves by host, lookups the lookups the pass asked
	// for, refresh the tags to look up now.
	moves   map[string][]TagMove
	lookups map[string]lookupAnswer
	refresh []string
}

// budgetBefore is the host group's budget as the leases and the liveness
// stand before this pass grants anything. The canary is chosen against it.
func (p *pass) budgetBefore(hg *hostGroup) *budgetState {
	if hg.before == nil {
		hg.before = p.budget(hg)
	}

	return hg.before
}

func newPass(w *World) *pass {
	p := &pass{
		w:              w,
		now:            w.Now,
		set:            &w.Settings,
		hosts:          make(map[string]*hostView, len(w.Hosts)),
		names:          make([]string, 0, len(w.Hosts)),
		hostGroups:     make(map[string]*hostGroup, 1),
		rollouts:       make([]*fleet.Rollout, 0, len(w.Rollouts)+2),
		rolloutByID:    make(map[string]*fleet.Rollout, len(w.Rollouts)+2),
		origRollouts:   make(map[string]*fleet.Rollout, len(w.Rollouts)),
		leases:         make([]*fleet.Lease, 0, len(w.Leases)+2),
		origLeases:     make(map[string]*fleet.Lease, len(w.Leases)),
		directives:     make([]*fleet.Directive, 0, len(w.Directives)+2),
		origDirectives: make(map[string]*fleet.Directive, len(w.Directives)),
		byHost:         make(map[string][]*fleet.Directive, len(w.Directives)),
		members:        make(map[*fleet.Rollout]*memberIndex, len(w.Rollouts)+2),
		rows:           make(map[string]map[uint64]fleet.Liveness, len(w.Hosts)),
		needs:          make(map[string]map[string][]protocol.Need, len(w.Rollouts)+2),
		marked:         make(map[string]bool, 2),
		first:          make(map[string]*fleet.Lease, 1),
		moves:          make(map[string][]TagMove, len(w.TagMoves)+1),
		lookups:        make(map[string]lookupAnswer, len(w.TagMoves)+1),
	}

	p.indexLiveness()

	for _, h := range w.Hosts {
		hv := &hostView{
			h:        h,
			weight:   h.Weight(),
			broken:   h.Broken,
			unproven: h.Unproven,
			held:     h.Held() || h.KnownOffline(w.Now),
			offline:  h.KnownOffline(w.Now),
			stale:    hostStale(h, w.Now, w.Since, w.Settings.HostStaleAfter.Std()),
		}

		if hv.incompatible = h.Incompatible(); hv.incompatible != "" {
			hv.stale = true
		}

		hv.duty, hv.live, hv.liveKnown = p.liveOf(h.Name, hv.weight)
		hv.weight = hv.duty

		p.hosts[h.Name] = hv
		p.names = append(p.names, h.Name)
	}

	slices.Sort(p.names)

	for _, name := range p.names {
		hv := p.hosts[name]
		hv.g = p.hostGroup(hv.h.Group)
		hv.g.hosts = append(hv.g.hosts, hv)
	}

	slices.Sort(p.hostGroupNames)

	for _, hg := range p.hostGroups {
		hg.settleBusy()
	}

	for _, hv := range p.hosts {
		hv.root, hv.unready = p.readiness(hv)
	}

	for _, r := range w.Rollouts {
		c := cloneRollout(r)
		p.rollouts = append(p.rollouts, c)
		p.rolloutByID[c.ID] = c
		p.origRollouts[c.ID] = r
	}

	sortRollouts(p.rollouts)

	for _, l := range w.Leases {
		c := cloneLease(l)
		p.leases = append(p.leases, c)
		p.origLeases[c.ID] = l
	}

	slices.SortFunc(p.leases, func(a, b *fleet.Lease) int {
		return cmp.Or(a.GrantedAt.Compare(b.GrantedAt), cmp.Compare(a.ID, b.ID))
	})

	for _, l := range p.leases {
		if hv := p.hosts[l.Host]; hv != nil && hv.lease == nil {
			hv.lease = l
		}
	}

	for _, d := range w.Directives {
		c := *d
		p.addDirective(&c)
		p.origDirectives[c.ID] = d

		if hv := p.hosts[d.Host]; hv != nil && d.State == fleet.DirectivePending && d.Kind == protocol.DirectiveHold {
			hv.held, hv.holdRequested = true, true
		}
	}

	p.initTagMoves()

	return p
}

// hostGroup returns the host group of the name, created on first use.
func (p *pass) hostGroup(name string) *hostGroup {
	if hg := p.hostGroups[name]; hg != nil {
		return hg
	}

	hg := &hostGroup{name: name, set: p.groupSettings(name), network: true}

	hg.windowOpen = hg.set.GrantWindow.Open(p.now)
	if next, ok := hg.set.GrantWindow.Next(p.now); ok && !hg.windowOpen {
		hg.windowNext = &next
	}

	if p.w.NetworkBinds != nil {
		hg.network = p.w.NetworkBinds(name)
	}

	p.hostGroups[name] = hg
	p.hostGroupNames = append(p.hostGroupNames, name)

	return hg
}

// groupSettings are the effective settings of the host group of the name.
func (p *pass) groupSettings(name string) fleet.Settings {
	if name == "" {
		return p.w.Settings
	}

	layer := p.w.HostGroupSettings[name]

	return p.w.Settings.For(&layer)
}

// rolloutSettings are the effective settings of the rollout's host group.
func (p *pass) rolloutSettings(r *fleet.Rollout) *fleet.Settings {
	if hg := p.hostGroups[r.HostGroup]; hg != nil {
		return &hg.set
	}

	set := p.groupSettings(r.HostGroup)

	return &set
}

// addDirective takes a directive into the pass.
func (p *pass) addDirective(d *fleet.Directive) {
	p.directives = append(p.directives, d)
	p.byHost[d.Host] = append(p.byHost[d.Host], d)
}

// memberIndex maps the hosts of a rollout to their place in its member list,
// as long as the list has the length it was built for.
type memberIndex struct {
	size   int
	byHost map[string]int
}

// member returns the member entry of a host in a rollout, or nil. It is
// Rollout.Host without the scan of the member list.
func (p *pass) member(r *fleet.Rollout, host string) *fleet.RolloutHost {
	idx := p.members[r]
	if idx == nil || idx.size != len(r.Hosts) {
		idx = &memberIndex{size: len(r.Hosts), byHost: make(map[string]int, len(r.Hosts))}

		for i := range r.Hosts {
			idx.byHost[r.Hosts[i].Host] = i
		}

		p.members[r] = idx
	}

	if i, ok := idx.byHost[host]; ok {
		return &r.Hosts[i]
	}

	return nil
}

func (p *pass) indexLiveness() {
	for _, row := range p.w.Liveness {
		byEpoch := p.rows[row.Host]
		if byEpoch == nil {
			byEpoch = make(map[uint64]fleet.Liveness, 4)
			p.rows[row.Host] = byEpoch
		}

		byEpoch[row.Epoch] = row

		if !p.haveRows || row.Epoch > p.newestEpoch {
			p.newestEpoch = row.Epoch
			p.haveRows = true
		}
	}
}

// liveOf returns the host's validators with a duty and those of them that
// attested in the newest stored epoch. A host without a row counts as fully
// live.
func (p *pass) liveOf(host string, weight uint64) (duty, live uint64, known bool) {
	if !p.haveRows {
		return weight, weight, false
	}

	row, ok := p.rows[host][p.newestEpoch]
	if !ok {
		return weight, weight, false
	}

	duty = min(row.Total, weight)

	return duty, min(row.Live, duty), true
}

// later returns the later of two times.
func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}

	return a
}

// hostStale reports whether the host's agent has been silent for longer than
// h.StaleAfter(staleAfter), as far as a scheduler that started at since can
// tell.
func hostStale(h *fleet.Host, now, since time.Time, staleAfter time.Duration) bool {
	return now.Sub(later(h.LastSeen, since)) > h.StaleAfter(staleAfter)
}

// sortRollouts orders rollouts oldest first.
func sortRollouts(rs []*fleet.Rollout) {
	slices.SortStableFunc(rs, func(a, b *fleet.Rollout) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
}

// record appends an audit entry by the scheduler.
func (p *pass) record(action, target string, detail map[string]any) {
	p.audit = append(p.audit, fleet.AuditEntry{
		Time:   p.now,
		Actor:  actorScheduler,
		Action: action,
		Target: target,
		Detail: detail,
	})
}

// setMember moves a member to a state.
func (p *pass) setMember(m *fleet.RolloutHost, state fleet.HostState) {
	if m.State == state {
		return
	}

	m.State = state
	m.UpdatedAt = p.now
	m.SkippedBy = ""
	m.NoWorse = false

	if state == fleet.HostDone || state == fleet.HostExpected {
		m.Error = ""
	}

	if state == fleet.HostLeased {
		m.Served = true
	}
}

// outcome collects what changed against the world.
func (p *pass) outcome(plan *Plan) *Outcome {
	out := &Outcome{
		Audit: p.audit, Plan: plan, Dropped: p.dropped, TagMoves: p.tagMoves(), Refresh: p.refresh,
	}

	for _, name := range p.names {
		if p.marked[name] && !maps.Equal(p.hosts[name].broken, p.hosts[name].h.Broken) {
			out.Broken = append(out.Broken, store.HostBroken{Host: name, Marks: p.hosts[name].broken})
		}

		if hv := p.hosts[name]; !sameTime(hv.unproven, hv.h.Unproven) {
			out.Unproven = append(out.Unproven, store.HostUnproven{Host: name, At: hv.unproven})
		}
	}

	for _, r := range p.rollouts {
		orig := p.origRollouts[r.ID]
		if orig != nil && reflect.DeepEqual(orig, r) {
			continue
		}

		r.UpdatedAt = p.now
		out.Rollouts = append(out.Rollouts, r)
	}

	for _, l := range p.leases {
		if orig := p.origLeases[l.ID]; orig != nil && reflect.DeepEqual(orig, l) {
			continue
		}

		out.Leases = append(out.Leases, l)
	}

	for _, d := range p.directives {
		if orig := p.origDirectives[d.ID]; orig != nil && *orig == *d {
			continue
		}

		d.UpdatedAt = p.now
		out.Directives = append(out.Directives, d)
	}

	return out
}

func cloneRollout(r *fleet.Rollout) *fleet.Rollout {
	c := *r
	c.Hosts = slices.Clone(r.Hosts)
	c.Packages = slices.Clone(r.Packages)
	c.EndedAt = cloneTime(r.EndedAt)

	return &c
}

func cloneLease(l *fleet.Lease) *fleet.Lease {
	c := *l
	c.Needs = slices.Clone(l.Needs)
	c.DisruptedAt = cloneTime(l.DisruptedAt)
	c.AgentDoneAt = cloneTime(l.AgentDoneAt)
	c.SyncedSince = cloneTime(l.SyncedSince)
	c.SyncedUntil = cloneTime(l.SyncedUntil)
	c.ReadyAt = cloneTime(l.ReadyAt)
	c.NoWorseSince = cloneTime(l.NoWorseSince)
	c.NoWorseUntil = cloneTime(l.NoWorseUntil)
	c.EndedAt = cloneTime(l.EndedAt)
	c.Operation = cloneOperation(l.Operation)
	c.PeerChecks = slices.Clone(l.PeerChecks)

	if l.Cancelled != nil {
		cancelled := *l.Cancelled
		c.Cancelled = &cancelled
	}

	if l.Rollouts != nil {
		c.Rollouts = make(map[string]string, len(l.Rollouts))
		for k, v := range l.Rollouts {
			c.Rollouts[k] = v
		}
	}

	return &c
}

func cloneOperation(op *protocol.Operation) *protocol.Operation {
	if op == nil {
		return nil
	}

	c := *op
	c.Steps = slices.Clone(op.Steps)

	if op.Pull != nil {
		pull := *op.Pull
		c.Pull = &pull
	}

	if op.Hooks != nil {
		hooks := *op.Hooks
		hooks.Drain = cloneActionResult(op.Hooks.Drain)
		hooks.Restore = cloneActionResult(op.Hooks.Restore)
		c.Hooks = &hooks
	}

	return &c
}

func cloneActionResult(r *protocol.ActionResult) *protocol.ActionResult {
	if r == nil {
		return nil
	}

	c := *r

	return &c
}

// sameTime reports whether two optional times are both nil or equal.
func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}

	return a.Equal(*b)
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}

	c := *t

	return &c
}
