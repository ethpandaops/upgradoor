package fleet

import (
	"slices"
	"strings"
	"time"

	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// RolloutKind is the kind of cause a rollout groups needs by.
type RolloutKind string

// Rollout kinds.
const (
	// RolloutGroup: the containers of one kind of one team (or of the kind
	// alone for containers without a team, of one image for unlabelled ones)
	// moving to one target: the new digests of their tags and what a soft
	// deploy changed (managed.yaml on the host). One lease per host serves
	// the whole unit.
	RolloutGroup RolloutKind = "group"
	// RolloutPackages: one set of blocked package target versions.
	RolloutPackages RolloutKind = "packages"
	// RolloutReboot: hosts that report a reboot need.
	RolloutReboot RolloutKind = "reboot"
	// RolloutManual: a staggered roll or reboot of a selection requested by
	// a person.
	RolloutManual RolloutKind = "manual"
	// RolloutLocal: what one host asks for itself: its overrides file says
	// something else than a container runs, or a roll was requested on the
	// host. It has one member, the host.
	RolloutLocal RolloutKind = "local"
	// RolloutAction: one host action (Rollout.Action), on the hosts whose
	// agents report it due, or on a selection a person started it on.
	RolloutAction RolloutKind = "action"
)

// KeyManualPrefix starts the key of a rollout that serves the needs of
// directives: a manual roll or reboot, or a host action a person started.
const KeyManualPrefix = "manual:"

// RolloutTarget is one part of the target of a group rollout: a tag that
// moved to a digest, or a container that a soft deploy moves to another
// image or command line.
type RolloutTarget struct {
	// Image is the tag reference; Digest and Revision what it moves to.
	Image    string `json:"image"`
	Digest   string `json:"digest"`
	Revision string `json:"revision,omitempty"`
	// Spec is the key of a soft deploy (protocol.SpecNeed.Key); empty for a
	// tag that moved. Container names the container it was first reported
	// for, FromImage the image it ran there when that was another one, Flags
	// that its command line changes and Command how (the key covers it, so
	// it holds for every host of the target); absent from older agents.
	Spec      string                 `json:"spec,omitempty"`
	Container string                 `json:"container,omitempty"`
	FromImage string                 `json:"fromImage,omitempty"`
	Flags     bool                   `json:"flags,omitempty"`
	Command   *protocol.CommandDelta `json:"command,omitempty"`
	// Deployed: every host that asks for the moved tag was deployed by
	// Ansible while it pointed at Digest (protocol.ImageNeed.Deployed).
	Deployed bool `json:"deployed,omitempty"`
}

// RolloutState is the lifecycle state of a rollout.
type RolloutState string

// Rollout states. Completed, Superseded and Aborted are terminal.
const (
	// RolloutActive: hosts are being served (or waiting for budget, gate,
	// approval or a pause to lift; see the plan for the reason).
	RolloutActive RolloutState = "active"
	// RolloutHalted: a host failed. Nothing more is granted for this cause
	// until a person retries or the cause is superseded (a newer digest).
	// For image rollouts this is what "the digest is blocked" means.
	RolloutHalted RolloutState = "halted"
	// RolloutCompleted: no member host has the need any more.
	RolloutCompleted RolloutState = "completed"
	// RolloutSuperseded: the cause changed (the tag moved to a newer digest,
	// newer package versions appeared) before the rollout finished.
	RolloutSuperseded RolloutState = "superseded"
	// RolloutAborted: a person closed the rollout. That is final: a group or
	// packages rollout's target is not rolled again (open skips its key)
	// until the target changes or someone rolls it by hand.
	RolloutAborted RolloutState = "aborted"
)

// OpenRolloutStates lists the states of a rollout that is not Terminal.
func OpenRolloutStates() []RolloutState {
	return []RolloutState{RolloutActive, RolloutHalted}
}

// Terminal reports whether no further transition is possible.
func (s RolloutState) Terminal() bool {
	return s == RolloutCompleted || s == RolloutSuperseded || s == RolloutAborted
}

// Rollout is a group of hosts that share one cause.
type Rollout struct {
	ID   string      `json:"id"`
	Kind RolloutKind `json:"kind"`
	// Key identifies the cause. At most one non-terminal rollout exists per
	// key:
	//   unit:<kind>[#<team>]@<digest of the targets>
	//   unit:/<image>@<digest of the targets> (unlabelled containers)
	//   packages:<protocol.PackagesKey>
	//   reboot
	//   manual:<rollout id> (also an action a person started)
	//   local:<host>:<digest of the IDs of the host's local needs>
	//   action:<action name>
	Key string `json:"key"`
	// HostGroup is the host group whose hosts the rollout serves; empty is
	// the default host group.
	HostGroup string `json:"hostGroup,omitempty"`
	// Title is a one-line description for people.
	Title string `json:"title"`

	// ContainerKind and Team are the unit a group rollout moves (empty kind:
	// unlabelled containers, empty team: containers without one); Targets
	// what it moves the unit's containers to, sorted.
	ContainerKind protocol.ContainerKind `json:"containerKind,omitempty"`
	Team          string                 `json:"team,omitempty"`
	Targets       []RolloutTarget        `json:"targets,omitempty"`
	// Packages is set for packages rollouts.
	Packages []protocol.PackageChange `json:"packages,omitempty"`
	// Action is the host action of an action rollout.
	Action string `json:"action,omitempty"`
	// PauseAfterCanary pauses the rollout at its first success, next to the
	// settings of the kind it serves.
	PauseAfterCanary bool `json:"pauseAfterCanary,omitempty"`

	State RolloutState `json:"state"`
	// Reason explains State halted / aborted / superseded.
	Reason string `json:"reason,omitempty"`
	// Paused stops new grants for this rollout only.
	Paused bool `json:"paused"`
	// PauseReason says why the rollout is paused when it is not simply a
	// person's pause: the scheduler paused it after its canary, or a person
	// aborted it. Empty once it is resumed.
	PauseReason string `json:"pauseReason,omitempty"`
	// Approved is set by a person for a rollout whose policy is manual.
	Approved bool `json:"approved"`
	// Force skips the order inside the rollout and the readiness check (never
	// the budget).
	Force bool `json:"force"`
	// IgnoreBudget additionally skips the budget and the network gate. It
	// can only be set explicitly by a person and is audited.
	IgnoreBudget bool `json:"ignoreBudget"`
	// IgnoreGate lets the rollout's leases pass a closed network gate, for
	// any of its reasons. Budget, host limit and order still apply. Only a
	// person sets it; audited.
	IgnoreGate bool `json:"ignoreGate"`
	// IgnoreWindow lets the rollout's leases pass a closed grant window.
	// IgnoreBudget does not imply it. Only a person sets it; audited.
	IgnoreWindow bool `json:"ignoreWindow"`
	// Canary is the host that goes alone until the rollout has its first
	// success. Empty for a forced rollout and for a rollout with a single
	// member. A rollout whose broken hosts went first has none until the
	// first of them succeeds; that host is its canary then.
	Canary string `json:"canary,omitempty"`

	CreatedBy string     `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`

	Hosts []RolloutHost `json:"hosts"`
}

// PassesGate reports whether the rollout's leases pass a closed network
// gate: IgnoreGate, or IgnoreBudget, which implies it.
func (r *Rollout) PassesGate() bool {
	return r.IgnoreGate || r.IgnoreBudget
}

// Directed reports whether the rollout serves the needs of directives
// (KeyManualPrefix).
func (r *Rollout) Directed() bool {
	return strings.HasPrefix(r.Key, KeyManualPrefix)
}

// Deployed reports whether every target of the rollout is an Ansible
// deploy (RolloutTarget.Spec or Deployed); a rollout without targets is not.
func (r *Rollout) Deployed() bool {
	return len(r.Targets) > 0 && !slices.ContainsFunc(r.Targets, func(t RolloutTarget) bool {
		return t.Spec == "" && !t.Deployed
	})
}

// Host returns the member entry for a host name, or nil.
func (r *Rollout) Host(name string) *RolloutHost {
	for i := range r.Hosts {
		if r.Hosts[i].Host == name {
			return &r.Hosts[i]
		}
	}

	return nil
}

// HostState is the state of one host inside a rollout.
type HostState string

// Host states inside a rollout.
const (
	// HostExpected: the controller expects the host to report the need (it
	// runs the image at another digest) but it has not yet.
	HostExpected HostState = "expected"
	// HostPending: the need is reported; waiting for a slot.
	HostPending HostState = "pending"
	// HostLeased: a lease that includes this rollout's need is open.
	HostLeased HostState = "leased"
	// HostDone: served and ready (LeaseID names the released lease), its need
	// went away after a lease of the rollout served it, or its step was done
	// in a lease that failed on another step (both without LeaseID). A member
	// whose need goes away before any lease served it leaves the rollout.
	HostDone HostState = "done"
	// HostFailed: the lease failed.
	HostFailed HostState = "failed"
	// HostCancelled: a person ended the member's lease (end-lease). The
	// member waits for a retry, which serves it again, or a skip; it is not
	// granted until then and keeps the rollout open.
	HostCancelled HostState = "cancelled"
	// HostSkipped: the host is left out of this rollout: a person skipped it
	// (RolloutHost.SkippedBy), the host was forgotten, or its agent rejected
	// the directive of a manual rollout.
	HostSkipped HostState = "skipped"
	// HostAborted: the rollout was aborted before the host was served. A
	// member that held a lease then gets the outcome of that lease instead.
	HostAborted HostState = "aborted"
)

// Settled reports whether the host is no longer waited for.
func (s HostState) Settled() bool {
	return s == HostDone || s == HostSkipped || s == HostAborted
}

// Stage is the place of a host inside a rollout: hosts the change already
// broke go first, then one canary alone, then the rest. It is set anew in
// every reconcile of an open rollout for the members that wait, from the
// hosts' marks (Host.Broken) and Rollout.Canary; a member that was served
// keeps the stage it was served in.
type Stage int

// Stages, in serving order. The zero value is no stage.
const (
	// StageRepair: a member whose host is broken for the rollout's unit: its
	// last lease for the same thing (the image reference, the packages)
	// failed. It waits for no canary, and the other members wait for it.
	StageRepair Stage = iota + 1
	// StageCanary: the one host that goes first of the others, alone.
	StageCanary
	// StageRest: every other member, as the budget and the host limit allow.
	StageRest
)

// RolloutHost is one member host of a rollout.
type RolloutHost struct {
	Host  string    `json:"host"`
	State HostState `json:"state"`
	Stage Stage     `json:"stage"`
	// NeedID is the host's need served by this rollout, once reported.
	NeedID  string `json:"needId,omitempty"`
	LeaseID string `json:"leaseId,omitempty"`
	// Error is the failure reason for HostFailed, or why a skipped host is
	// left out.
	Error string `json:"error,omitempty"`
	// SkippedBy names the person who skipped the host; empty for a host the
	// scheduler left out by itself. In a rollout of an observed cause such a
	// skip keeps the rollout open while the host still has the need.
	SkippedBy string `json:"skippedBy,omitempty"`
	// Served: a lease of the rollout was granted for the member.
	Served bool `json:"-"`
	// NoWorse marks a member done through a lease released as no worse than
	// before it (OutcomeNoWorse): no success of the rollout.
	NoWorse   bool      `json:"noWorse,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// LeaseState is the lifecycle state of a lease.
type LeaseState string

// Lease states. Released, Failed and Expired are terminal. A host is
// "holding a lease" in every non-terminal state.
const (
	// LeaseGranted: offered; the agent has not reported an operation yet.
	LeaseGranted LeaseState = "granted"
	// LeaseRunning: the agent reports a non-terminal phase.
	LeaseRunning LeaseState = "running"
	// LeaseVerifying: the agent reported done; the controller is waiting
	// for its own readiness check (the node back at head with peers and
	// the host's validators attesting again).
	LeaseVerifying LeaseState = "verifying"
	// LeaseReleased: ready; the slot is free again.
	LeaseReleased LeaseState = "released"
	// LeaseFailed: the agent reported failed, went silent past the expiry,
	// or readiness did not arrive in time.
	LeaseFailed LeaseState = "failed"
	// LeaseExpired: the agent never started and the lease ran out, or it
	// finished without running a step (every one superseded, refused or
	// deferred). Not a failure.
	LeaseExpired LeaseState = "expired"
	// LeaseCancelled: a person ended the lease (Lease.Cancelled) and it is
	// over. Not a failure.
	LeaseCancelled LeaseState = "cancelled"
)

// OpenLeaseStates lists the states in which a lease holds a slot: the ones
// that are not Terminal.
func OpenLeaseStates() []LeaseState {
	return []LeaseState{LeaseGranted, LeaseRunning, LeaseVerifying}
}

// Terminal reports whether the lease no longer holds a slot.
func (s LeaseState) Terminal() bool {
	return s == LeaseReleased || s == LeaseFailed || s == LeaseExpired || s == LeaseCancelled
}

// LeaseCancel is the mark of a lease that a person ended while it was open
// (the end-lease action). The lease stays open and keeps its slot until its
// agent reports, and then ends as cancelled; an agent that goes silent fails
// it.
type LeaseCancel struct {
	At time.Time `json:"at"`
	// By is the person, as recorded in the audit log.
	By string `json:"by"`
	// State is the state the lease was in when it was cancelled. It is for
	// people (audit, UI): no decision reads it.
	State  LeaseState `json:"state"`
	Reason string     `json:"reason,omitempty"`
}

// LeaseApproval is the mark of a verifying lease that a person approved (the
// approve-lease action): the next reconcile releases it as ready, whatever
// the readiness check says.
type LeaseApproval struct {
	At time.Time `json:"at"`
	// By is the person, as recorded in the audit log.
	By     string `json:"by"`
	Reason string `json:"reason,omitempty"`
}

// PeerCheck is the comparison of one client's peer count with the fleet in
// the readiness check of a lease.
type PeerCheck struct {
	// Layer is "EL" or "CL".
	Layer string `json:"layer"`
	// Peers is what the host's client reported, Median the median of the
	// reference hosts, Needs the share of it that the host must have.
	Peers  int `json:"peers"`
	Median int `json:"median"`
	Needs  int `json:"needs"`
}

// LeaseOutcome says how the readiness check of a lease whose host was not
// ready before it ended.
type LeaseOutcome string

// Lease outcomes.
const (
	// OutcomeRecovered: the host passed the full readiness check.
	OutcomeRecovered LeaseOutcome = "recovered"
	// OutcomeNoWorse: released after BaselineGrace without passing it, no
	// signal worse than in the baseline.
	OutcomeNoWorse LeaseOutcome = "no-worse"
	// OutcomeWorse: failed with a signal worse than in the baseline.
	OutcomeWorse LeaseOutcome = "worse"
)

// LeaseBaseline is the host's state at grant time, from its last sync.
type LeaseBaseline struct {
	// At is the time of that sync.
	At   time.Time           `json:"at"`
	Node protocol.NodeHealth `json:"node"`
	// Duty, Live and LiveKnown are the host's validators with a duty and
	// those that attested in the newest liveness epoch.
	Duty      uint64 `json:"duty"`
	Live      uint64 `json:"live"`
	LiveKnown bool   `json:"liveKnown"`
	// Containers are the managed containers.
	Containers []BaselineContainer `json:"containers,omitempty"`
	// BelowFleet says which client had fewer peers than the fleet allows.
	BelowFleet string `json:"belowFleet,omitempty"`
	// Unready says why the host was not ready; empty when it was.
	Unready string `json:"unready,omitempty"`
	// Root is the component the unreadiness starts at: el, cl, a probed
	// kind or vc; empty when none.
	Root protocol.ContainerKind `json:"root,omitempty"`
	// FailingChecks names the health checks that were not healthy.
	FailingChecks []string `json:"failingChecks,omitempty"`
}

// BaselineContainer is one managed container in a LeaseBaseline.
type BaselineContainer struct {
	Name         string                 `json:"name"`
	Kind         protocol.ContainerKind `json:"kind,omitempty"`
	State        string                 `json:"state"`
	RestartCount int                    `json:"restartCount"`
}

// Lease is a slot granted to one host.
type Lease struct {
	ID    string     `json:"id"`
	Host  string     `json:"host"`
	State LeaseState `json:"state"`
	// Needs are the granted needs; Rollouts maps each need ID to the
	// rollout it is served for.
	Needs    []protocol.Need   `json:"needs"`
	Rollouts map[string]string `json:"rollouts"`

	// Weight is the host's validator weight at grant time; Charged is the
	// part of it that was live at grant time, i.e. what the grant cost the
	// budget. Both are for people: no decision reads them.
	Weight  uint64 `json:"weight"`
	Charged uint64 `json:"charged"`
	// Impact is the class of the lease: the heaviest impact class of the
	// containers its needs are about, node for packages and reboots. It
	// decides which limit the lease counts for and how readiness is judged.
	Impact protocol.Impact `json:"impact,omitempty"`
	// Force: readiness is not awaited; the lease is released as soon as the
	// agent reports done.
	Force bool `json:"force"`
	// GrantedBy is "scheduler" or the person behind a manual action.
	GrantedBy string `json:"grantedBy"`

	GrantedAt time.Time `json:"grantedAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	// DisruptedAt is the sync that first reported the operation as
	// disrupting the host; never moved afterwards.
	DisruptedAt *time.Time `json:"disruptedAt,omitempty"`
	// AgentDoneAt is when the agent first reported a terminal phase.
	AgentDoneAt *time.Time `json:"agentDoneAt,omitempty"`
	// SyncedSince is the start of the current unbroken run of syncs, after
	// the agent's done report, in which the host's node probes reported the
	// node at head with enough peers. It is what the node part of the
	// readiness check measures; nil while there is no such run.
	SyncedSince *time.Time `json:"syncedSince,omitempty"`
	// SyncedUntil is the newest sync of that run. A sync that comes more than
	// hostStaleAfter after it starts a new run.
	SyncedUntil *time.Time `json:"syncedUntil,omitempty"`
	// Baseline is the host's state at grant time; nil when its last sync was
	// too old. A host that was not ready then is held to no worse than that
	// once BaselineGrace has passed.
	Baseline *LeaseBaseline `json:"baseline,omitempty"`
	// NoWorseSince and NoWorseUntil are the run of syncs, after the done
	// report, in which no signal was worse than in the baseline; same run
	// rules as SyncedSince.
	NoWorseSince *time.Time `json:"noWorseSince,omitempty"`
	NoWorseUntil *time.Time `json:"noWorseUntil,omitempty"`
	// Outcome is set at the end of a lease whose host was not ready before it.
	Outcome LeaseOutcome `json:"outcome,omitempty"`
	EndedAt *time.Time   `json:"endedAt,omitempty"`

	// Operation is the agent's last report for this lease.
	Operation *protocol.Operation `json:"operation,omitempty"`
	// Readiness is a one-line progress note while verifying.
	Readiness string `json:"readiness,omitempty"`
	// ReadyAt is when the node check passes if the host stays at head with
	// peers; set only while the note says it waits for that run to span the
	// required epochs.
	ReadyAt *time.Time `json:"readyAt,omitempty"`
	// PeerChecks is the comparison with the fleet that the last readiness
	// check made, per client it applied to. It is for people: no decision
	// reads it.
	PeerChecks []PeerCheck `json:"peerChecks,omitempty"`
	// Error is the failure reason for LeaseFailed.
	Error string `json:"error,omitempty"`
	// Cancelled is set once a person ended the lease. While the lease is
	// open the agent is told with every sync (protocol.Lease.Cancel) and
	// stops after the step in progress.
	Cancelled *LeaseCancel `json:"cancelled,omitempty"`
	// Approved is set once a person approved the verifying lease.
	Approved *LeaseApproval `json:"approved,omitempty"`
	// Recheck marks a lease that only repeats the readiness check of a
	// failed lease whose steps the agent did, after a person retried its
	// host. It starts verifying, carries that lease's needs and operation
	// and is never offered to the agent.
	Recheck bool `json:"recheck,omitempty"`
}

// DirectiveState is the controller-side state of a directive.
type DirectiveState string

// Directive states.
const (
	DirectivePending   DirectiveState = "pending"  // sent until acknowledged
	DirectiveAccepted  DirectiveState = "accepted" // agent took it
	DirectiveRejected  DirectiveState = "rejected" // agent refused it
	DirectiveCancelled DirectiveState = "cancelled"
)

// Directive is an instruction queued for one host.
type Directive struct {
	protocol.Directive

	Host  string         `json:"host"`
	State DirectiveState `json:"state"`
	// RolloutID links a roll / reboot directive to its manual rollout.
	RolloutID string    `json:"rolloutId,omitempty"`
	Error     string    `json:"error,omitempty"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// AuditEntry is one line of the audit trail.
type AuditEntry struct {
	ID   int64     `json:"id"`
	Time time.Time `json:"time"`
	// Actor is the person's email (or token subject), "scheduler",
	// "agent:<host>" or "anonymous" when the API runs open.
	Actor string `json:"actor"`
	// Action is a dotted verb: settings.update, action.roll, action.reboot,
	// action.hold, action.unhold, action.pause, action.resume, action.skip,
	// action.retry, action.abort, action.forget, host.registered,
	// host.certificate-changed, lease.granted, lease.released, lease.failed,
	// rollout.created, rollout.halted, rollout.completed, ...
	Action string `json:"action"`
	// Target is the host, rollout or setting the entry is about.
	Target string `json:"target,omitempty"`
	// Detail is free-form JSON; for changes it has "before" and "after".
	Detail map[string]any `json:"detail,omitempty"`
}
