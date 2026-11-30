import type { Lease, PublicLease, PublicLeaseStep } from '../api/types';
import { list } from '../api/types';

/** publicLease is userapi.newPublicLease over a mock lease: images only for EL and CL. */
export function publicLease(l: Lease, now: number): PublicLease {
  const status = new Map(list(l.operation?.steps).map(s => [s.needId, s.status]));
  const steps: PublicLeaseStep[] = list(l.needs).map(n => {
    const step: PublicLeaseStep = { kind: n.kind, status: status.get(n.id) ?? 'pending' };
    const img = n.image ?? n.spec;
    if (img) {
      step.containerKind = img.kind;
      if (img.kind === 'el' || img.kind === 'cl') {
        step.image = img.image;
        step.fromDigest = img.fromDigest;
        step.toDigest = img.toDigest;
        step.toRevision = img.toRevision;
      }
    }
    return step;
  });
  const kinds = new Set(steps.map(s => (s.kind === 'override' || s.kind === 'spec' ? 'image' : s.kind)));
  return {
    host: l.host,
    validators: [],
    state: l.state,
    work: kinds.size > 1 ? 'mixed' : ([...kinds][0] ?? 'image'),
    phase: l.operation?.phase,
    disrupted: l.operation?.disrupted,
    outcome: l.outcome,
    cancelled: l.cancelled !== undefined,
    grantedAt: l.grantedAt,
    expiresAt: l.expiresAt,
    startedAt: l.operation?.startedAt,
    disruptedAt: l.disruptedAt,
    agentDoneAt: l.agentDoneAt,
    readyAt: l.readyAt,
    endedAt: l.endedAt,
    steps,
    now: new Date(now).toISOString(),
  };
}
