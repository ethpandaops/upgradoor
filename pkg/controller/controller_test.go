package controller

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ethpandaops/upgradoor/pkg/controller/controllertest"
	"github.com/ethpandaops/upgradoor/pkg/identity"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// A controller without a network block starts, serves the views that read
// the network health and records hosts with their group.
func TestControllerWithoutNetwork(t *testing.T) {
	signer, err := identity.DeriveSignerKey([]byte(controllertest.Seed))
	require.NoError(t, err)

	cfg := DefaultConfig()
	cfg.Server.Listen = "127.0.0.1:0"
	cfg.Server.PublicURLs = []string{controllertest.BaseURL}
	cfg.Fleet.Name = controllertest.Network
	cfg.Agents.SignerPublicKey = identity.EncodePublicKey(identity.PublicKey(signer))
	cfg.Agents.AllowUnsignedAnswers = true
	cfg.Auth.AllowOpenAPI = true
	cfg.Store.DataDir = t.TempDir()

	log := logrus.New()
	log.SetOutput(io.Discard)

	svc, err := New(log, &cfg)
	require.NoError(t, err)
	require.NoError(t, svc.Start(context.Background()))

	t.Cleanup(func() { assert.NoError(t, svc.Stop()) })

	c, ok := svc.(*controller)
	require.True(t, ok)

	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c.server.Handler.ServeHTTP(rec, req)

		return rec
	}

	for _, path := range []string{
		"/healthz", "/api/v1/public/network", "/api/v1/public/slots", "/api/v1/public/maintenance",
		"/api/v1/settings/sources", "/api/v1/slots",
	} {
		rec := serve(httptest.NewRequest(http.MethodGet, path, http.NoBody))
		assert.Equal(t, http.StatusOK, rec.Code, "%s: %s", path, rec.Body.String())
	}

	rec := serve(httptest.NewRequest(http.MethodGet, "/api/v1/config", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"network":"`+controllertest.Network+`"`)

	agent := controllertest.NewAgent(t, identity.CertificateSpec{Hostname: "runner-1", Group: "runners"})
	body, err := json.Marshal(controllertest.SyncRequest())
	require.NoError(t, err)

	rec = serve(agent.Request(t, time.Now(), protocol.PathSync, body, controllertest.CallOpts{}))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	host, err := c.store.GetHost(context.Background(), "runner-1")
	require.NoError(t, err)
	assert.Equal(t, "runners", host.Group)
}

func TestLoadAnswerSigner(t *testing.T) {
	const (
		network        = "testnet-devnet-0"
		controllerSeed = "fedcba9876543210fedcba9876543210"
	)

	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

		return path
	}

	publicKey := func(seed string) string {
		key, err := identity.DeriveControllerKey([]byte(seed))
		require.NoError(t, err)

		return identity.EncodePublicKey(identity.PublicKey(key))
	}

	signerKey := func(t *testing.T, cfg *Config) string {
		t.Helper()

		signer, err := loadAnswerSigner(cfg)
		require.NoError(t, err)
		require.NotNil(t, signer)

		return identity.EncodePublicKey(signer.PublicKey())
	}

	// The controller derives the key 'keygen controller-pubkey' gives the
	// agents. A trailing newline of the file is not part of the seed.
	good := write("controller.seed", controllerSeed+"\n")

	assert.Equal(t, publicKey(controllerSeed),
		signerKey(t, seedConfig(network, good)))

	// The key does not depend on the network.
	other := signerKey(t, seedConfig("testnet-devnet-1", good))
	assert.Equal(t, publicKey(controllerSeed), other)

	// Without a seed (the opt-out, which Validate checks) there is no key.
	signer, err := loadAnswerSigner(&Config{Network: NetworkConfig{Name: network}})
	require.NoError(t, err)
	assert.Nil(t, signer)

	_, err = loadAnswerSigner(seedConfig(network, filepath.Join(dir, "missing")))
	require.ErrorIs(t, err, identity.ErrNoSeed)

	// A seed that is too short is refused, and nothing of the file is in
	// the error, which is logged.
	const short = "too-short-to-be-a-seed"

	for _, content := range []string{short, short + "\n", ""} {
		_, err = loadAnswerSigner(seedConfig(network, write("short.seed", content)))
		require.ErrorIs(t, err, identity.ErrSeedTooShort)
		assert.NotContains(t, err.Error(), short)
	}
}

func seedConfig(network, seedFile string) *Config {
	return &Config{Network: NetworkConfig{Name: network}, Agents: AgentsConfig{ControllerSeedFile: seedFile}}
}
