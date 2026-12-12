package lease

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// Bounds of the verifying phase.
const (
	// stableUp is how long every touched container must have run without a
	// restart when verifying ends; at most the window.
	stableUp = 30 * time.Second
	// maxVerify bounds verifying past the window while a container is not up
	// for stableUp; at least the window.
	maxVerify = 3 * time.Minute
)

// watched is what verifying saw of one touched container.
type watched struct {
	// count and started identify the current run.
	count   int
	started time.Time
	// restarts counts the runs that ended while verifying.
	restarts int
	// state is empty while the container is missing.
	state    string
	exitCode int
	// upSince is when the current run was first seen running; zero while it
	// is not running.
	upSince time.Time
	longest time.Duration
}

// fault is why one container fails the verifying phase.
type fault struct {
	name   string
	reason string
}

// verify watches the touched containers for the window and passes when each
// has then run for stableUp without a restart. One that restarted late
// extends the window up to maxVerify; one that is missing, exited or dead
// at the end of the window fails it, as does one not up for stableUp at the
// bound. The bound never passes deadline. A container that was unstable
// before the operation is not counted: the operation made it no worse.
func (o *operation) verify(ctx context.Context, rec *Record, deadline time.Time) error {
	o.setPhase(protocol.PhaseVerifying)

	names := rec.Touched

	var (
		start = o.now()
		need  = min(stableUp, o.r.cfg.Window)
		end   = start.Add(o.r.cfg.Window)
		bound = start.Add(max(maxVerify, o.r.cfg.Window))
		seen  = make(map[string]*watched, len(names))
	)

	if deadline.Before(bound) {
		bound = deadline
	}

	for {
		list, err := o.containers(ctx)
		now := o.now()
		listErr := ""

		switch {
		case err != nil && ctx.Err() != nil:
			return errInterrupted
		case err != nil:
			listErr = "cannot list containers: " + err.Error()
		default:
			observe(seen, list, names, now)
		}

		if listErr == "" && !now.Before(end) {
			if faults, _ := counted(rec, gone(seen, names)); len(faults) > 0 {
				o.failContainers(rec, faults)

				return nil
			}

			if faults, excused := counted(rec, unstable(seen, names, now, need)); len(faults) == 0 {
				o.logExcused(excused)

				return nil
			}
		}

		if !now.Before(bound) {
			faults, excused := counted(rec, unstable(seen, names, now, need))
			o.logExcused(excused)

			switch {
			case listErr != "":
				o.fail(listErr)
			case len(faults) > 0:
				o.failContainers(rec, faults)
			}

			return nil
		}

		if !sleep(ctx, o.r.poll) {
			return errInterrupted
		}
	}
}

// observe takes in one listing of the containers.
func observe(seen map[string]*watched, list []protocol.Container, names []string, now time.Time) {
	for _, name := range names {
		w := seen[name]

		var c *protocol.Container

		for i := range list {
			if list[i].Name == name {
				c = &list[i]

				break
			}
		}

		if c == nil {
			if w != nil {
				w.state, w.upSince = "", time.Time{}
			}

			continue
		}

		if w == nil {
			w = &watched{count: c.RestartCount, started: c.StartedAt}
			seen[name] = w
		}

		restarted := c.RestartCount != w.count || !c.StartedAt.Equal(w.started)
		if restarted {
			w.restarts += max(c.RestartCount-w.count, 1)
			w.count, w.started = c.RestartCount, c.StartedAt
		}

		w.state, w.exitCode = c.State, c.ExitCode

		switch {
		case c.State != protocol.StateRunning:
			w.upSince = time.Time{}
		case restarted || w.upSince.IsZero():
			w.upSince = now
		default:
			w.longest = max(w.longest, now.Sub(w.upSince))
		}
	}
}

// counted splits faults into those of containers that were stable before
// the operation and those of the others, which are excused.
func counted(rec *Record, faults []fault) (kept, excused []fault) {
	for _, f := range faults {
		if slices.Contains(rec.Unstable, f.name) {
			excused = append(excused, f)
		} else {
			kept = append(kept, f)
		}
	}

	return kept, excused
}

func (o *operation) logExcused(excused []fault) {
	for _, f := range excused {
		o.log.WithFields(logrus.Fields{keyContainer: f.name, "error": f.reason}).
			Warn("container was not stable before the operation and still is not; not counted")
	}
}

// failContainers fails the operation with the first fault. When recreates
// alone touched containers, the needs of each faulty one fail with its
// fault, so that the other steps stay done.
func (o *operation) failContainers(rec *Record, faults []fault) {
	o.fail(faults[0].reason)

	if slices.ContainsFunc(rec.Touched, func(name string) bool { return len(rec.Recreated[name]) == 0 }) {
		return
	}

	for _, f := range faults {
		o.setSteps(rec.Recreated[f.name], protocol.StepFailed, f.reason)
	}
}

// unstableBefore are the containers of names that crashed or kept restarting
// when the operation started: restarting, exited, dead, or up for less than
// stableUp since a restart of their own.
func unstableBefore(containers []protocol.Container, names []string, now time.Time) []string {
	var out []string

	for i := range containers {
		c := &containers[i]
		if !slices.Contains(names, c.Name) {
			continue
		}

		if c.State != protocol.StateRunning || (c.RestartCount > 0 && now.Sub(c.StartedAt) < stableUp) {
			out = append(out, c.Name)
		}
	}

	return out
}

// gone returns the containers that will not come back, each with why: it is
// missing, exited or dead.
func gone(seen map[string]*watched, names []string) []fault {
	var out []fault

	for _, name := range names {
		w := seen[name]

		switch {
		case w == nil || w.state == "":
			out = append(out, fault{name, "container " + name + " does not exist"})
		case w.state == protocol.StateExited || w.state == protocol.StateDead:
			out = append(out, fault{name, fmt.Sprintf("container %s is %s (exit code %d)", name, w.state, w.exitCode)})
		}
	}

	return out
}

// unstable returns the containers that have not run for need without a
// restart, each with why.
func unstable(seen map[string]*watched, names []string, now time.Time, need time.Duration) []fault {
	var out []fault

	for _, name := range names {
		w := seen[name]
		if w == nil || w.state == "" {
			out = append(out, fault{name, "container " + name + " does not exist"})

			continue
		}

		running := w.state == protocol.StateRunning
		up := time.Duration(0)

		if running {
			up = now.Sub(w.upSince)
		}

		var reason string

		switch {
		case running && up >= need:
			continue
		case w.restarts > 0 && max(w.longest, up) < need:
			reason = fmt.Sprintf("container %s kept restarting: %d restarts, never up %s", name, w.restarts, need)
		case w.restarts > 0 && running:
			reason = fmt.Sprintf("container %s kept restarting: %d restarts, up %s at the end",
				name, w.restarts, up.Round(time.Second))
		case w.restarts > 0:
			reason = fmt.Sprintf("container %s kept restarting: %d restarts, %s at the end", name, w.restarts, w.state)
		case running:
			reason = fmt.Sprintf("container %s up only %s", name, up.Round(time.Second))
		default:
			reason = "container " + name + " is " + w.state
		}

		out = append(out, fault{name, reason})
	}

	return out
}
