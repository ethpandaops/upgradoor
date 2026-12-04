// Package store persists the controller's state in SQLite
// (modernc.org/sqlite, WAL). The schema is the steps in migrations/.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/ethpandaops/upgradoor/pkg/controller/fleet"
	"github.com/ethpandaops/upgradoor/pkg/identity"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("store: not found")

// Store is the controller's persistence. Every method is safe for concurrent
// use and atomic on its own.
type Store interface {
	// Start opens the database and brings its schema up to date. It fails
	// with ErrSchemaVersion on a database it cannot upgrade.
	Start(ctx context.Context) error
	// Stop closes the database.
	Stop() error

	// RecordSync upserts the host from a verified certificate and its sync
	// request, sets last_seen and replaces the host's rows in needs. A host
	// that is new and reports a controller hold is created with the hold
	// wanted.
	RecordSync(ctx context.Context, sync *HostSync) (*SyncResult, error)
	// GetHost returns one host or ErrNotFound.
	GetHost(ctx context.Context, name string) (*fleet.Host, error)
	// ListHosts returns all hosts ordered by name.
	ListHosts(ctx context.Context) ([]*fleet.Host, error)
	// ValidatorRanges returns the stored validator ranges inventory; one
	// with no URL and no ranges before the first SetValidatorRanges.
	ValidatorRanges(ctx context.Context) (*fleet.ValidatorRanges, error)
	// SetValidatorRanges replaces the stored validator ranges inventory.
	// The ranges are what GetHost and ListHosts put into Host.Validators.
	SetValidatorRanges(ctx context.Context, ranges *fleet.ValidatorRanges) error
	// DeleteHost removes a host with its inventory, packages and per-slot
	// participation. Rollout, lease and audit history
	// is kept.
	DeleteHost(ctx context.Context, name string) error

	// SaveInventory replaces the host's inventory, packages and upgradable
	// rows and sets hosts.inventory_hash.
	SaveInventory(ctx context.Context, host string, inv *protocol.Inventory) error
	// GetInventory returns the stored inventory or ErrNotFound.
	GetInventory(ctx context.Context, host string) (*protocol.Inventory, error)
	// SearchPackages finds installed packages whose name contains query
	// (case-insensitive; an exact name match sorts first), grouped by name
	// and version.
	SearchPackages(ctx context.Context, query string, limit int) ([]PackageMatch, error)
	// ListPackages returns one page of the installed packages, one entry
	// per name: all of them, or those whose name contains the filter's
	// query. See PackageFilter for the order and the paging.
	ListPackages(ctx context.Context, filter *PackageFilter) (*PackagePage, error)

	// SaveSlotParticipation upserts slot rows and replaces their per-host
	// rows.
	SaveSlotParticipation(ctx context.Context, rows []fleet.SlotParticipation) error
	// ListSlotParticipation returns the slot rows from fromSlot on, oldest
	// first, without their per-host part.
	ListSlotParticipation(ctx context.Context, fromSlot uint64) ([]fleet.SlotParticipation, error)
	// SumHostSlotParticipation sums the per-host rows from fromSlot on over
	// buckets of bucketSlots slots, ordered by bucket and host.
	SumHostSlotParticipation(
		ctx context.Context, fromSlot, bucketSlots uint64,
	) ([]fleet.HostSlotBucket, error)
	// SumHostSlotRuns returns the runs of slots from fromSlot to toSlot in
	// which a host missed attestations, ordered by host and first slot. Rows
	// of a host no more than gap slots apart are one run, and only runs of at
	// least minSlots slots are returned; for the hosts in perSlot every row
	// is a run of its own, and all of them are returned.
	SumHostSlotRuns(
		ctx context.Context, fromSlot, toSlot, gap, minSlots uint64, perSlot []string,
	) ([]fleet.HostSlotRun, error)
	// PruneSlotParticipation deletes the rows of slots older than beforeSlot.
	PruneSlotParticipation(ctx context.Context, beforeSlot uint64) error

	// ListRollouts returns rollouts with their hosts, newest first.
	ListRollouts(ctx context.Context, filter RolloutFilter) ([]*fleet.Rollout, error)
	// GetRollout returns one rollout or ErrNotFound.
	GetRollout(ctx context.Context, id string) (*fleet.Rollout, error)
	// AbortedKeys returns the keys of the aborted rollouts.
	AbortedKeys(ctx context.Context) ([]string, error)
	// ListLeases returns leases, newest first.
	ListLeases(ctx context.Context, filter LeaseFilter) ([]*fleet.Lease, error)
	// GetLease returns one lease or ErrNotFound.
	GetLease(ctx context.Context, id string) (*fleet.Lease, error)
	// ListDirectives returns directives, oldest first.
	ListDirectives(ctx context.Context, filter DirectiveFilter) ([]*fleet.Directive, error)
	// Commit applies a set of scheduler changes in one transaction.
	Commit(ctx context.Context, changes *Changes) error

	// LoadSettings returns defaults with every stored override applied.
	LoadSettings(ctx context.Context, defaults fleet.Settings) (fleet.Settings, error)
	// SaveSettings stores the fields of settings that differ from defaults
	// and removes overrides for fields that equal them.
	SaveSettings(ctx context.Context, defaults, settings fleet.Settings) error
	// LoadHostGroupSettings returns the settings of every host group that
	// sets any, by name.
	LoadHostGroupSettings(ctx context.Context) (map[string]fleet.HostGroupSettings, error)
	// SaveHostGroupSettings replaces the settings of a named host group; an
	// empty gs removes them.
	SaveHostGroupSettings(ctx context.Context, hostGroup string, gs *fleet.HostGroupSettings) error

	// DeployWindow returns the initial deployment window; the zero value
	// when the store holds none.
	DeployWindow(ctx context.Context) (fleet.DeployWindowState, error)
	// StartDeployWindow opens the window at at unless the store holds one
	// (a fresh store holds none, an upgraded one with hosts or rollouts an
	// armed one), and returns the stored window.
	StartDeployWindow(ctx context.Context, at time.Time) (fleet.DeployWindowState, error)
	// ArmDeployWindow arms a window that is not armed at at and appends
	// entry in the same transaction; armed is false, and nothing is written,
	// when there is nothing to arm.
	ArmDeployWindow(ctx context.Context, at time.Time, entry *fleet.AuditEntry) (armed bool, err error)

	// AppendAudit appends entries; ID is assigned, a zero Time is set to now.
	AppendAudit(ctx context.Context, entries ...fleet.AuditEntry) error
	// ListAudit returns entries, newest first.
	ListAudit(ctx context.Context, filter AuditFilter) ([]fleet.AuditEntry, error)
	// AuditActors counts the audit entries of each person, by actor, and
	// those of all agents.
	AuditActors(ctx context.Context) (people []AuditActor, agents int, err error)
	// DeleteAuditBefore deletes at most limit of the oldest entries stamped
	// before before, in one short transaction, and returns how many it
	// deleted.
	DeleteAuditBefore(ctx context.Context, before time.Time, limit int) (int64, error)

	// RecordSSHLogins stores a host's SSH login report: its open groups
	// replace the host's open ones, its closed groups are stored once each,
	// with an audit entry, and the host is marked as reporting them.
	RecordSSHLogins(
		ctx context.Context, host string, at time.Time, report *protocol.SSHReport,
	) (*SSHLoginsRecorded, error)
	// ListSSHLogins returns a page of SSH login groups or clusters.
	ListSSHLogins(ctx context.Context, filter *SSHLoginFilter) (*SSHLoginPage, error)
	// SSHLoginsSeen reports whether a host has ever reported SSH logins.
	SSHLoginsSeen(ctx context.Context) (bool, error)
	// DeleteSSHLoginsBefore deletes at most limit of the oldest closed
	// groups whose last logout is before before, and returns how many.
	DeleteSSHLoginsBefore(ctx context.Context, before time.Time, limit int) (int64, error)
}

// HostSync is the input of RecordSync.
type HostSync struct {
	Cert       *identity.Certificate
	RemoteAddr string
	Request    *protocol.SyncRequest
	At         time.Time
	// SyncInterval is the longest sync interval the answer to this sync
	// asks of the host (fleet.Host.SyncInterval).
	SyncInterval time.Duration
}

// SyncResult is the outcome of RecordSync.
type SyncResult struct {
	Host *fleet.Host
	// Created is true when the host was not known before.
	Created bool
	// Changed is false when the sync only confirmed the stored row: the same
	// certificate, address and status apart from its clock
	// fields. Only last_seen, the uptime and the sync interval were written.
	Changed bool
	// PreviousSeen is the host's last_seen before this sync; zero for a new
	// host.
	PreviousSeen time.Time
	// PreviousCertHash is set when the certificate hash changed.
	PreviousCertHash string
	// PreviousGroup is the host group of the previous certificate, set with
	// PreviousCertHash; GroupChanged is true when it differs from the
	// presented certificate's.
	PreviousGroup string
	GroupChanged  bool
}

// PackageMatch is one package name with the versions installed across the
// fleet.
type PackageMatch struct {
	Name     string           `json:"name"`
	Versions []PackageVersion `json:"versions"`
	// Upgrades are the candidates apt offers the hosts, from the upgradable
	// lists of their inventories; empty when every host is up to date.
	Upgrades []PackageUpgrade `json:"upgrades"`
}

// PackageUpgrade is one candidate offered to the hosts on one installed
// version.
type PackageUpgrade struct {
	Current   string `json:"current"`
	Candidate string `json:"candidate"`
	// Security is set when the candidate comes from a security origin on
	// any of the hosts.
	Security bool `json:"security"`
	// Blocked is set when the package is in the blocked set of any of the
	// hosts: upgradoor, not unattended-upgrades, upgrades it.
	Blocked bool `json:"blocked"`
	// Count is the number of hosts; Hosts lists them, unless the page is
	// compact.
	Count int      `json:"count"`
	Hosts []string `json:"hosts"`
}

// PackageShow narrows a package list.
type PackageShow string

const (
	// PackageShowAll lists every name.
	PackageShowAll PackageShow = ""
	// PackageShowDiffering lists names installed in more than one version.
	PackageShowDiffering PackageShow = "differing"
	// PackageShowOutdated lists names with an upgrade candidate on a host.
	PackageShowOutdated PackageShow = "outdated"
	// PackageShowSecurity lists names with a security upgrade on a host.
	PackageShowSecurity PackageShow = "security"
)

// PackageSort orders a package list.
type PackageSort string

const (
	// PackageSortName orders by name; with a query, by rank, then name.
	PackageSortName PackageSort = ""
	// PackageSortVersions puts the names with the most versions first.
	PackageSortVersions PackageSort = "versions"
	// PackageSortHosts puts the names on the most hosts first.
	PackageSortHosts PackageSort = "hosts"
	// PackageSortOutdated puts the names with the most outdated hosts first.
	PackageSortOutdated PackageSort = "outdated"
)

// PackageCounts is the number of names a query selects under each show.
type PackageCounts struct {
	All       int `json:"all"`
	Differing int `json:"differing"`
	Outdated  int `json:"outdated"`
	Security  int `json:"security"`
}

// PackageFilter selects a page of package names.
//
// Without a query the names are in alphabetical order. With one they are
// ordered like a search: the exact match, then names that start with the
// query, then the rest, each alphabetically. A page continues after the last
// name of the page before (After is that page's Next), not at an offset: an
// inventory that changes between two pages neither repeats nor skips a name
// that was there for both.
type PackageFilter struct {
	// Query is a part of the name, ASCII case ignored; blank selects all.
	Query string
	// After is the Next of the page before; empty for the first page.
	After string
	// Limit bounds the names of the page (0 means
	// DefaultPackageSearchLimit, at most MaxPackageSearchLimit).
	Limit int
	// Show narrows the names; Sort orders them. A non-name sort keeps the
	// query's rank first, then the count descending, then the name.
	Show PackageShow
	Sort PackageSort
	// Compact leaves out the hosts of each name's most common version and
	// of its upgrades; their counts stay.
	Compact bool
}

// PackagePage is one page of package names.
type PackagePage struct {
	Matches []PackageMatch
	// Total is the number of names the filter selects. It is counted for
	// the first page only (After empty) and -1 otherwise.
	Total int
	// Counts is the number of names the query selects under each show;
	// first page only.
	Counts *PackageCounts
	// Next continues after this page; empty when it is the last one.
	Next string
}

// ErrBadCursor is returned by ListPackages and ListSSHLogins for a cursor
// that no page gave.
var ErrBadCursor = errors.New("store: not a page cursor")

// PackageVersion is one installed version and the hosts on it.
type PackageVersion struct {
	Version string `json:"version"`
	// Count is the number of hosts; Hosts lists them, unless the page is
	// compact and this is the name's most common version.
	Count int      `json:"count"`
	Hosts []string `json:"hosts"`
}

// RolloutFilter selects rollouts.
type RolloutFilter struct {
	// OpenOnly selects non-terminal rollouts.
	OpenOnly bool
	// Limit bounds the result; 0 means no limit.
	Limit int
}

// LeaseFilter selects leases.
type LeaseFilter struct {
	// OpenOnly selects non-terminal leases.
	OpenOnly bool
	// Host selects one host's leases when non-empty.
	Host      string
	EndsAfter time.Time
	Limit     int
}

// DirectiveFilter selects directives.
type DirectiveFilter struct {
	Host string
	// PendingOnly selects directives in state pending.
	PendingOnly bool
	// Rollouts selects the directives of these rollouts when non-empty.
	Rollouts []string
}

// AuditFilter selects audit entries; every field that is set must match.
type AuditFilter struct {
	// Target selects entries about one host, rollout or setting.
	Target string
	// TargetKind selects entries whose target is of a kind.
	TargetKind fleet.AuditTargetKind
	// Actor selects the entries of one actor, ActorKind those of a kind.
	Actor     string
	ActorKind fleet.AuditActorKind
	// Group selects the entries of the actions of a group.
	Group fleet.AuditGroup
	// ActionPrefix selects entries whose action starts with it.
	ActionPrefix string
	// From and To select entries of a time range; To is exclusive.
	From, To time.Time
	// Search selects entries whose actor, action or target contain it,
	// ignoring ASCII case; with SearchDetail their detail as well.
	Search       string
	SearchDetail bool
	// BeforeID pages backwards: only entries with a smaller ID.
	BeforeID int64
	// Limit bounds the result; 0 means 100.
	Limit int
}

// AuditActor is one actor of the audit trail and its number of entries.
type AuditActor struct {
	Actor   string `json:"actor"`
	Entries int    `json:"entries"`
}

// Changes is one atomic set of scheduler writes. Rollouts, leases and
// directives are upserted by ID; a rollout's Hosts replace its member rows.
// Dropped are the IDs of rollouts deleted with their members.
// An Offline mark of a host that does not exist fails the whole set with
// ErrNotFound. Broken replaces the broken marks of hosts, Unproven their
// fleet.Host.Unproven; a host that does not exist is passed over.
type Changes struct {
	Rollouts   []*fleet.Rollout
	Dropped    []string
	Leases     []*fleet.Lease
	Directives []*fleet.Directive
	Offline    []HostOffline
	Broken     []HostBroken
	Unproven   []HostUnproven
	Audit      []fleet.AuditEntry
}

// HostUnproven is fleet.Host.Unproven of one host as it is from now on; a
// nil At clears it.
type HostUnproven struct {
	Host string
	At   *time.Time
}

// HostBroken is the broken marks of one host (fleet.Host.Broken) as they are
// from now on; none clears them.
type HostBroken struct {
	Host  string
	Marks map[string]string
}

// HostOffline is one change of a host's offline mark; a nil Mark lifts it.
type HostOffline struct {
	Host string
	Mark *fleet.OfflineMark
}

// Empty reports whether there is nothing to commit.
func (c *Changes) Empty() bool {
	return len(c.Rollouts) == 0 && len(c.Dropped) == 0 && len(c.Leases) == 0 &&
		len(c.Directives) == 0 && len(c.Offline) == 0 &&
		len(c.Broken) == 0 && len(c.Unproven) == 0 && len(c.Audit) == 0
}
