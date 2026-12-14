package lease

import (
	"context"
	"fmt"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/ethpandaops/upgradoor/pkg/agent/plan"
	"github.com/ethpandaops/upgradoor/pkg/protocol"
)

// stopGrace is added to a container's stop timeout for the call's bound.
const stopGrace = time.Minute

// drain stops the containers ahead of a reboot, validator client first.
func (o *operation) drain(ctx context.Context) {
	o.setPhase(protocol.PhaseDraining)

	for _, name := range plan.DrainOrder(o.lp.WasRunning, o.classified()) {
		if !o.proceed(nil) || !o.markDisrupted(ctx, o.lp.Reboot) {
			return
		}

		timeout := o.stopTimeout(name)
		o.log.WithFields(logrus.Fields{keyContainer: name, "timeout": timeout}).
			Info("stopping container ahead of the reboot")

		cctx, cancel := context.WithTimeout(ctx, timeout+stopGrace)
		err := o.r.deps.Host.Stop(cctx, name, timeout)

		cancel()

		if err != nil {
			// No reboot under a container that could not be stopped cleanly.
			msg := fmt.Sprintf("stop container %s: %v", name, err)

			o.fail(msg)
			o.setSteps(o.lp.Reboot, protocol.StepFailed, msg)

			return
		}
	}
}

// handOver runs the busy checks again and the drain hook ahead of the first
// disruptive step; false when the remaining steps are not begun. A busy host
// defers them with nothing touched; a failed drain hook defers them when the
// host has become busy meanwhile and fails the operation when it has not.
func (o *operation) handOver(ctx context.Context) bool {
	if o.stopped() || o.lp.Empty() {
		return true
	}

	if reason := o.busy(ctx); reason != "" {
		o.log.WithField("reason", reason).Warn("the host is busy; the lease is not begun")
		o.deferSteps(reason)

		return false
	}

	hooks := &o.r.deps.Policy.Hooks
	if hooks.Drain == nil && hooks.Restore == nil {
		return true
	}

	if !o.proceed(nil) {
		return false
	}

	if hooks.Drain != nil {
		o.setPhase(protocol.PhaseDraining)
	}

	if !o.persistFirst(ctx, nil, func(rec *Record) { rec.DrainStarted = true }) {
		return false
	}

	if hooks.Drain == nil {
		return true
	}

	res, why := o.runHook(ctx, "drain", hooks.Drain)
	o.apply(func(c *content) { hookResults(c.Current).Drain = &res })

	switch {
	case why == "":
		return true
	case o.busy(ctx) != "":
		// Work began on the host after the check: try again later.
		o.deferSteps(why)
	default:
		o.fail(why)
	}

	return false
}

// runHook runs a hook and says why it failed, "" when it did not.
func (o *operation) runHook(
	ctx context.Context, name string, hook *plan.Hook,
) (res protocol.ActionResult, why string) {
	log := o.log.WithField("hook", name)
	log.WithField("timeout", hook.Timeout).Info("running hook")

	res = o.r.deps.Host.RunAction(ctx, hook.Command, hook.Timeout)
	why = runFailure(name+" hook", &res, hook.Timeout)

	if rec := o.r.st.current(); rec != nil {
		o.r.deps.Audit.HookResult(rec.Lease.ID, name, &res, why)
	}

	log = log.WithFields(logrus.Fields{"exitCode": res.ExitCode, "timedOut": res.TimedOut})
	if why != "" {
		log.WithField("output", res.Output).Warn("hook failed")
	} else {
		log.Info("hook done")
	}

	return res, why
}

// hookResults returns the hook results of rec, adding them when absent.
func hookResults(rec *Record) *protocol.HookResults {
	if rec.Operation.Hooks == nil {
		rec.Operation.Hooks = &protocol.HookResults{}
	}

	return rec.Operation.Hooks
}
