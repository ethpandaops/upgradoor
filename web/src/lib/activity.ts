// What the Overview says about the scheduler's state: which queued hosts will
// be served by themselves, and what is stuck until somebody acts.

import {
  list,
  type DeployWindow,
  type Gate,
  type HostGroupRow,
  type HostListing,
  type QueueEntry,
  type Rollout,
  type WaitKind,
} from '../api/types';
import { GATE_APPROVAL_HINT, approvableAtGate } from './approvals';
import { absoluteTime, pauseLabel } from './format';

type AttentionKind =
  | 'gate'
  | 'paused'
  | 'deploy-window'
  | 'halted'
  | 'approval'
  | 'gate-approval'
  | 'rollout-paused'
  | 'held'
  | 'incompatible'
  | 'silent'
  | 'verb'
  | 'group-busy'
  | 'busy'
  | 'window';

export interface AttentionItem {
  /** Stable key for the list. */
  id: string;
  kind: AttentionKind;
  tone: 'danger' | 'warning';
  title: string;
  detail: string;
  /** The hosts that wait because of it. */
  hosts: string[];
  /** The rollout to act on (halted, approval, gate-approval, rollout-paused). */
  rollout?: Rollout;
}

const ROLLOUT_WAITS: ReadonlySet<WaitKind> = new Set(['halted', 'approval', 'rollout-paused']);

function waitingHosts(n: number): string {
  return n === 1 ? '1 host waits' : `${n} hosts wait`;
}

/** UNKNOWN_BUSY starts the busy reason of a group whose group-scope check reporter is stale. */
const UNKNOWN_BUSY = 'state unknown';

/**
 * attentionItems groups everything that keeps hosts from being served until
 * the network recovers, a host group's window opens, a busy host is done or a
 * person acts: what is broken (a closed gate, a halted rollout) first, then
 * what merely waits. Without a network gate is undefined.
 */
export function attentionItems(input: {
  gate: Gate | undefined;
  paused: boolean;
  deployWindow?: DeployWindow;
  queue: readonly QueueEntry[];
  rollouts: readonly Rollout[];
  hosts: readonly HostListing[];
  hostGroups?: readonly HostGroupRow[];
  /** fleet names the default host group. */
  fleet?: string;
}): AttentionItem[] {
  const { queue } = input;
  const items: AttentionItem[] = [];
  const hostsWaiting = (wait: WaitKind) => queue.filter(q => q.wait === wait).map(q => q.host);

  if (input.gate && !input.gate.ok) {
    const waiting = hostsWaiting('gate');
    items.push({
      id: 'gate',
      kind: 'gate',
      tone: 'danger',
      title: 'The network gate is closed',
      detail:
        (list(input.gate.reasons).join(' · ') || 'no reason given') +
        (waiting.length > 0 ? `. ${waitingHosts(waiting.length)} for it to open.` : '. Nothing new is started.'),
      hosts: waiting,
    });
  }

  if (input.paused) {
    items.push({
      id: 'paused',
      kind: 'paused',
      tone: 'warning',
      title: 'The scheduler is paused',
      detail: 'No lease is granted until it is resumed.',
      hosts: hostsWaiting('paused'),
    });
  }

  if (input.deployWindow?.open) {
    const waiting = hostsWaiting('deploy-window');
    items.push({
      id: 'deploy-window',
      kind: 'deploy-window',
      tone: 'warning',
      title: `Initial deployment window until ${absoluteTime(input.deployWindow.until)}`,
      detail:
        'Nothing but Ansible deploys is granted until it ends or upgradoor is armed' +
        (waiting.length > 0 ? `. ${waitingHosts(waiting.length)}.` : '.'),
      hosts: waiting,
    });
  }

  const byId = new Map(input.rollouts.map(r => [r.id, r]));
  const groups = new Map<string, AttentionItem>();

  for (const q of queue) {
    if (!ROLLOUT_WAITS.has(q.wait)) continue;

    // The rollout the reason is about: the plan names it.
    const rollout = q.rollout === undefined ? undefined : byId.get(q.rollout);
    const id = `${q.wait}/${rollout?.id ?? ''}`;

    let item = groups.get(id);
    if (!item) {
      const name = rollout?.title ?? 'A rollout';
      item = {
        id,
        kind: q.wait as AttentionKind,
        tone: q.wait === 'halted' ? 'danger' : 'warning',
        title:
          q.wait === 'halted'
            ? `${name} is halted`
            : q.wait === 'approval'
              ? `${name} waits for approval`
              : `${name} is ${pauseLabel(rollout?.pauseReason)}`,
        detail: q.wait === 'halted' ? (rollout?.reason ?? q.reason) : '',
        hosts: [],
        rollout,
      };
      groups.set(id, item);
      items.push(item);
    }
    item.hosts.push(q.host);
  }

  for (const item of groups.values()) {
    const waits = `${waitingHosts(item.hosts.length)}.`;
    item.detail = item.detail ? `${item.detail}. ${waits}` : waits;
  }

  // An auto rollout at the closed gate rolls through it only once a person approves it.
  const byHost = new Map(queue.map(q => [q.host, q]));
  for (const rollout of input.gate ? input.rollouts : []) {
    if (!approvableAtGate(rollout, byHost)) continue;
    const hosts = queue.filter(q => q.wait === 'gate' && q.rollout === rollout.id).map(q => q.host);
    items.push({
      id: `gate-approval/${rollout.id}`,
      kind: 'gate-approval',
      tone: 'warning',
      title: `${rollout.title} waits at the closed gate`,
      detail: `${GATE_APPROVAL_HINT}. ${waitingHosts(hosts.length)}.`,
      hosts,
      rollout,
    });
  }

  const held = hostsWaiting('held');
  if (held.length > 0) {
    items.push({
      id: 'held',
      kind: 'held',
      tone: 'warning',
      title: held.length === 1 ? `${held[0] as string} is held` : `${held.length} hosts are held`,
      detail: 'Held hosts have updates pending and are skipped until the hold is lifted.',
      hosts: held,
    });
  }

  // The controller serves these agents nothing: they wait like silent ones, for another reason.
  const incompatible = input.hosts.filter(h => h.incompatible).map(h => h.name);
  if (incompatible.length > 0) {
    items.push({
      id: 'incompatible',
      kind: 'incompatible',
      tone: 'danger',
      title:
        incompatible.length === 1
          ? `${incompatible[0] as string} runs an unsupported agent`
          : `${incompatible.length} hosts run an unsupported agent`,
      detail:
        "The controller does not support the agent's protocol version; the host gets no work until one of them is updated.",
      hosts: incompatible,
    });
  }

  // Every silent host counts, queued or not: nobody knows what it needs.
  const unsupported = new Set(incompatible);
  const silent = [...new Set([...hostsWaiting('silent'), ...input.hosts.filter(h => h.stale).map(h => h.name)])].filter(
    h => !unsupported.has(h)
  );
  if (silent.length > 0) {
    items.push({
      id: 'silent',
      kind: 'silent',
      tone: 'warning',
      title: silent.length === 1 ? `${silent[0] as string} is silent` : `${silent.length} hosts are silent`,
      detail: 'The agent has stopped syncing; the host is left alone until it reports again.',
      hosts: silent,
    });
  }

  // Busy and window waits clear by themselves; an unknown busy state is told per host group.
  const groupOf = new Map(input.hosts.map(h => [h.name, h.group ?? '']));
  const label = (name: string) => name || input.fleet || 'default';
  const unknown = list(input.hostGroups).filter(g => g.busy?.startsWith(UNKNOWN_BUSY));

  for (const g of unknown) {
    const waiting = hostsWaiting('busy').filter(h => groupOf.get(h) === g.name);
    items.push({
      id: `group-busy/${g.name}`,
      kind: 'group-busy',
      tone: 'warning',
      title: `The busy state of ${label(g.name)} is unknown`,
      detail:
        `Busy ${g.busy ?? UNKNOWN_BUSY}: no host of the group is disrupted until it reports again` +
        (waiting.length > 0 ? `. ${waitingHosts(waiting.length)}.` : '.'),
      hosts: waiting,
    });
  }

  const busy = hostsWaiting('busy').filter(h => !unknown.some(g => g.name === groupOf.get(h)));
  if (busy.length > 0) {
    items.push({
      id: 'busy',
      kind: 'busy',
      tone: 'warning',
      title: busy.length === 1 ? `${busy[0] as string} is busy` : `${busy.length} hosts are busy`,
      detail: 'A busy check keeps the host from being disrupted; it is served once the check clears.',
      hosts: busy,
    });
  }

  const windows = new Map<string, string[]>();
  for (const h of hostsWaiting('window')) {
    const g = groupOf.get(h) ?? '';
    windows.set(g, [...(windows.get(g) ?? []), h]);
  }
  for (const [g, hosts] of windows) {
    const next = list(input.hostGroups).find(row => row.name === g)?.windowNext;
    items.push({
      id: `window/${g}`,
      kind: 'window',
      tone: 'warning',
      title: `The grant window of ${label(g)} is closed`,
      detail: `No new lease until it opens${next ? ` at ${absoluteTime(next)}` : ''}. ${waitingHosts(hosts.length)}.`,
      hosts,
    });
  }

  const verb = hostsWaiting('verb');
  if (verb.length > 0) {
    items.push({
      id: 'verb',
      kind: 'verb',
      tone: 'warning',
      title: verb.length === 1 ? `${verb[0] as string} refuses the work` : `${verb.length} hosts refuse the work`,
      detail: 'The agent configuration does not allow what the rollout needs.',
      hosts: verb,
    });
  }

  // Stable: within a tone the order above stands.
  return [...items.filter(i => i.tone === 'danger'), ...items.filter(i => i.tone !== 'danger')];
}
