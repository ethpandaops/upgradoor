package plan

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/ethpandaops/upgradoor/pkg/imageref"
)

// Overrides is what the host's files say: what Ansible deployed each managed
// container as (managed.yaml), their overrides (the overrides file) and the
// holds (the state file).
type Overrides struct {
	// Known is false when managed.yaml or the overrides file exists but
	// cannot be read. Nothing is then applied or restored and the host is
	// held, so a briefly broken file does not put every container back.
	Known bool
	// Err says what is wrong; one line.
	Err string
	// Disabled: the host takes no overrides (no overridesFile in agent.yaml).
	Disabled bool
	// Deployed is managed.yaml, by container name.
	Deployed map[string]Deployed
	// Entries are the unexpired overrides, by container name.
	Entries map[string]Entry
	// Holds are the holds by holder (protocol.HolderHost for the local one).
	Holds map[string]Hold
}

// Deployed is what Ansible deployed one container as: its default.
type Deployed struct {
	Image string
	// Command is the arguments after the entrypoint, when HasCommand;
	// otherwise the container keeps the one it was created with.
	Command    []string
	HasCommand bool
}

// Validate checks a deployed entry before managed.yaml is written: the image
// is a reference and the command is well formed.
func (d *Deployed) Validate() error {
	if _, err := imageref.Parse(d.Image); err != nil {
		return fmt.Errorf("image: %w", err)
	}

	if d.HasCommand {
		if err := validateCommand(d.Command); err != nil {
			return fmt.Errorf("command: %w", err)
		}
	}

	return nil
}

// Entry is the override of one container.
type Entry struct {
	// Image replaces the deployed image reference; empty keeps it.
	Image string
	// Command replaces the deployed command line as a whole, when HasCommand.
	Command    []string
	HasCommand bool
	// By and Reason say who set it and why; one line each.
	By     string
	Reason string
	// Until is when the override ends; nil (no end) only from the host.
	Until *time.Time
}

// Hold is one hold of the state file, keyed by its holder.
type Hold struct {
	// By and Reason say who set it and why; At when.
	By     string    `json:"by"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	// Until is when the hold ends by itself; nil for one without an end.
	Until *time.Time `json:"until,omitempty"`
	// Images are the tags the hold waits for, by normalised reference, with
	// the digest each pointed at when the hold was set. The hold ends by
	// itself once none of them points at its digest any more.
	Images map[string]string `json:"images,omitempty"`
}

// Bounds of an override that is not written by hand.
const (
	// DefaultOverride is how long a local override without --until lasts.
	DefaultOverride = 24 * time.Hour
	// MaxOverride is the longest an override from the controller may last.
	MaxOverride = 7 * 24 * time.Hour
)

// NoOverride describes the absence of an override (history, audit log).
const NoOverride = "nothing"

// ErrRefused marks a request the host's own rules refuse: a rejected
// directive, a socket 409, an audit record "refused".
var ErrRefused = errors.New("refused")

// Refusal is an ErrRefused with the reason the format says.
func Refusal(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrRefused, fmt.Sprintf(format, args...))
}

// Empty reports whether the entry changes nothing (nil included).
func (e *Entry) Empty() bool {
	return e == nil || (e.Image == "" && !e.HasCommand)
}

// Expired reports whether the entry's end has passed at now.
func (e *Entry) Expired(now time.Time) bool {
	return e != nil && e.Until != nil && !e.Until.After(now)
}

// Describe says what the entry changes, e.g. "image ethpandaops/geth:fix,
// command geth --http"; NoOverride for an empty entry.
func (e *Entry) Describe() string {
	if e.Empty() {
		return NoOverride
	}

	parts := make([]string, 0, 2)

	if e.Image != "" {
		parts = append(parts, "image "+e.Image)
	}

	if e.HasCommand {
		parts = append(parts, strings.TrimSpace("command "+strings.Join(e.Command, " ")))
	}

	return strings.Join(parts, ", ")
}

// maxEntryText bounds By and Reason of an entry that is written.
const maxEntryText = 500

// Validate checks an entry before it is written or applied: it changes
// something, the image is a tag, the command is well formed and the texts
// are bounded.
func (e *Entry) Validate() error {
	if e.Empty() {
		return errors.New("an override names an image, a command or both")
	}

	if e.Image != "" {
		if _, err := imageref.Parse(e.Image); err != nil {
			return err
		}

		if !imageref.IsTag(e.Image) {
			return fmt.Errorf("image %s is pinned to a digest; an override follows a tag", e.Image)
		}
	}

	if e.HasCommand {
		if err := validateCommand(e.Command); err != nil {
			return err
		}
	}

	if len(e.By) > maxEntryText || len(e.Reason) > maxEntryText {
		return errors.New("by or reason is too long")
	}

	return nil
}

// Expired reports whether the hold's end has passed at now.
func (h *Hold) Expired(now time.Time) bool {
	return h != nil && h.Until != nil && !h.Until.After(now)
}

// Moved reports whether every tag the hold waits for points at another
// digest than when the hold was set. A tag that is no longer followed counts
// as moved; one whose lookup failed or is still missing does not.
func (h *Hold) Moved(view *View) bool {
	if h == nil || len(h.Images) == 0 {
		return false
	}

	for key, digest := range h.Images {
		if _, ok := view.Tags[key]; !ok {
			continue
		}

		rc, ok := view.Checks[key]
		if !ok || rc.Digest == "" || rc.Error != "" || rc.Digest == digest {
			return false
		}
	}

	return true
}

// describe is the hold's reason with what it waits for.
func (h *Hold) describe() string {
	if len(h.Images) == 0 {
		return h.Reason
	}

	wait := "until a new image of " + strings.Join(slices.Sorted(maps.Keys(h.Images)), ", ")
	if h.Reason == "" {
		return wait
	}

	return h.Reason + " (" + wait + ")"
}

// Line cuts free text to one trimmed, valid UTF-8 line of at most 512 bytes.
// Control characters and the Unicode line and paragraph separators (which
// YAML reads as line breaks) become blanks.
func Line(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) {
			return ' '
		}

		return r
	}, strings.ToValidUTF8(s, "?"))
	s = strings.TrimSpace(s)

	if len(s) > maxLine {
		// Cut on a byte boundary; a rune split in two is dropped.
		s = strings.ToValidUTF8(s[:maxLine], "")
	}

	return s
}

const maxLine = 512
