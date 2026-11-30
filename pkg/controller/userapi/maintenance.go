package userapi

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/ethpandaops/upgradoor/pkg/controller/fleet"
	"github.com/ethpandaops/upgradoor/pkg/controller/httpjson"
	"github.com/ethpandaops/upgradoor/pkg/controller/store"
	"github.com/ethpandaops/upgradoor/pkg/identity"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

const (
	defaultMaintenanceWindow = 24 * 3600
	maxMaintenanceWindow     = 14 * 24 * 3600
	// maintenanceCacheTTL is how long the windows are served from memory.
	maintenanceCacheTTL = 5 * time.Second
)

// Maintenance is the body of GET /api/v1/public/maintenance.
type Maintenance struct {
	Windows []MaintenanceWindow `json:"windows"`
}

// MaintenanceWindow is one span during which upgradoor held a host down.
type MaintenanceWindow struct {
	Lease      string                 `json:"lease"`
	Host       string                 `json:"host"`
	Validators []PublicValidatorRange `json:"validators"`
	From       time.Time              `json:"from"`
	To         time.Time              `json:"to"`
	FromSlot   *uint64                `json:"fromSlot,omitempty"`
	ToSlot     *uint64                `json:"toSlot,omitempty"`
	Open       bool                   `json:"open,omitempty"`
	Work       string                 `json:"work"`
	Failed     bool                   `json:"failed,omitempty"`
}

// PublicValidatorRange is a half-open range of validator indices.
type PublicValidatorRange struct {
	Start uint64 `json:"start"`
	End   uint64 `json:"end"`
}

func publicValidators(ranges []identity.ValidatorRange) []PublicValidatorRange {
	out := make([]PublicValidatorRange, 0, len(ranges))
	for _, r := range ranges {
		out = append(out, PublicValidatorRange{Start: r.Start, End: r.End})
	}

	return out
}

// handlePublicMaintenance serves GET /api/v1/public/maintenance?window=<seconds>.
func (s *Handler) handlePublicMaintenance(w http.ResponseWriter, r *http.Request) {
	window := time.Duration(defaultMaintenanceWindow) * time.Second

	if raw := r.URL.Query().Get("window"); raw != "" {
		seconds, err := strconv.Atoi(raw)
		if err != nil || seconds < minSlotWindow {
			httpjson.BadRequest(s.log, w,
				httpjson.BadRequestf("window must be a number of seconds, at least %d", minSlotWindow))

			return
		}

		window = time.Duration(min(seconds, maxMaintenanceWindow)) * time.Second
	}

	at, windows, err := s.maintenance.get(r.Context(), s)
	if err != nil {
		httpjson.InternalError(s.log, w, r, err)

		return
	}

	since := at.Add(-window)
	out := Maintenance{Windows: make([]MaintenanceWindow, 0, len(windows))}

	for i := range windows {
		if windows[i].To.After(since) {
			out.Windows = append(out.Windows, windows[i])
		}
	}

	httpjson.Write(s.log, w, http.StatusOK, out)
}

// maintenanceCache holds the windows of the longest window for
// maintenanceCacheTTL; every answer is cut from them. One load at a time:
// concurrent requests wait for it.
type maintenanceCache struct {
	mu      sync.Mutex
	at      time.Time
	windows []MaintenanceWindow
}

func (c *maintenanceCache) get(ctx context.Context, s *Handler) (time.Time, []MaintenanceWindow, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := s.now()
	if !c.at.IsZero() && !now.Before(c.at) && now.Sub(c.at) < maintenanceCacheTTL {
		return c.at, c.windows, nil
	}

	since := now.Add(-maxMaintenanceWindow * time.Second)

	leases, err := s.opts.Store.ListLeases(ctx, store.LeaseFilter{EndsAfter: since, Limit: maxOutageLeases})
	if err != nil {
		return time.Time{}, nil, err
	}

	ranges, err := s.opts.Store.ValidatorRanges(ctx)
	if err != nil {
		return time.Time{}, nil, err
	}

	health := s.opts.Beacon.Health()

	c.at = now
	c.windows = maintenanceWindows(leases, ranges.Ranges, &health, now, since).Windows

	return c.at, c.windows, nil
}

func maintenanceWindows(
	leases []*fleet.Lease, ranges []fleet.HostRange, health *fleet.NetworkHealth, now, since time.Time,
) Maintenance {
	validators := make(map[string][]identity.ValidatorRange, len(leases))
	for _, r := range ranges {
		validators[r.Host] = append(validators[r.Host], r.ValidatorRange)
	}

	out := Maintenance{Windows: make([]MaintenanceWindow, 0, len(leases))}

	for _, l := range leases {
		if l.Recheck || l.State == fleet.LeaseExpired || l.Impact == protocol.ImpactIndependent || !leaseDisrupted(l) {
			continue
		}

		from := disruptedAt(l)

		end := leaseEnd(l, now)
		if end.Before(from) {
			end = from
		}

		if !end.After(since) {
			continue
		}

		mw := MaintenanceWindow{
			Lease:      l.ID,
			Host:       l.Host,
			Validators: publicValidators(validators[l.Host]),
			From:       from.UTC(),
			To:         end.UTC(),
			Open:       !l.State.Terminal(),
			Work:       leaseWork(l),
			Failed:     l.State == fleet.LeaseFailed,
		}

		if slot, ok := health.SlotAt(mw.From); ok {
			mw.FromSlot = &slot
		}

		if slot, ok := health.SlotAt(mw.To); ok {
			mw.ToSlot = &slot
		}

		out.Windows = append(out.Windows, mw)
	}

	slices.SortFunc(out.Windows, func(a, b MaintenanceWindow) int {
		return cmp.Or(a.From.Compare(b.From), cmp.Compare(a.Host, b.Host))
	})

	return out
}

// leaseDisrupted reports whether the agent took something down for the lease.
func leaseDisrupted(l *fleet.Lease) bool {
	return l.DisruptedAt != nil || (l.Operation != nil && l.Operation.Disrupted)
}

// disruptedAt is when the lease started to disrupt its host. Leases recorded
// without DisruptedAt fall back to the start of the operation, then to the
// grant.
func disruptedAt(l *fleet.Lease) time.Time {
	switch {
	case l.DisruptedAt != nil:
		return *l.DisruptedAt
	case l.Operation != nil && !l.Operation.StartedAt.IsZero():
		return l.Operation.StartedAt
	default:
		return l.GrantedAt
	}
}
