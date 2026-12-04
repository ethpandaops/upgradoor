import { useEffect, useState, type ReactNode } from 'react';

import { ApiError } from '../api/client';
import type { Phase, PublicLease, PublicLeaseStep } from '../api/types';
import { useApp } from '../appContext';
import { RelTime, Timestamp } from '../components/RelTime';
import { Card, Dash, Empty, ErrorBanner, Loading, Table, Td, Th, cx } from '../components/primitives';
import { LeaseOutcomeBadge, LeaseStateBadge, StepBadge, WORK_LABEL } from '../components/status';
import { formatBytes, shortDigest, shortRevision } from '../lib/format';

const POLL_MS = 3000;

/** RETRY_MS is the wait after a failed load other than an unknown lease. */
const RETRY_MS = POLL_MS * 5;

const LEASE_ID = /^[A-Za-z0-9_-]{1,64}$/;

const TERMINAL = new Set(['released', 'failed', 'expired', 'cancelled']);

const PHASE_TEXT: Record<Phase, string> = {
  pulling: 'pulling the new images; nothing is stopped yet',
  draining: 'running the drain hook and stopping the containers ahead of a reboot',
  applying: 'upgrading packages and recreating containers',
  action: 'running a host action',
  rebooting: 'rebooting the host',
  starting: 'containers are starting',
  verifying: 'containers must stay up and answer their probes',
  restoring: 'running the restore hook',
  done: 'the agent finished its work',
  failed: 'the agent reported a failure',
};

/**
 * LeasePage is the read-only, public view of one lease (#lease/<id>): what
 * upgradoor does on a host, how far it got and when the host was down. It
 * refreshes until the lease ends or turns out unknown; explorers link here
 * from a missed slot.
 */
export function LeasePage({ id }: { id: string }) {
  const { api, config } = useApp();
  const network = config.modules.network;
  const [lease, setLease] = useState<PublicLease>();
  const [error, setError] = useState<unknown>();
  const [unknownId, setUnknownId] = useState<string>();

  useEffect(() => {
    if (!LEASE_ID.test(id)) return;
    const abort = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;

    const load = async () => {
      try {
        const next = await api.publicLease(id, abort.signal);
        setLease(next);
        setError(undefined);
        if (!TERMINAL.has(next.state)) timer = setTimeout(() => void load(), POLL_MS);
      } catch (err) {
        if (abort.signal.aborted) return;
        setError(err);
        if (err instanceof ApiError && err.status === 404) {
          setUnknownId(id);
          return;
        }
        timer = setTimeout(() => void load(), RETRY_MS);
      }
    };

    void load();

    return () => {
      abort.abort();
      clearTimeout(timer);
    };
  }, [api, id]);

  if (!LEASE_ID.test(id)) return <Empty>That is not a lease ID.</Empty>;

  if (!lease) {
    if (unknownId === id) {
      return (
        <Empty>
          Unknown lease <span className="font-mono">{id}</span>.
        </Empty>
      );
    }
    if (error) return <ErrorBanner error={error} what={`lease ${id}`} />;
    return <Loading what={`lease ${id}`} />;
  }

  const open = !TERMINAL.has(lease.state);
  const steps = lease.steps ?? [];
  const work = lease.work in WORK_LABEL ? WORK_LABEL[lease.work as keyof typeof WORK_LABEL] : lease.work;

  return (
    <div className="flex flex-col gap-4">
      {error !== undefined && <ErrorBanner error={error} what={`lease ${id}`} />}

      <Card
        title={
          <span>
            {work} on <span className="font-mono">{lease.host}</span>
          </span>
        }
        label={`Lease ${id}`}
        aside={
          <>
            <LeaseStateBadge state={lease.state} />
            <LeaseOutcomeBadge outcome={lease.outcome} />
            {open && <span className="text-xs/5 text-muted">live, refreshes every {POLL_MS / 1000}s</span>}
          </>
        }
      >
        <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-1 text-sm/6">
          <dt className="text-muted">Lease</dt>
          <dd className="font-mono text-xs/6">{id}</dd>
          {network && (
            <>
              <dt className="text-muted">Validators</dt>
              <dd>{validatorText(lease.validators)}</dd>
            </>
          )}
          <dt className="text-muted">Agent</dt>
          <dd>
            {lease.phase ? (
              <>
                <span className="font-medium">{lease.phase}</span>
                <span className="text-muted">: {PHASE_TEXT[lease.phase]}</span>
              </>
            ) : open ? (
              <span className="text-muted">waiting for the agent to pick the lease up</span>
            ) : (
              <Dash />
            )}
          </dd>
          <dt className="text-muted">Downtime</dt>
          <dd>
            {lease.disrupted ? (
              'the host stopped containers for this lease'
            ) : (
              <span className="text-muted">nothing stopped so far</span>
            )}
          </dd>
          {lease.cancelled && (
            <>
              <dt className="text-muted">Cancelled</dt>
              <dd>a person ended the lease</dd>
            </>
          )}
        </dl>
        {lease.pull && <PullLine pull={lease.pull} />}
      </Card>

      <Card title="Timeline">
        <ol aria-label="Timeline" className="flex flex-col gap-1 text-sm/6">
          <Moment label="Granted" at={lease.grantedAt} slot={lease.grantedSlot} />
          <Moment label="Agent started" at={lease.startedAt} />
          <Moment
            label="Host disrupted"
            at={lease.disruptedAt}
            slot={lease.disruptedSlot}
            pending={open ? undefined : lease.disrupted ? 'not recorded' : 'never'}
          />
          <Moment label="Agent done" at={lease.agentDoneAt} slot={lease.agentDoneSlot} />
          {network && <Moment label="Node back at head with peers" at={lease.syncedSince} />}
          {open && lease.readyAt && (
            <Moment label={network ? 'Ready if it stays at head' : 'Ready if it stays healthy'} at={lease.readyAt} />
          )}
          <Moment
            label={lease.state === 'released' ? 'Released' : open ? 'Ends' : `Ended (${lease.state})`}
            at={lease.endedAt}
            slot={lease.endedSlot}
            pending={open ? `at the latest ${new Date(lease.expiresAt).toUTCString()}` : undefined}
          />
        </ol>
      </Card>

      <Card title="Steps" count={steps.length}>
        {steps.length === 0 ? (
          <Empty>This lease names no steps.</Empty>
        ) : (
          <Table label="Steps">
            <thead>
              <tr>
                <Th>Work</Th>
                <Th>Container</Th>
                <Th>Image</Th>
                <Th>From → to</Th>
                <Th>Status</Th>
              </tr>
            </thead>
            <tbody>
              {steps.map((step, i) => (
                <StepRow key={i} step={step} />
              ))}
            </tbody>
          </Table>
        )}
      </Card>
    </div>
  );
}

function StepRow({ step }: { step: PublicLeaseStep }) {
  return (
    <tr>
      <Td>{step.kind}</Td>
      <Td>{step.containerKind ? step.containerKind.toUpperCase() : <Dash />}</Td>
      <Td className="font-mono text-xs/5">{step.image ?? <Dash />}</Td>
      <Td className="font-mono text-xs/5">
        {step.toDigest ? (
          <>
            {step.fromDigest ? shortDigest(step.fromDigest) : <Dash />} → {shortDigest(step.toDigest)}
            {step.toRevision && <span className="text-muted"> ({shortRevision(step.toRevision)})</span>}
          </>
        ) : (
          <Dash />
        )}
      </Td>
      <Td>
        <StepBadge status={step.status} />
      </Td>
    </tr>
  );
}

function Moment({ label, at, slot, pending }: { label: string; at?: string; slot?: number; pending?: string }) {
  let when: ReactNode;
  if (at) {
    when = (
      <>
        <Timestamp value={at} /> <span className="text-muted">(</span>
        <RelTime value={at} />
        <span className="text-muted">)</span>
        {slot !== undefined && <span className="text-muted"> · slot {slot}</span>}
      </>
    );
  } else {
    when = <span className="text-faint">{pending ?? 'not yet'}</span>;
  }

  return (
    <li className="flex flex-wrap items-center gap-x-3">
      <span aria-hidden="true" className={cx('size-2 rounded-full', at ? 'bg-accent' : 'bg-border-strong')} />
      <span className={cx('w-56', !at && 'text-muted')}>{label}</span>
      <span>{when}</span>
    </li>
  );
}

function PullLine({ pull }: { pull: NonNullable<PublicLease['pull']> }) {
  const parts: string[] = [];
  if (pull.bytesTotal) parts.push(`${formatBytes(pull.bytesDone ?? 0)} of ${formatBytes(pull.bytesTotal)}`);
  if (pull.layersTotal) parts.push(`${pull.layersDone ?? 0}/${pull.layersTotal} layers`);
  if (pull.attempt && pull.attempt > 1) parts.push(`attempt ${pull.attempt}`);
  if (parts.length === 0) return null;
  return <p className="text-xs/5 text-muted">Pulling: {parts.join(', ')}</p>;
}

function validatorText(ranges: PublicLease['validators']): ReactNode {
  if (ranges.length === 0) return <span className="text-muted">none</span>;
  const total = ranges.reduce((n, r) => n + (r.end - r.start), 0);
  const text = ranges.map(r => (r.end - r.start === 1 ? `${r.start}` : `${r.start}–${r.end - 1}`)).join(', ');
  return (
    <span>
      {text} <span className="text-muted">({total})</span>
    </span>
  );
}
