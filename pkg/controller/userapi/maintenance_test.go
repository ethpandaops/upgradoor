package userapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ethpandaops/upgradoor/pkg/controller/controllertest"
	"github.com/ethpandaops/upgradoor/pkg/controller/fleet"
	"github.com/ethpandaops/upgradoor/pkg/identity"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

func TestMaintenanceWindows(t *testing.T) {
	world, at := outageWorld()
	ended := at(1200)

	ranges := []fleet.HostRange{
		{Host: "a", ValidatorRange: identity.ValidatorRange{Start: 0, End: 64}},
		{Host: "b", ValidatorRange: identity.ValidatorRange{Start: 64, End: 128}},
		{Host: "a", ValidatorRange: identity.ValidatorRange{Start: 200, End: 210}},
	}

	disrupted := func(started time.Time) *protocol.Operation {
		return &protocol.Operation{Disrupted: true, StartedAt: started}
	}

	leases := []*fleet.Lease{
		{ID: "open", Host: "a", State: fleet.LeaseRunning, GrantedAt: at(1300), DisruptedAt: ptr(at(1320)),
			Needs: []protocol.Need{{Kind: protocol.NeedImage}}, Operation: disrupted(at(1305))},
		{ID: "done", Host: "b", State: fleet.LeaseReleased, GrantedAt: at(1150), EndedAt: &ended,
			Needs: []protocol.Need{{Kind: protocol.NeedReboot}}, Operation: disrupted(at(1160))},
		{ID: "failed", Host: "c", State: fleet.LeaseFailed, GrantedAt: at(1100), EndedAt: ptr(at(1110)),
			Operation: disrupted(time.Time{})},
		{ID: "old", Host: "b", State: fleet.LeaseReleased, GrantedAt: at(100), EndedAt: ptr(at(110)),
			Operation: disrupted(at(100))},
		{ID: "expired", Host: "a", State: fleet.LeaseExpired, GrantedAt: at(1250), EndedAt: ptr(at(1260)),
			Operation: disrupted(at(1250))},
		{ID: "independent", Host: "a", State: fleet.LeaseRunning, GrantedAt: at(1350),
			Impact: protocol.ImpactIndependent, Operation: disrupted(at(1350))},
		{ID: "quiet", Host: "b", State: fleet.LeaseReleased, GrantedAt: at(1250), EndedAt: ptr(at(1270)),
			Needs:     []protocol.Need{{Kind: protocol.NeedPackages}},
			Operation: &protocol.Operation{Phase: protocol.PhaseDone, StartedAt: at(1250)}},
		{ID: "pulling", Host: "c", State: fleet.LeaseRunning, GrantedAt: at(1380),
			Operation: &protocol.Operation{Phase: protocol.PhasePulling, StartedAt: at(1380)}},
		{ID: "granted", Host: "c", State: fleet.LeaseGranted, GrantedAt: at(1390)},
	}

	got := maintenanceWindows(leases, ranges, world.health, world.now, at(1000))
	require.Len(t, got.Windows, 3, "only leases that took their host down")

	assert.Equal(t, "failed", got.Windows[0].Lease)
	assert.True(t, got.Windows[0].Failed)
	assert.Equal(t, uint64(1100), *got.Windows[0].FromSlot, "neither disruption nor start known: the grant")
	assert.Empty(t, got.Windows[0].Validators)

	assert.Equal(t, "done", got.Windows[1].Lease)
	assert.Equal(t, "reboot", got.Windows[1].Work)
	assert.Equal(t, uint64(1160), *got.Windows[1].FromSlot, "recorded before DisruptedAt: the operation's start")
	assert.Equal(t, uint64(1200), *got.Windows[1].ToSlot)
	assert.False(t, got.Windows[1].Open)
	assert.Equal(t, []PublicValidatorRange{{Start: 64, End: 128}}, got.Windows[1].Validators)

	assert.Equal(t, "open", got.Windows[2].Lease)
	assert.Equal(t, "image", got.Windows[2].Work)
	assert.Equal(t, uint64(1320), *got.Windows[2].FromSlot, "from the disruption, not the grant")
	assert.True(t, got.Windows[2].Open)
	assert.Equal(t, uint64(1400), *got.Windows[2].ToSlot)
	assert.Equal(t, []PublicValidatorRange{{Start: 0, End: 64}, {Start: 200, End: 210}}, got.Windows[2].Validators)
}

// The windows are read from the store at most once per maintenanceCacheTTL;
// every window length is cut from the same read.
func TestPublicMaintenanceIsCached(t *testing.T) {
	h := newHarness(t, nil)
	now := controllertest.Epoch

	lease := func(id string, ended time.Duration) *fleet.Lease {
		end := now.Add(-ended)

		return &fleet.Lease{
			ID: id, Host: "a", State: fleet.LeaseReleased, GrantedAt: end.Add(-time.Minute), EndedAt: &end,
			DisruptedAt: ptr(end.Add(-30 * time.Second)), Operation: &protocol.Operation{Disrupted: true},
		}
	}

	h.store.Leases = []*fleet.Lease{lease("recent", time.Minute), lease("older", 2*time.Hour)}

	leaseIDs := func(target string) []string {
		rec := h.get(target)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		out := make([]string, 0, 2)
		for _, w := range controllertest.DecodeJSON[Maintenance](t, rec).Windows {
			out = append(out, w.Lease)
		}

		return out
	}

	assert.Equal(t, []string{"older", "recent"}, leaseIDs("/api/v1/public/maintenance"))
	assert.Equal(t, []string{"recent"}, leaseIDs("/api/v1/public/maintenance?window=3600"))

	h.store.SetErr(assert.AnError)
	h.clock.Advance(maintenanceCacheTTL - time.Millisecond)
	assert.Equal(t, []string{"recent"}, leaseIDs("/api/v1/public/maintenance?window=3600"), "from memory")

	h.clock.Advance(time.Millisecond)
	assert.Equal(t, http.StatusInternalServerError, h.get("/api/v1/public/maintenance").Code)

	h.store.SetErr(nil)
	h.store.Leases = h.store.Leases[:1]
	assert.Equal(t, []string{"recent"}, leaseIDs("/api/v1/public/maintenance"), "an error is not kept")
}

func ptr(t time.Time) *time.Time { return &t }

func TestPublicLease(t *testing.T) {
	world, at := outageWorld()
	done := at(1210)

	host := &fleet.Host{
		Name: "a", Validators: []identity.ValidatorRange{{Start: 0, End: 64}},
		Status: &protocol.SyncRequest{Containers: []protocol.Container{{Name: "vc", Kind: protocol.KindVC}}},
	}

	lease := &fleet.Lease{
		ID: "l1", Host: "a", State: fleet.LeaseVerifying, GrantedAt: at(1200), DisruptedAt: ptr(at(1205)),
		AgentDoneAt: &done,
		Needs: []protocol.Need{
			{ID: "cl", Kind: protocol.NeedImage, Image: &protocol.ImageNeed{
				Container: "beacon", Kind: protocol.KindCL, Team: "team", Image: "sigp/lighthouse:unstable",
				FromDigest: "sha256:old", ToDigest: "sha256:new",
			}},
			{ID: "vc", Kind: protocol.NeedImage, Image: &protocol.ImageNeed{
				Container: "vc", Kind: protocol.KindVC, Image: "private/vc:dev", ToDigest: "sha256:vc",
			}},
			{ID: "ov", Kind: protocol.NeedOverride, Override: &protocol.OverrideNeed{
				Container: "vc", Image: "private/vc:override",
			}},
		},
		Operation: &protocol.Operation{
			LeaseID: "l1", Phase: protocol.PhaseVerifying, Disrupted: true, Error: "secret",
			Steps: []protocol.Step{{NeedID: "cl", Status: protocol.StepDone}, {NeedID: "vc", Status: protocol.StepRunning}},
		},
		Error: "secret",
	}

	got := newPublicLease(lease, host, world.health, world.now)

	assert.Equal(t, fleet.LeaseVerifying, got.State)
	assert.Equal(t, protocol.PhaseVerifying, got.Phase)
	assert.Equal(t, uint64(1200), *got.GrantedSlot)
	assert.Equal(t, uint64(1205), *got.DisruptedSlot)
	assert.Equal(t, uint64(1210), *got.AgentDoneSlot)
	assert.Equal(t, []PublicValidatorRange{{Start: 0, End: 64}}, got.Validators)
	require.Len(t, got.Steps, 3)
	assert.Equal(t, PublicLeaseStep{
		Kind: protocol.NeedImage, ContainerKind: protocol.KindCL, Image: "sigp/lighthouse:unstable",
		FromDigest: "sha256:old", ToDigest: "sha256:new", Status: protocol.StepDone,
	}, got.Steps[0])
	assert.Equal(t, PublicLeaseStep{
		Kind: protocol.NeedImage, ContainerKind: protocol.KindVC, Status: protocol.StepRunning,
	}, got.Steps[1])
	assert.Equal(t, PublicLeaseStep{
		Kind: protocol.NeedOverride, ContainerKind: protocol.KindVC, Status: protocol.StepPending,
	}, got.Steps[2])
}
