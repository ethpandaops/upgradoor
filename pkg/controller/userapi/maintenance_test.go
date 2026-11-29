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
