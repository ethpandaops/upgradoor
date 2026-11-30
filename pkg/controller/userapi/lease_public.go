package userapi

import (
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/ethpandaops/upgradoor/pkg/controller/fleet"
	"github.com/ethpandaops/upgradoor/pkg/controller/httpjson"
	"github.com/ethpandaops/upgradoor/pkg/controller/store"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// PublicLease is the body of GET /api/v1/public/leases/{id}: one lease as
// everybody may watch it. It is built field by field; error texts, readiness
// notes, people, teams and the images of containers other than EL and CL stay
// behind the login.
type PublicLease struct {
	Host       string                 `json:"host"`
	Validators []PublicValidatorRange `json:"validators"`
	State      fleet.LeaseState       `json:"state"`
	Work       string                 `json:"work"`
	Phase      protocol.Phase         `json:"phase,omitempty"`
	Disrupted  bool                   `json:"disrupted,omitempty"`
	Outcome    fleet.LeaseOutcome     `json:"outcome,omitempty"`
	Cancelled  bool                   `json:"cancelled,omitempty"`

	GrantedAt   time.Time  `json:"grantedAt"`
	ExpiresAt   time.Time  `json:"expiresAt"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	DisruptedAt *time.Time `json:"disruptedAt,omitempty"`
	AgentDoneAt *time.Time `json:"agentDoneAt,omitempty"`
	SyncedSince *time.Time `json:"syncedSince,omitempty"`
	ReadyAt     *time.Time `json:"readyAt,omitempty"`
	EndedAt     *time.Time `json:"endedAt,omitempty"`

	GrantedSlot   *uint64 `json:"grantedSlot,omitempty"`
	DisruptedSlot *uint64 `json:"disruptedSlot,omitempty"`
	AgentDoneSlot *uint64 `json:"agentDoneSlot,omitempty"`
	EndedSlot     *uint64 `json:"endedSlot,omitempty"`

	Steps []PublicLeaseStep `json:"steps"`
	Pull  *PublicPull       `json:"pull,omitempty"`

	Now time.Time `json:"now"`
}

// PublicLeaseStep is one need of a lease and how far the agent got with it.
// Image, digests and revision are only given for EL and CL containers, which
// GET /api/v1/public/hosts shows too.
type PublicLeaseStep struct {
	Kind          protocol.NeedKind      `json:"kind"`
	ContainerKind protocol.ContainerKind `json:"containerKind,omitempty"`
	Image         string                 `json:"image,omitempty"`
	FromDigest    string                 `json:"fromDigest,omitempty"`
	ToDigest      string                 `json:"toDigest,omitempty"`
	ToRevision    string                 `json:"toRevision,omitempty"`
	Status        protocol.StepStatus    `json:"status"`
}

// PublicPull is how far the image pull in flight got.
type PublicPull struct {
	Attempt     int   `json:"attempt,omitempty"`
	BytesDone   int64 `json:"bytesDone,omitempty"`
	BytesTotal  int64 `json:"bytesTotal,omitempty"`
	LayersDone  int   `json:"layersDone,omitempty"`
	LayersTotal int   `json:"layersTotal,omitempty"`
}

var leaseIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// handlePublicLease serves GET /api/v1/public/leases/{id}.
func (s *Handler) handlePublicLease(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	id := r.PathValue("id")
	if !leaseIDPattern.MatchString(id) {
		httpjson.Error(s.log, w, http.StatusNotFound, "unknown lease")

		return
	}

	lease, err := s.opts.Store.GetLease(ctx, id)

	switch {
	case err == nil && !lease.Recheck:
	case err == nil, errors.Is(err, store.ErrNotFound):
		httpjson.Error(s.log, w, http.StatusNotFound, "unknown lease")

		return
	default:
		httpjson.InternalError(s.log, w, r, err)

		return
	}

	host, err := s.opts.Store.GetHost(ctx, lease.Host)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		httpjson.InternalError(s.log, w, r, err)

		return
	}

	health := s.opts.Beacon.Health()

	httpjson.Write(s.log, w, http.StatusOK, newPublicLease(lease, host, &health, s.now()))
}

func newPublicLease(l *fleet.Lease, host *fleet.Host, health *fleet.NetworkHealth, now time.Time) PublicLease {
	out := PublicLease{
		Host:        l.Host,
		Validators:  []PublicValidatorRange{},
		State:       l.State,
		Work:        leaseWork(l),
		Outcome:     l.Outcome,
		Cancelled:   l.Cancelled != nil,
		GrantedAt:   l.GrantedAt.UTC(),
		ExpiresAt:   l.ExpiresAt.UTC(),
		DisruptedAt: utcPtr(l.DisruptedAt),
		AgentDoneAt: utcPtr(l.AgentDoneAt),
		SyncedSince: utcPtr(l.SyncedSince),
		ReadyAt:     utcPtr(l.ReadyAt),
		EndedAt:     utcPtr(l.EndedAt),
		Steps:       make([]PublicLeaseStep, 0, len(l.Needs)),
		Now:         now.UTC(),
	}

	if host != nil {
		out.Validators = publicValidators(host.Validators)
	}

	out.GrantedSlot = slotOf(health, &out.GrantedAt)
	out.DisruptedSlot = slotOf(health, out.DisruptedAt)
	out.AgentDoneSlot = slotOf(health, out.AgentDoneAt)
	out.EndedSlot = slotOf(health, out.EndedAt)

	status := map[string]protocol.StepStatus{}

	if op := l.Operation; op != nil {
		out.Phase = op.Phase
		out.Disrupted = op.Disrupted

		if !op.StartedAt.IsZero() {
			started := op.StartedAt.UTC()
			out.StartedAt = &started
		}

		for _, step := range op.Steps {
			status[step.NeedID] = step.Status
		}

		if op.Pull != nil && op.Phase == protocol.PhasePulling {
			out.Pull = &PublicPull{
				Attempt: op.Pull.Attempt, BytesDone: op.Pull.BytesDone, BytesTotal: op.Pull.BytesTotal,
				LayersDone: op.Pull.LayersDone, LayersTotal: op.Pull.LayersTotal,
			}
		}
	}

	for i := range l.Needs {
		need := &l.Needs[i]

		step := PublicLeaseStep{Kind: need.Kind, Status: status[need.ID]}
		if step.Status == "" {
			step.Status = protocol.StepPending
		}

		switch {
		case need.Image != nil:
			step.ContainerKind = need.Image.Kind
			if publicKind(step.ContainerKind) {
				step.Image, step.FromDigest = need.Image.Image, need.Image.FromDigest
				step.ToDigest, step.ToRevision = need.Image.ToDigest, need.Image.ToRevision
			}
		case need.Spec != nil:
			step.ContainerKind = need.Spec.Kind
			if publicKind(step.ContainerKind) {
				step.Image, step.FromDigest = need.Spec.Image, need.Spec.FromDigest
				step.ToDigest, step.ToRevision = need.Spec.ToDigest, need.Spec.ToRevision
			}
		case need.Override != nil:
			step.ContainerKind = hostContainerKind(host, need.Override.Container)
		}

		out.Steps = append(out.Steps, step)
	}

	return out
}

func publicKind(kind protocol.ContainerKind) bool {
	return kind == protocol.KindEL || kind == protocol.KindCL
}

func hostContainerKind(host *fleet.Host, name string) protocol.ContainerKind {
	if host == nil || host.Status == nil {
		return ""
	}

	for i := range host.Status.Containers {
		if host.Status.Containers[i].Name == name {
			return host.Status.Containers[i].Kind
		}
	}

	return ""
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}

	u := t.UTC()

	return &u
}

func slotOf(health *fleet.NetworkHealth, t *time.Time) *uint64 {
	if t == nil {
		return nil
	}

	slot, ok := health.SlotAt(*t)
	if !ok {
		return nil
	}

	return &slot
}
