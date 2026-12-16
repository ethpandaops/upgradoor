package host

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/ethpandaops/upgradoor/pkg/agent/host/docker"
	"github.com/ethpandaops/upgradoor/pkg/agent/host/probe"
	"github.com/ethpandaops/upgradoor/pkg/agent/host/system"
	"github.com/ethpandaops/upgradoor/pkg/agent/plan"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// Bounds and default of a busy or health check's timeout.
const (
	minCheckTimeout     = time.Second
	maxCheckTimeout     = 30 * time.Second
	defaultCheckTimeout = 5 * time.Second
)

// Config is host's part of agent.yaml.
type Config struct {
	Docker docker.Config `yaml:"docker"`
	Probes probe.Config  `yaml:"probes"`
	// Commands are run for the package upgrade and the reboot when set.
	Commands system.Commands `yaml:"commands"`
	// Busy are the busy checks, reported in this order.
	Busy []BusyCheck `yaml:"busy"`
	// Checks are the health checks by name.
	Checks map[string]Check `yaml:"checks"`
	// StatusFiles are the status files by name: absolute paths of small
	// JSON objects that the agent forwards to the controller as they are.
	StatusFiles map[string]string `yaml:"statusFiles"`
}

// BusyCheck is one entry of the busy section: a command that exits 0 while
// the host may be disrupted, and otherwise prints the reason as its first
// line.
type BusyCheck struct {
	Name string `yaml:"name"`
	// Command is the argument vector; Command[0] is an absolute program. It
	// is run without a shell.
	Command []string      `yaml:"command"`
	Timeout time.Duration `yaml:"timeout"`
	// Scope is what a busy answer protects; default host.
	Scope protocol.BusyScope `yaml:"scope"`
}

// Check is one entry of the checks section; exactly one of HTTP, Command and
// Unit is set.
type Check struct {
	// HTTP is a URL whose GET must answer 2xx.
	HTTP string `yaml:"http"`
	// Command is an argument vector that must exit 0; its first line of
	// output says why not.
	Command []string `yaml:"command"`
	// Unit is a systemd unit that must be active.
	Unit    string        `yaml:"unit"`
	Timeout time.Duration `yaml:"timeout"`
}

// ApplyDefaults fills unset fields of the docker section, the busy checks
// and the health checks.
func (c *Config) ApplyDefaults() {
	c.Docker.ApplyDefaults()

	for i := range c.Busy {
		b := &c.Busy[i]
		if b.Timeout == 0 {
			b.Timeout = defaultCheckTimeout
		}

		if b.Scope == "" {
			b.Scope = protocol.BusyScopeHost
		}
	}

	for name, ch := range c.Checks {
		if ch.Timeout == 0 {
			ch.Timeout = defaultCheckTimeout
			c.Checks[name] = ch
		}
	}
}

// Validate checks the docker section, the probes, the commands, the busy
// checks, the health checks and the status files.
func (c *Config) Validate() error {
	if err := c.Docker.Validate(); err != nil {
		return err
	}

	if err := c.Probes.Validate(); err != nil {
		return err
	}

	if err := c.Commands.Validate(); err != nil {
		return err
	}

	if err := c.validateBusy(); err != nil {
		return err
	}

	if err := c.validateChecks(); err != nil {
		return err
	}

	return c.validateStatusFiles()
}

func (c *Config) validateBusy() error {
	if len(c.Busy) > protocol.MaxBusyChecks {
		return fmt.Errorf("busy: %d entries, at most %d", len(c.Busy), protocol.MaxBusyChecks)
	}

	seen := make(map[string]struct{}, len(c.Busy))

	for i := range c.Busy {
		b := &c.Busy[i]
		if !protocol.ValidActionName(b.Name) {
			return fmt.Errorf("busy: entry %d: %q is not a name ([a-z0-9][a-z0-9_-]{0,62})", i+1, b.Name)
		}

		if _, dup := seen[b.Name]; dup {
			return fmt.Errorf("busy: %s: name used twice", b.Name)
		}

		seen[b.Name] = struct{}{}

		if !b.Scope.Valid() {
			return fmt.Errorf("busy: %s: scope: %q, want %s or %s",
				b.Name, b.Scope, protocol.BusyScopeHost, protocol.BusyScopeGroup)
		}

		if err := validateCheckRun(b.Command, b.Timeout); err != nil {
			return fmt.Errorf("busy: %s: %w", b.Name, err)
		}
	}

	return nil
}

func (c *Config) validateChecks() error {
	if len(c.Checks) > protocol.MaxChecks {
		return fmt.Errorf("checks: %d entries, at most %d", len(c.Checks), protocol.MaxChecks)
	}

	// Sorted, so a file with several mistakes always names the same one.
	for _, name := range slices.Sorted(maps.Keys(c.Checks)) {
		if !protocol.ValidActionName(name) {
			return fmt.Errorf("checks: %q is not a name ([a-z0-9][a-z0-9_-]{0,62})", name)
		}

		ch := c.Checks[name]
		if err := ch.validate(); err != nil {
			return fmt.Errorf("checks: %s: %w", name, err)
		}
	}

	return nil
}

func (c *Config) validateStatusFiles() error {
	if len(c.StatusFiles) > protocol.MaxStatusFiles {
		return fmt.Errorf("statusFiles: %d entries, at most %d", len(c.StatusFiles), protocol.MaxStatusFiles)
	}

	for _, name := range slices.Sorted(maps.Keys(c.StatusFiles)) {
		if !protocol.ValidActionName(name) {
			return fmt.Errorf("statusFiles: %q is not a name ([a-z0-9][a-z0-9_-]{0,62})", name)
		}

		if path := c.StatusFiles[name]; !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("statusFiles: %s: %q is not a clean absolute path", name, path)
		}
	}

	return nil
}

func (c *Check) validate() error {
	set := 0

	for _, ok := range []bool{c.HTTP != "", len(c.Command) > 0, c.Unit != ""} {
		if ok {
			set++
		}
	}

	if set != 1 {
		return errors.New("exactly one of http, command and unit")
	}

	switch {
	case c.HTTP != "":
		if err := probe.ValidateURL(c.HTTP); err != nil {
			return fmt.Errorf("http: %w", err)
		}
	case c.Unit != "":
		if !system.ValidUnit(c.Unit) {
			return fmt.Errorf("unit: %q is not a unit name", c.Unit)
		}
	}

	if len(c.Command) > 0 {
		return validateCheckRun(c.Command, c.Timeout)
	}

	return validateCheckTimeout(c.Timeout)
}

// validateCheckRun checks the argument vector and timeout of a check command.
func validateCheckRun(argv []string, timeout time.Duration) error {
	if err := validateCheckTimeout(timeout); err != nil {
		return err
	}

	return plan.ValidateArgv(argv)
}

func validateCheckTimeout(timeout time.Duration) error {
	if timeout < minCheckTimeout || timeout > maxCheckTimeout {
		return fmt.Errorf("timeout: %s, want %s to %s", timeout, minCheckTimeout, maxCheckTimeout)
	}

	return nil
}
