package docker

import (
	"context"
	"errors"
	"time"

	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// ErrDisabled is returned by the Disabled runtime.
var ErrDisabled = errors.New("docker is disabled")

// Disabled returns the runtime of a host without Docker: it lists no
// container and refuses everything else with ErrDisabled.
func Disabled() Runtime {
	return disabledRuntime{}
}

var _ Runtime = disabledRuntime{}

type disabledRuntime struct{}

// Containers implements Runtime.
func (disabledRuntime) Containers(context.Context) ([]protocol.Container, error) {
	return []protocol.Container{}, nil
}

// LocalImage implements Runtime.
func (disabledRuntime) LocalImage(context.Context, string) (digest, revision string, err error) {
	return "", "", ErrDisabled
}

// Pull implements Runtime.
func (disabledRuntime) Pull(
	context.Context, string, func(*protocol.PullProgress),
) (digest, revision string, err error) {
	return "", "", ErrDisabled
}

// Recreate implements Runtime.
func (disabledRuntime) Recreate(context.Context, string, string, time.Duration, bool, *Change) error {
	return ErrDisabled
}

// Stop implements Runtime.
func (disabledRuntime) Stop(context.Context, string, time.Duration) error {
	return ErrDisabled
}

// Start implements Runtime.
func (disabledRuntime) Start(context.Context, string) error {
	return ErrDisabled
}

// Close implements Runtime.
func (disabledRuntime) Close() error {
	return nil
}
