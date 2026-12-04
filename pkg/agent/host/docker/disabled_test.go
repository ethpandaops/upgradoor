package docker

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDisabled(t *testing.T) {
	r := Disabled()

	list, err := r.Containers(t.Context())
	require.NoError(t, err)
	assert.Empty(t, list)

	_, _, err = r.LocalImage(t.Context(), "nginx:latest")
	require.ErrorIs(t, err, ErrDisabled)
	_, _, err = r.Pull(t.Context(), "nginx:latest", nil)
	require.ErrorIs(t, err, ErrDisabled)
	require.ErrorIs(t, r.Recreate(t.Context(), "web", "sha256:x", time.Second, true, nil), ErrDisabled)
	require.ErrorIs(t, r.Stop(t.Context(), "web", time.Second), ErrDisabled)
	require.ErrorIs(t, r.Start(t.Context(), "web"), ErrDisabled)
	require.NoError(t, r.Close())
}
