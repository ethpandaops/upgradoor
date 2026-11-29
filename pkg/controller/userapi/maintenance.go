package userapi

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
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
	ctx := r.Context()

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

	health := s.opts.Beacon.Health()
	now := s.now()
	since := now.Add(-window)

	leases, err := s.opts.Store.ListLeases(ctx, store.LeaseFilter{EndsAfter: since, Limit: maxOutageLeases})
	if err != nil {
		httpjson.InternalError(s.log, w, r, err)

		return
	}

	hosts, err := s.opts.Store.ListHosts(ctx)
	if err != nil {
		httpjson.InternalError(s.log, w, r, err)

		return
	}

	httpjson.Write(s.log, w, http.StatusOK, maintenanceWindows(leases, hosts, &health, now, since))
}

func maintenanceWindows(
	leases []*fleet.Lease, hosts []*fleet.Host, health *fleet.NetworkHealth, now, since time.Time,
) Maintenance {
	validators := make(map[string][]identity.ValidatorRange, len(hosts))
	for _, host := range hosts {
		validators[host.Name] = host.Validators
	}

	out := Maintenance{Windows: make([]MaintenanceWindow, 0, len(leases))}

	for _, l := range leases {
		if l.Recheck || l.State == fleet.LeaseExpired || l.Impact == protocol.ImpactIndependent {
			continue
		}

		end := leaseEnd(l, now)
		if !end.After(since) {
			continue
		}

		mw := MaintenanceWindow{
			Lease:      l.ID,
			Host:       l.Host,
			Validators: publicValidators(validators[l.Host]),
			From:       l.GrantedAt.UTC(),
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
