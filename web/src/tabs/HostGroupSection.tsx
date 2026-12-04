import type { ReactNode } from 'react';

import type { HostGroupRow, HostGroupSettings } from '../api/types';
import { Icon } from '../components/icons';
import { Badge, cx, type Tone } from '../components/primitives';
import { useSharedNow } from '../components/RelTime';
import { absoluteTime, relativeTime } from '../lib/format';

export interface GroupFact {
  label: string;
  tone: Tone;
  title?: string;
}

const POLICIES = [
  ['policyImage', 'image'],
  ['policyPackages', 'packages'],
  ['policyReboot', 'reboot'],
] as const satisfies readonly (readonly [keyof HostGroupSettings, string])[];

/**
 * groupFacts are the chips of a host group's header: its effective policies
 * (marked when inherited from the global settings), hosts at once, canary
 * off, the grant window unless always open, paused and the group's busy reason.
 */
export function groupFacts(group: HostGroupRow, now: number): GroupFact[] {
  const { effective, settings } = group;
  const facts: GroupFact[] = POLICIES.map(([key, label]) => {
    const inherited = group.name !== '' && settings[key] === undefined;
    return {
      label: `${label}: ${inherited ? 'inherit · ' : ''}${effective[key]}`,
      tone: 'neutral',
      title: inherited ? `The ${label} policy of the global settings` : `The group's own ${label} policy`,
    };
  });

  facts.push({
    label: `${effective.maxLeasedPercent}% at once`,
    tone: 'neutral',
    title: 'At most this share of the hosts of the group is updated at once',
  });
  if (!effective.canary) facts.push({ label: 'canary off', tone: 'neutral', title: 'No canary host goes first' });

  if (effective.grantWindow.spans?.length) {
    const next = group.windowNext;
    // Between two plans the window opens by the clock.
    if (group.windowOpen || (next !== undefined && Date.parse(next) <= now)) {
      facts.push({ label: 'window open', tone: 'success', title: 'The grant window is open' });
    } else {
      facts.push({
        label: next ? `window closed · opens ${relativeTime(next, now)}` : 'window closed',
        tone: 'warning',
        title: next ? `No new lease until ${absoluteTime(next)}` : 'No new lease while the grant window is closed',
      });
    }
  }

  if (group.paused) facts.push({ label: 'paused', tone: 'warning', title: 'No new lease is granted in the group' });
  if (group.busy) facts.push({ label: `busy: ${group.busy}`, tone: 'warning', title: group.busy });

  return facts;
}

/** HostGroupSection is a host group's part of the Hosts page: a header that folds the group's table away. */
export function HostGroupSection({
  title,
  count,
  group,
  open,
  onToggle,
  aside,
  children,
}: {
  title: string;
  count: string;
  /** group is the group's row of the stream; without it the header has no facts. */
  group: HostGroupRow | undefined;
  open: boolean;
  onToggle: () => void;
  aside?: ReactNode;
  children: ReactNode;
}) {
  const now = useSharedNow();

  return (
    <section aria-label={`Host group ${title}`} className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <button
          type="button"
          aria-expanded={open}
          onClick={onToggle}
          className="flex items-center gap-1.5 text-sm/6 font-semibold hover:text-accent"
        >
          <Icon name="chevron" className={cx('size-4 transition-transform', !open && '-rotate-90')} />
          {title}
        </button>
        <span className="text-xs/5 text-muted">{count}</span>
        {group && (
          <span className="flex flex-wrap items-center gap-1.5">
            {groupFacts(group, now).map(f => (
              <Badge key={f.label} tone={f.tone} title={f.title}>
                <span className="max-w-80 truncate">{f.label}</span>
              </Badge>
            ))}
          </span>
        )}
        {open && aside}
      </div>
      {open && children}
    </section>
  );
}
