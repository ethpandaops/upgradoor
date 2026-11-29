package userapi

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ethpandaops/upgradoor/pkg/controller/fleet"
	"github.com/ethpandaops/upgradoor/pkg/identity"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

func TestMaintenanceWindows(t *testing.T) {
	world, at := outageWorld()
	ended := at(1200)

	hosts := []*fleet.Host{
		{Name: "a", Validators: []identity.ValidatorRange{{Start: 0, End: 64}}},
		{Name: "b", Validators: []identity.ValidatorRange{{Start: 64, End: 128}}},
	}

	leases := []*fleet.Lease{
		{ID: "open", Host: "a", State: fleet.LeaseRunning, GrantedAt: at(1300),
			Needs: []protocol.Need{{Kind: protocol.NeedImage}}},
		{ID: "done", Host: "b", State: fleet.LeaseReleased, GrantedAt: at(1150), EndedAt: &ended,
			Needs: []protocol.Need{{Kind: protocol.NeedReboot}}},
		{ID: "old", Host: "b", State: fleet.LeaseReleased, GrantedAt: at(100), EndedAt: ptr(at(110))},
		{ID: "expired", Host: "a", State: fleet.LeaseExpired, GrantedAt: at(1250), EndedAt: ptr(at(1260))},
		{ID: "independent", Host: "a", State: fleet.LeaseRunning, GrantedAt: at(1350),
			Impact: protocol.ImpactIndependent},
	}

	got := maintenanceWindows(leases, hosts, world.health, world.now, at(1000))
	require.Len(t, got.Windows, 2)

	assert.Equal(t, "b", got.Windows[0].Host)
	assert.Equal(t, "reboot", got.Windows[0].Work)
	assert.Equal(t, uint64(1150), *got.Windows[0].FromSlot)
	assert.Equal(t, uint64(1200), *got.Windows[0].ToSlot)
	assert.False(t, got.Windows[0].Open)
	assert.Equal(t, []identity.ValidatorRange{{Start: 64, End: 128}}, got.Windows[0].Validators)

	assert.Equal(t, "a", got.Windows[1].Host)
	assert.Equal(t, "image", got.Windows[1].Work)
	assert.True(t, got.Windows[1].Open)
	assert.Equal(t, uint64(1400), *got.Windows[1].ToSlot)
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
		ID: "l1", Host: "a", State: fleet.LeaseVerifying, GrantedAt: at(1200), AgentDoneAt: &done,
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
	assert.Equal(t, uint64(1210), *got.AgentDoneSlot)
	assert.Equal(t, []identity.ValidatorRange{{Start: 0, End: 64}}, got.Validators)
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
