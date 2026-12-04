package host

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

func lookSh(t *testing.T) string {
	t.Helper()

	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}

	return sh
}

func noURL(context.Context, string, time.Duration) error {
	return errors.New("unexpected http check")
}

func TestBusy(t *testing.T) {
	sh := lookSh(t)

	c := newChecker(&Config{Busy: []BusyCheck{
		{Name: "slow", Command: []string{sh, "-c", "sleep 0.2; echo job 7 running; exit 1"},
			Timeout: 5 * time.Second, Scope: protocol.BusyScopeGroup},
		{Name: "idle", Command: []string{sh, "-c", "echo fine"}, Timeout: 5 * time.Second, Scope: "host"},
		{Name: "silent", Command: []string{sh, "-c", "exit 3"}, Timeout: 5 * time.Second, Scope: "host"},
		{Name: "hung", Command: []string{sh, "-c", "exec sleep 30"}, Timeout: 100 * time.Millisecond, Scope: "host"},
		{Name: "missing", Command: []string{"/nonexistent/busy"}, Timeout: 5 * time.Second, Scope: "host"},
	}}, noURL)

	got := c.Busy(t.Context())
	require.Len(t, got, 5)

	assert.Equal(t, protocol.BusyState{Name: "slow", Busy: true, Reason: "job 7 running", Scope: "group"}, got[0],
		"configuration order, not completion order")
	assert.Equal(t, protocol.BusyState{Name: "idle", Scope: "host"}, got[1])
	assert.Equal(t, protocol.BusyState{Name: "silent", Busy: true, Reason: "exit code 3", Scope: "host"}, got[2])
	assert.Equal(t, protocol.BusyState{Name: "hung", Busy: true, Error: "timed out after 100ms", Scope: "host"}, got[3])
	assert.True(t, got[4].Busy, "a check that cannot run counts as busy")
	assert.Contains(t, got[4].Error, "no such file")

	assert.Nil(t, newChecker(&Config{}, noURL).Busy(t.Context()))
}

func TestBusyCacheAndSerialisation(t *testing.T) {
	sh := lookSh(t)
	dir := t.TempDir()

	// Two runs at the same time would collide on the lock directory.
	script := "mkdir " + dir + "/lock || exit 9; echo run >> " + dir + "/runs; sleep 0.1; rmdir " + dir + "/lock"
	c := newChecker(&Config{Busy: []BusyCheck{
		{Name: "job", Command: []string{sh, "-c", script}, Timeout: 5 * time.Second, Scope: "host"},
	}}, noURL)

	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }

	runs := func() int {
		raw, err := os.ReadFile(dir + "/runs")
		require.NoError(t, err)

		return strings.Count(string(raw), "run")
	}

	var wg sync.WaitGroup

	for range 3 {
		wg.Go(func() { assert.False(t, c.BusyNow(t.Context())[0].Busy) })
	}

	wg.Wait()
	assert.Equal(t, 3, runs())

	assert.False(t, c.Busy(t.Context())[0].Busy)
	assert.Equal(t, 3, runs(), "served from the cache BusyNow filled")

	now = now.Add(checkCacheFor)
	c.Busy(t.Context())
	assert.Equal(t, 4, runs())

	c.BusyNow(t.Context())
	assert.Equal(t, 5, runs(), "BusyNow bypasses the cache")
}

func TestChecks(t *testing.T) {
	sh := lookSh(t)

	var (
		mu   sync.Mutex
		urls []string
	)

	getURL := func(_ context.Context, target string, timeout time.Duration) error {
		mu.Lock()
		urls = append(urls, target)
		mu.Unlock()

		if strings.HasSuffix(target, "/down") {
			return errors.New("status 503")
		}

		assert.Equal(t, 3*time.Second, timeout)

		return nil
	}

	c := newChecker(&Config{Checks: map[string]Check{
		"zeta":   {Command: []string{sh, "-c", "true"}, Timeout: 5 * time.Second},
		"api":    {HTTP: "http://127.0.0.1:8080/healthz", Timeout: 3 * time.Second},
		"down":   {HTTP: "http://127.0.0.1:8080/down", Timeout: 3 * time.Second},
		"custom": {Command: []string{sh, "-c", "echo disk full; echo more; exit 2"}, Timeout: 5 * time.Second},
		"silent": {Command: []string{sh, "-c", "exit 4"}, Timeout: 5 * time.Second},
		"hung":   {Command: []string{sh, "-c", "exec sleep 30"}, Timeout: 100 * time.Millisecond},
	}}, getURL)

	want := []protocol.CheckResult{
		{Name: "api", Healthy: true},
		{Name: "custom", Error: "disk full"},
		{Name: "down", Error: "status 503"},
		{Name: "hung", Error: "timed out after 100ms"},
		{Name: "silent", Error: "exit code 4"},
		{Name: "zeta", Healthy: true},
	}

	assert.Equal(t, want, c.Checks(t.Context()), "sorted by name")
	assert.Equal(t, want, c.Checks(t.Context()))
	assert.Len(t, urls, 2, "the second answer came from the cache")

	assert.Nil(t, newChecker(&Config{}, noURL).Checks(t.Context()))
}
