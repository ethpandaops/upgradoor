package host

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ethpandaops/upgradoor/pkg/agent/host/docker"
	"github.com/ethpandaops/upgradoor/pkg/agent/host/system"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

func TestApplyDefaults(t *testing.T) {
	var cfg Config

	cfg.ApplyDefaults()
	assert.Equal(t, "unix:///var/run/docker.sock", cfg.Docker.Host)

	cfg.Docker.Host = "tcp://127.0.0.1:2375"
	cfg.ApplyDefaults()
	assert.Equal(t, "tcp://127.0.0.1:2375", cfg.Docker.Host, "a set value stays")
}

func TestCommandsValidate(t *testing.T) {
	cfg := Config{Commands: system.Commands{
		UpgradePackages: []string{"/usr/bin/sudo", "-n", "/usr/local/lib/upgradoor/upgrade-packages"},
	}}
	require.NoError(t, cfg.Validate())

	cfg.Commands.Reboot = []string{"sudo", "reboot"}
	require.ErrorContains(t, cfg.Validate(), "commands: reboot")
}

func TestApplyDefaultsDockerDisabled(t *testing.T) {
	off := false
	cfg := Config{Docker: docker.Config{Enabled: &off}}

	cfg.ApplyDefaults()
	assert.True(t, cfg.Docker.Disabled())
	assert.Empty(t, cfg.Docker.Host)
	assert.Empty(t, cfg.Docker.AuthFile, "no auth file without docker")
	require.NoError(t, cfg.Validate())
}

func TestChecksConfig(t *testing.T) {
	valid := func() Config {
		return Config{
			Busy: []BusyCheck{
				{Name: "job", Command: []string{"/usr/local/lib/upgradoor/runner-busy"}},
				{Name: "snapshot", Command: []string{"/usr/local/lib/upgradoor/snapshot-busy"},
					Timeout: 10 * time.Second, Scope: protocol.BusyScopeGroup},
			},
			Checks: map[string]Check{
				"runner": {Unit: "actions.runner.ethpandaops.sync-test-ci-1.service"},
				"api":    {HTTP: "http://127.0.0.1:8080/healthz"},
				"custom": {Command: []string{"/usr/local/lib/upgradoor/check-x"}, Timeout: 2 * time.Second},
			},
			StatusFiles: map[string]string{"applier": "/var/lib/devnet/status.json"},
		}
	}

	cfg := valid()
	cfg.ApplyDefaults()
	require.NoError(t, cfg.Validate())
	assert.Equal(t, defaultCheckTimeout, cfg.Busy[0].Timeout)
	assert.Equal(t, protocol.BusyScopeHost, cfg.Busy[0].Scope)
	assert.Equal(t, protocol.BusyScopeGroup, cfg.Busy[1].Scope)
	assert.Equal(t, defaultCheckTimeout, cfg.Checks["runner"].Timeout)
	assert.Equal(t, 2*time.Second, cfg.Checks["custom"].Timeout)

	tests := []struct {
		name   string
		change func(c *Config)
		want   string
	}{
		{"too many busy", func(c *Config) {
			for i := range protocol.MaxBusyChecks {
				c.Busy = append(c.Busy, BusyCheck{Name: fmt.Sprintf("b%d", i), Command: []string{"/bin/true"}})
			}
		}, "busy: 10 entries, at most 8"},
		{"busy name", func(c *Config) { c.Busy[0].Name = "-job" }, `busy: entry 1: "-job" is not a name`},
		{"busy twice", func(c *Config) { c.Busy[1].Name = "job" }, "busy: job: name used twice"},
		{"busy scope", func(c *Config) { c.Busy[0].Scope = "fleet" }, `busy: job: scope: "fleet"`},
		{"busy argv", func(c *Config) { c.Busy[0].Command = []string{"runner-busy"} }, "busy: job: command:"},
		{"busy timeout", func(c *Config) { c.Busy[0].Timeout = time.Minute }, "busy: job: timeout: 1m0s"},
		{"too many checks", func(c *Config) {
			for i := range protocol.MaxChecks {
				c.Checks[fmt.Sprintf("c%d", i)] = Check{Unit: "x.service"}
			}
		}, "checks: 19 entries, at most 16"},
		{"check name", func(c *Config) { c.Checks["a b"] = Check{Unit: "x.service"} }, `checks: "a b" is not a name`},
		{"none set", func(c *Config) { c.Checks["api"] = Check{} }, "checks: api: exactly one"},
		{"two set", func(c *Config) {
			c.Checks["api"] = Check{HTTP: "http://127.0.0.1/", Unit: "x.service"}
		}, "checks: api: exactly one"},
		{"bad url", func(c *Config) { c.Checks["api"] = Check{HTTP: "ftp://x/"} }, "checks: api: http:"},
		{"glob unit", func(c *Config) { c.Checks["runner"] = Check{Unit: "actions.runner.*"} }, "checks: runner: unit:"},
		{"option unit", func(c *Config) { c.Checks["runner"] = Check{Unit: "--user"} }, "checks: runner: unit:"},
		{"check argv", func(c *Config) {
			c.Checks["custom"] = Check{Command: []string{"/bin/../bin/x"}}
		}, "checks: custom: command:"},
		{"check timeout", func(c *Config) {
			c.Checks["api"] = Check{HTTP: "http://127.0.0.1/", Timeout: 500 * time.Millisecond}
		}, "checks: api: timeout: 500ms"},
		{"too many status files", func(c *Config) {
			for i := range protocol.MaxStatusFiles + 1 {
				c.StatusFiles[fmt.Sprintf("s%d", i)] = "/var/lib/x.json"
			}
		}, "statusFiles: 6 entries, at most 4"},
		{"status file name", func(c *Config) { c.StatusFiles["A"] = "/x.json" }, `statusFiles: "A" is not a name`},
		{"relative status file", func(c *Config) {
			c.StatusFiles["applier"] = "status.json"
		}, `statusFiles: applier: "status.json" is not a clean absolute path`},
		{"unclean status file", func(c *Config) {
			c.StatusFiles["applier"] = "/var/lib/../x.json"
		}, "statusFiles: applier:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := valid()
			tt.change(&cfg)
			cfg.ApplyDefaults()
			require.ErrorContains(t, cfg.Validate(), tt.want)
		})
	}
}
