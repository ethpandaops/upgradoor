package beacon

import (
	"context"

	"github.com/ethpandaops/upgradoor/pkg/controller/fleet"
)

// disabled is the Service of a controller without a network.
type disabled struct{}

var _ Service = disabled{}

// Disabled returns the Service of a controller without a network: it polls
// nothing, its health is the zero view and it knows no liveness, attested
// slots or endpoints.
func Disabled() Service { return disabled{} }

func (disabled) Start(context.Context) error        { return nil }
func (disabled) Stop() error                        { return nil }
func (disabled) Health() fleet.NetworkHealth        { return fleet.NetworkHealth{} }
func (disabled) Liveness(int) []fleet.Liveness      { return nil }
func (disabled) AttestedSlots() map[string][]uint64 { return map[string][]uint64{} }
func (disabled) Endpoints() []EndpointStatus        { return nil }
