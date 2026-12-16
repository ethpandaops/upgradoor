package host

import (
	"context"
	"errors"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/ethpandaops/upgradoor/pkg/agent/host/docker"
	"github.com/ethpandaops/upgradoor/pkg/agent/host/probe"
	"github.com/ethpandaops/upgradoor/pkg/agent/host/resources"
	"github.com/ethpandaops/upgradoor/pkg/agent/host/system"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// ErrDigestMismatch is returned by Host.Recreate, before anything is stopped,
// when the local image does not have the granted digest.
var ErrDigestMismatch = docker.ErrDigestMismatch

// ErrImageMoved is returned by Host.Recreate when the tag moved after the old
// container was stopped; the rollback has run.
var ErrImageMoved = docker.ErrImageMoved

// ErrPullStalled is returned by Host.Pull when the pull made no progress for
// a while.
var ErrPullStalled = docker.ErrPullStalled

// ErrDockerDisabled is returned by every container call but Containers when
// docker.enabled is false.
var ErrDockerDisabled = docker.ErrDisabled

// Host is the machine; the contracts are on docker.Runtime, system.System
// and probe.Prober. Without Docker (docker.enabled false) it lists no
// containers and refuses every container call with docker.ErrDisabled.
type Host interface {
	// Containers lists all containers.
	Containers(ctx context.Context) ([]protocol.Container, error)
	// LocalImage returns the digest and revision of a local image.
	LocalImage(ctx context.Context, ref string) (digest, revision string, err error)
	// Pull pulls an image by its tag; progress may be nil.
	Pull(ctx context.Context, ref string, progress func(*protocol.PullProgress)) (digest, revision string, err error)
	// Recreate replaces a container, with change applied.
	Recreate(
		ctx context.Context, name, digest string, stopTimeout time.Duration, start bool, change *Change,
	) error
	// Stop stops a container.
	Stop(ctx context.Context, name string, timeout time.Duration) error
	// Start starts a container.
	Start(ctx context.Context, name string) error

	// System returns the cheap, frequently read part of the OS state.
	System(ctx context.Context) (System, error)
	// Inventory returns the full package inventory.
	Inventory(ctx context.Context) (*protocol.Inventory, error)
	// UpgradePackages upgrades exactly the named blocked packages.
	UpgradePackages(ctx context.Context, names []string) error
	// Reboot reboots the host.
	Reboot(ctx context.Context) error
	// RunAction runs a configured action's argument vector with a timeout.
	RunAction(ctx context.Context, argv []string, timeout time.Duration) protocol.ActionResult
	// Rescan collects the package inventory now and returns the system state
	// from it.
	Rescan(ctx context.Context) (System, error)
	// SSHJournal reads the sshd entries of the journal (journalctl JSON
	// lines) after cursor, or from since when cursor is empty, up to until.
	// more: the output was cut after its first lines, the rest follows the
	// cursor of the last.
	SSHJournal(ctx context.Context, cursor string, since, until time.Time) (out []byte, more bool, err error)
	// SSHAlive reports whether pid is a running sshd process.
	SSHAlive(pid int) bool

	// Probe checks the local EL and CL.
	Probe(ctx context.Context) protocol.NodeHealth
	// Busy runs the busy checks, in configuration order; an answer up to
	// 10s old is served again.
	Busy(ctx context.Context) []protocol.BusyState
	// BusyNow runs the busy checks without the cache.
	BusyNow(ctx context.Context) []protocol.BusyState
	// Checks runs the health checks, sorted by name; an answer up to 10s old
	// is served again.
	Checks(ctx context.Context) []protocol.CheckResult
	// StatusFiles reads the configured status files, sorted by name; nil
	// when none is configured.
	StatusFiles() []protocol.StatusFile
	// Resources reads the resource use of the host and of the running
	// managed containers of containers.
	Resources(ctx context.Context, containers []protocol.Container) Resources

	// Close releases the Docker client.
	Close() error
}

// Change is what a recreate changes about a container.
type Change = docker.Change

// System is the cheap, frequently read part of the OS state.
type System = system.Status

// Resources is one reading of the resource use.
type Resources = resources.Sample

// Login returns the credentials for a registry host, for pulls.
type Login = docker.Login

// New returns the machine. blocked is the configured blocked package set; a
// name that is not a plain package name is dropped with a warning.
func New(log logrus.FieldLogger, cfg *Config, blocked []string, login Login) (Host, error) {
	if log == nil {
		return nil, errors.New("host: logger is required")
	}

	runtime := docker.Disabled()

	if !cfg.Docker.Disabled() {
		var err error

		if runtime, err = docker.New(log, cfg.Docker.Host, cfg.Docker.Labels, login); err != nil {
			return nil, err
		}
	}

	prober := probe.New(log, cfg.Probes)

	return &machine{
		Runtime: runtime,
		system:  system.New(log, blocked, cfg.Commands),
		Prober:  prober,
		checker: newChecker(cfg, prober.CheckURL),
		sampler: resources.New(log),

		statusFiles: newStatusFiles(cfg.StatusFiles),
	}, nil
}

// machine joins Docker, the operating system, the probes, the checks and the
// status files into one Host.
type machine struct {
	docker.Runtime
	probe.Prober
	*checker
	statusFiles

	// system is a named field: its Status is Host's System.
	system  system.System
	sampler resources.Sampler
}

var _ Host = (*machine)(nil)

// System implements Host.
func (m *machine) System(ctx context.Context) (System, error) {
	return m.system.Status(ctx)
}

// Resources implements Host.
func (m *machine) Resources(ctx context.Context, containers []protocol.Container) Resources {
	return m.sampler.Sample(ctx, containers)
}

// Inventory implements Host.
func (m *machine) Inventory(ctx context.Context) (*protocol.Inventory, error) {
	return m.system.Inventory(ctx)
}

// UpgradePackages implements Host.
func (m *machine) UpgradePackages(ctx context.Context, names []string) error {
	return m.system.UpgradePackages(ctx, names)
}

// Reboot implements Host.
func (m *machine) Reboot(ctx context.Context) error {
	return m.system.Reboot(ctx)
}

// RunAction implements Host.
func (m *machine) RunAction(ctx context.Context, argv []string, timeout time.Duration) protocol.ActionResult {
	return m.system.RunAction(ctx, argv, timeout)
}

// Rescan implements Host.
func (m *machine) Rescan(ctx context.Context) (System, error) {
	return m.system.Rescan(ctx)
}

// SSHJournal implements Host.
func (m *machine) SSHJournal(
	ctx context.Context, cursor string, since, until time.Time,
) (out []byte, more bool, err error) {
	return m.system.SSHJournal(ctx, cursor, since, until)
}

// SSHAlive implements Host.
func (m *machine) SSHAlive(pid int) bool {
	return m.system.SSHAlive(pid)
}
