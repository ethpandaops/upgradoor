import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';

import { list, type Rollout } from '../api/types';
import { createHarness, PRIMARY, renderWithApp } from '../test/harness';
import { timestamp } from '../lib/format';
import type { ActionIntent } from '../components/ActionDialog';
import { RecentRollouts, RolloutCard, RolloutTargets, RolloutsTab, policyText } from './RolloutsTab';

const digest = (c: string) => `sha256:${c.repeat(64)}`;

function rollout(p: Partial<Rollout>): Rollout {
  return {
    id: 'ro-1',
    kind: 'group',
    key: 'unit:cl#prysm@0011223344556677',
    title: 'prysm cl',
    state: 'active',
    paused: false,
    approved: false,
    force: false,
    ignoreBudget: false,
    ignoreGate: false,
    ignoreWindow: false,
    createdBy: 'scheduler',
    createdAt: '2026-11-20T10:00:00Z',
    updatedAt: '2026-11-20T10:00:00Z',
    hosts: [],
    policy: 'auto',
    ...p,
  };
}

describe('RolloutsTab', () => {
  it('shows a group rollout with its kind, its team and what it moves them to', async () => {
    const h = await createHarness({ mode: 'open' });
    renderWithApp(<RolloutsTab />, h);

    const card = await screen.findByRole('article', { name: /^lighthouse cl: sigp\/lighthouse:unstable to / });
    expect(within(card).getByTitle(/^Moves the containers of one kind of one team/)).toHaveTextContent('group');
    expect(card).toHaveTextContent('kind cl');
    expect(card).toHaveTextContent('team lighthouse');

    const targets = within(card).getByRole('list', { name: /^Targets of / });
    expect(
      within(targets)
        .getAllByRole('listitem')
        .map(li => li.textContent)
    ).toEqual([expect.stringMatching(/^sigp\/lighthouse:unstable@[0-9a-f]{12}revision [0-9a-f]{8}$/) as string]);

    // A host that waits to pull its image again says so.
    const hosts = within(card).getByRole('table', { name: /^Hosts of / });
    expect(within(hosts).getByText('lighthouse-geth-4').closest('tr')).toHaveTextContent(
      'waiting to pull its image again after a failed pull'
    );
  });
});

describe('RolloutsTab, a member released as no worse', () => {
  it('calls it done (no worse), and a plain done member done', async () => {
    const h = await createHarness({ mode: 'open' });
    renderWithApp(<RolloutsTab />, h);

    const card = await screen.findByRole('article', { name: /^lighthouse cl: / });
    const hosts = within(card).getByRole('table', { name: /^Hosts of / });
    const row = (host: string) => within(hosts).getByText(host).closest('tr') as HTMLElement;

    expect(within(row('rpc-1')).getByText('done (no worse)')).toHaveAttribute(
      'title',
      expect.stringMatching(/Not a success of the rollout\.$/) as string
    );
    expect(within(row('lighthouse-geth-1')).getByText('done')).toBeInTheDocument();
  });
});

describe('RolloutsTab, a held member', () => {
  it('names the holders instead of a plain pending, and counts the held members', async () => {
    const h = await createHarness({ mode: 'open' });
    await h.api.action({ action: 'hold', body: { hosts: ['lighthouse-geth-3'], reason: 'disk swap' } });
    renderWithApp(<RolloutsTab />, h);

    const card = await screen.findByRole('article', { name: /^lighthouse cl: / });
    const row = within(within(card).getByRole('table', { name: /^Hosts of / }))
      .getByText('lighthouse-geth-3')
      .closest('tr') as HTMLElement;
    expect(await within(row).findAllByText('held by staff')).toHaveLength(2);
    expect(row).toHaveTextContent('not rolled while it lasts');
    expect(row).not.toHaveTextContent('pending');
    expect(within(card).getByRole('img', { name: /^\d+ hosts: / })).toHaveAccessibleName(
      expect.stringMatching(/ waiting, 1 held/) as string
    );
  });
});

describe('RolloutsTab, a member whose host is leased for other work', () => {
  it('names the rollout of that lease instead of a missing queue place', async () => {
    const h = await createHarness({ mode: 'open' });
    await h.api.action({
      action: 'reboot',
      body: {
        hosts: ['lighthouse-geth-2'],
        all: false,
        staggered: true,
        force: false,
        ignoreBudget: false,
        reason: '',
      },
    });
    renderWithApp(<RolloutsTab />, h);

    const card = await screen.findByRole('article', { name: 'Manual reboot of lighthouse-geth-2' });
    const row = within(within(card).getByRole('table', { name: /^Hosts of / }))
      .getByText('lighthouse-geth-2')
      .closest('tr') as HTMLElement;
    expect(row).toHaveTextContent(
      /host is leased for lighthouse cl: .+ \(lease verifying\); waits for that lease to end/
    );
    expect(row).not.toHaveTextContent('not in the queue');
  });
});

describe('RolloutsTab, decisions of a person', () => {
  it('approves a verifying lease now, showing its readiness note', async () => {
    const user = userEvent.setup();
    const h = await createHarness({ mode: 'open' });
    renderWithApp(<RolloutsTab />, h);

    const card = await screen.findByRole('article', { name: /^lighthouse cl: / });
    const row = within(within(card).getByRole('table', { name: /^Hosts of / }))
      .getByText('lighthouse-geth-2')
      .closest('tr') as HTMLElement;
    await user.click(within(row).getByRole('button', { name: 'Approve now…' }));

    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByRole('list', { name: 'Current state' })).toHaveTextContent(/^Readiness: .+/);
    await user.click(within(dialog).getByRole('button', { name: 'Approve now' }));

    await waitFor(() => {
      expect(h.calls.some(c => c.path === '/api/v1/actions/approve-lease')).toBe(true);
    });
    expect(h.calls.find(c => c.path === '/api/v1/actions/approve-lease')?.body).toMatchObject({
      host: 'lighthouse-geth-2',
      reason: '',
    });
  });

  it('ends a lease as cancelled: the rollout pauses and the host waits for a retry, not failed', async () => {
    const user = userEvent.setup();
    const h = await createHarness({ mode: 'open' });
    renderWithApp(<RolloutsTab />, h);

    await user.click(await screen.findByRole('tab', { name: /^Leases/ }));
    const leases = await screen.findByRole('table', { name: 'Active leases' });
    await user.click(within(leases).getByRole('button', { name: 'End the lease of lighthouse-geth-2' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'End the lease' }));

    await user.click(screen.getByRole('tab', { name: /^Open rollouts/ }));
    const card = await screen.findByRole('article', { name: /^lighthouse cl: / });
    await waitFor(() => {
      expect(card).toHaveTextContent('paused (lighthouse-geth-2 cancelled by anonymous)');
    });
    const row = within(within(card).getByRole('table', { name: /^Hosts of / }))
      .getByText('lighthouse-geth-2')
      .closest('tr') as HTMLElement;
    expect(row).toHaveTextContent('cancelled');
    expect(row).not.toHaveTextContent('failed');
    expect(within(row).getByRole('button', { name: /^Retry lighthouse-geth-2/ })).toBeEnabled();
  });

  it('lets a rollout that waits at the closed gate pass it, and badges it', async () => {
    const user = userEvent.setup();
    const h = await createHarness({ mode: 'open' });
    h.controller.setGateFailing(true);
    renderWithApp(<RolloutsTab />, h);

    const button = (await screen.findAllByRole('button', { name: 'Roll despite network state…' }))[0];
    if (!button) throw new Error('no rollout waits at the gate');
    const card = button.closest('article') as HTMLElement;
    await user.click(button);

    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByRole('list', { name: 'Current state' })).toHaveTextContent(/Network gate closed: /);
    await user.click(within(dialog).getByRole('button', PRIMARY));

    await waitFor(() => {
      expect(within(card).getByText('ignores gate')).toBeInTheDocument();
    });
    // Past the gate a member may still wait for the budget: what is left to lift is the budget.
    const next = within(card).queryByRole('button', { name: 'Roll despite network state…' });
    if (next) {
      await user.click(next);
      expect(within(screen.getByRole('dialog')).getByRole('list', { name: 'Current state' })).toHaveTextContent(
        /^Validator budget: /
      );
    }
    expect(h.calls.some(c => c.path === '/api/v1/actions/ignore-gate')).toBe(true);
  });
});

describe('RolloutsTab, waits a person may lift', () => {
  it('lets a rollout whose member waits for the budget ignore it, and badges it', async () => {
    const user = userEvent.setup();
    const h = await createHarness({ mode: 'open' });
    renderWithApp(<RolloutsTab />, h);

    const button = (await screen.findAllByRole('button', { name: 'Roll despite network state…' }))[0];
    if (!button) throw new Error('no rollout waits for the budget');
    const card = button.closest('article') as HTMLElement;
    await user.click(button);

    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByRole('list', { name: 'Current state' })).toHaveTextContent(
      /Validator budget: validators down: /
    );
    await user.click(within(dialog).getByRole('button', PRIMARY));

    await waitFor(() => {
      expect(within(card).getByText('ignores budget')).toBeInTheDocument();
    });
    expect(within(card).queryByRole('button', { name: 'Roll despite network state…' })).not.toBeInTheDocument();
    const body = h.calls.find(c => c.path === '/api/v1/actions/ignore-budget')?.body as { rollout: string };
    const audit = await h.api.audit({ action: 'action.ignore-budget' });
    expect(list(audit.entries)[0]).toMatchObject({
      target: body.rollout,
      detail: { before: { ignoreBudget: false }, after: { ignoreBudget: true } },
    });
  });

  it('offers to approve an auto rollout that waits at the closed gate', async () => {
    const user = userEvent.setup();
    const h = await createHarness({ mode: 'open' });
    h.controller.setGateFailing(true);
    renderWithApp(<RolloutsTab />, h);

    const badge = (await screen.findAllByText('waiting at closed gate'))[0];
    if (!badge) throw new Error('no auto rollout waits at the gate');
    expect(badge).toHaveAttribute('title', expect.stringMatching(/never roll through a closed network gate/) as string);
    const card = badge.closest('article') as HTMLElement;
    await user.click(within(card).getByRole('button', { name: 'Approve…' }));

    const dialog = screen.getByRole('dialog');
    const notes = within(dialog).getByRole('list', { name: 'Current state' });
    expect(notes).toHaveTextContent(/Network gate closed: /);
    expect(notes).toHaveTextContent('one host at a time');
    await user.click(within(dialog).getByRole('button', { name: 'Approve' }));

    await waitFor(() => {
      expect(within(card).queryByText('waiting at closed gate')).not.toBeInTheDocument();
    });
    expect(h.calls.some(c => c.path === '/api/v1/actions/resume')).toBe(true);
  });
});

describe('RolloutsTab, a host action', () => {
  it("names the action and shows each host's exit code and output", async () => {
    const user = userEvent.setup();
    const h = await createHarness({ mode: 'open' });
    await h.api.action({
      action: 'host-action',
      body: { action: 'security-upgrades', hosts: ['lighthouse-geth-1', 'prysm-geth-1', 'teku-besu-1'], reason: '' },
    });
    renderWithApp(<RolloutsTab />, h);

    const card = await screen.findByRole('article', { name: 'action security-upgrades on 3 host(s)' });
    expect(card).toHaveTextContent('action security-upgrades');
    expect(card).toHaveTextContent('halted: prysm-geth-1 failed');

    const hosts = within(card).getByRole('table', { name: /^Hosts of / });
    const member = (host: string) => within(hosts).getByText(host).closest('tr') as HTMLElement;
    expect(within(member('lighthouse-geth-1')).getByText('exit 0')).toBeInTheDocument();
    expect(within(member('teku-besu-1')).getByText('timed out')).toBeInTheDocument();

    const failed = member('prysm-geth-1');
    expect(failed).toHaveTextContent('action security-upgrades exited with code 100');
    expect(within(failed).getByText('exit 100')).toBeInTheDocument();
    const output = within(failed).getByLabelText('Output of security-upgrades on prysm-geth-1');
    expect(output.closest('details')).not.toHaveAttribute('open');
    await user.click(within(failed).getByText(/^output \(last \d+ lines\)$/));
    expect(output.closest('details')).toHaveAttribute('open');
    expect(output).toHaveTextContent('Could not get lock /var/lib/dpkg/lock-frontend');
  });
});

describe('RolloutsTab, one list at a time', () => {
  const selected = () => screen.getAllByRole('tab').find(t => t.getAttribute('aria-selected') === 'true');

  it('shows the open rollouts first, with a summary panel for each list', async () => {
    const h = await createHarness({ mode: 'open' });
    renderWithApp(<RolloutsTab />, h);

    await screen.findByRole('article', { name: /^lighthouse cl: / });
    const list = screen.getByRole('tablist', { name: 'Rollout lists' });
    const tabs = within(list).getAllByRole('tab');
    expect(tabs).toHaveLength(3);
    const scheduler = screen.getByRole('group', { name: 'Scheduler' });
    expect(list).not.toContainElement(scheduler);
    expect(within(scheduler).getByRole('button', { name: /Pause all/ })).toBeInTheDocument();
    const [open, leases, finished] = tabs as [HTMLElement, HTMLElement, HTMLElement];
    expect(open).toHaveAccessibleName(/^Open rollouts \d+$/);
    expect(leases).toHaveAccessibleName(/^Leases \d+$/);
    expect(finished).toHaveAccessibleName(/^Finished rollouts \d+$/);
    expect(tabs.filter(t => t.getAttribute('aria-selected') === 'true')).toEqual([open]);
    expect(open).toHaveAccessibleDescription(/\d+ active/);
    expect(leases).toHaveAccessibleDescription(/\d+ verifying; recently ended: \d+ released/);

    const panel = screen.getByRole('tabpanel');
    expect(panel).toHaveAttribute('aria-labelledby', open.id);
    expect(within(panel).queryByRole('table', { name: 'Active leases' })).not.toBeInTheDocument();
    expect(within(panel).queryByRole('table', { name: 'Recent rollouts' })).not.toBeInTheDocument();
  });

  it('shows only the list of the chosen panel and keeps it in the URL hash', async () => {
    const user = userEvent.setup();
    const h = await createHarness({ mode: 'open' });
    renderWithApp(<RolloutsTab />, h);

    await user.click(await screen.findByRole('tab', { name: /^Leases/ }));
    expect(window.location.hash).toBe('#rollouts/leases');
    expect(selected()).toHaveAccessibleName(/^Leases/);
    const panel = screen.getByRole('tabpanel');
    expect(within(panel).getByRole('table', { name: 'Active leases' })).toBeInTheDocument();
    expect(screen.queryByRole('article')).not.toBeInTheDocument();

    await user.click(within(panel).getByRole('button', { name: /^Recently ended/ }));
    expect(window.location.hash).toBe('#rollouts/leases/recent');
    expect(screen.getByRole('table', { name: 'Recent leases' })).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /^Finished rollouts/ }));
    expect(window.location.hash).toBe('#rollouts/finished');
    expect(screen.getByRole('table', { name: 'Recent rollouts' })).toBeInTheDocument();
    expect(screen.queryByRole('table', { name: 'Recent leases' })).not.toBeInTheDocument();
  });

  it('moves between the panels with the arrow keys, Home and End', async () => {
    const user = userEvent.setup();
    const h = await createHarness({ mode: 'open' });
    renderWithApp(<RolloutsTab />, h);

    const open = await screen.findByRole('tab', { name: /^Open rollouts/ });
    expect(open).toHaveAttribute('tabindex', '0');
    expect(screen.getByRole('tab', { name: /^Leases/ })).toHaveAttribute('tabindex', '-1');

    open.focus();
    await user.keyboard('{ArrowRight}');
    expect(screen.getByRole('tab', { name: /^Leases/ })).toHaveFocus();
    expect(window.location.hash).toBe('#rollouts/leases');
    await user.keyboard('{End}');
    expect(screen.getByRole('tab', { name: /^Finished rollouts/ })).toHaveFocus();
    expect(window.location.hash).toBe('#rollouts/finished');
    await user.keyboard('{ArrowRight}');
    expect(screen.getByRole('tab', { name: /^Open rollouts/ })).toHaveFocus();
    expect(window.location.hash).toBe('#rollouts');
    await user.keyboard('{ArrowLeft}');
    expect(selected()).toHaveAccessibleName(/^Finished rollouts/);
    await user.keyboard('{Home}');
    expect(selected()).toHaveAccessibleName(/^Open rollouts/);
  });

  it.each([
    ['#rollouts/leases', 'Leases', 'Active leases'],
    ['#rollouts/leases/recent', 'Leases', 'Recent leases'],
    ['#rollouts/finished', 'Finished rollouts', 'Recent rollouts'],
  ])('opens at the list a link names: %s', async (hash, tab, table) => {
    window.location.hash = hash;
    const h = await createHarness({ mode: 'open' });
    renderWithApp(<RolloutsTab />, h);

    expect(await screen.findByRole('table', { name: table })).toBeInTheDocument();
    expect(selected()).toHaveAccessibleName(new RegExp(`^${tab} \\d+$`));
  });

  it('opens an unknown place at the open rollouts', async () => {
    window.location.hash = '#rollouts/nonsense';
    const h = await createHarness({ mode: 'open' });
    renderWithApp(<RolloutsTab />, h);

    expect(await screen.findByRole('article', { name: /^lighthouse cl: / })).toBeInTheDocument();
    expect(selected()).toHaveAccessibleName(/^Open rollouts/);
  });
});

describe('RolloutTargets', () => {
  it('names a tag at its digest, and a soft deploy with its container and a changed command line', () => {
    render(
      <RolloutTargets
        label="Targets"
        targets={[
          { image: 'gcr.io/offchainlabs/prysm/beacon-chain:latest', digest: digest('a') },
          {
            image: 'gcr.io/offchainlabs/prysm/validator:latest',
            digest: digest('b'),
            spec: 'k1',
            container: 'prysm-validator',
            flags: true,
          },
        ]}
      />
    );

    expect(screen.getAllByRole('listitem').map(li => li.textContent)).toEqual([
      'gcr.io/offchainlabs/prysm/beacon-chain:latest@aaaaaaaaaaaa',
      'specprysm-validator→gcr.io/offchainlabs/prysm/validator:latest@bbbbbbbbbbbbcommand line changed',
    ]);
  });

  it('shows what a soft deploy changes, folded away', () => {
    render(
      <RolloutTargets
        label="Targets"
        targets={[
          {
            image: 'ethpandaops/geth:v2',
            digest: digest('a'),
            spec: 'k1',
            container: 'geth',
            fromImage: 'ethpandaops/geth:v1',
            flags: true,
            command: { added: ['--syncmode=full'], removed: ['--syncmode=snap'] },
          },
        ]}
      />
    );

    const target = screen.getByRole('list', { name: 'Targets' });
    expect(target).toHaveTextContent('from ethpandaops/geth:v1');
    expect(target).toHaveTextContent('command line changed +1 \u22121');
    const change = screen.getByRole('list', { name: 'Command line change of geth' });
    expect(change.closest('details')).not.toHaveAttribute('open');
    expect(change).toHaveTextContent('--syncmodesnap→full');
  });
});

describe('RecentRollouts', () => {
  it('wraps a long title anywhere instead of keeping it on one line', () => {
    const title = 'unlabelled: ghcr.io/ethpandaops/some-long-image-name/with-path:master-latest to 1ca62ee4bc52';
    render(<RecentRollouts rollouts={[rollout({ title, state: 'completed' })]} leases={new Map()} />);

    const cell = screen.getByRole('cell', { name: title });
    expect(cell).toHaveClass('whitespace-normal', 'wrap-anywhere');
    expect(cell).not.toHaveClass('whitespace-nowrap');
  });
});

describe('RecentRollouts, times', () => {
  it('shows when a rollout opened and ended as local timestamps, not relative to now', () => {
    const opened = new Date(2026, 10, 27, 23, 58, 2).toISOString();
    const ended = new Date(2026, 10, 28, 1, 4, 25).toISOString();
    render(
      <RecentRollouts
        rollouts={[rollout({ state: 'completed', createdAt: opened, endedAt: ended })]}
        leases={new Map()}
      />
    );

    const row = screen.getByText('prysm cl').closest('tr') as HTMLElement;
    expect(within(row).getByText('2026-11-27 23:58:02')).toHaveAttribute('datetime', opened);
    expect(within(row).getByText('2026-11-28 01:04:25')).toHaveAttribute('datetime', ended);
    expect(row).not.toHaveTextContent(/ago|just now/);
    expect(timestamp(ended)).toBe('2026-11-28 01:04:25');
  });
});

describe('policyText', () => {
  it('names the setting the policy of an image rollout comes from', () => {
    expect(policyText(rollout({ policy: 'manual', policySource: 'kind', containerKind: 'cl' }))).toBe(
      'policy manual (kind cl)'
    );
    expect(policyText(rollout({ policy: 'manual', policySource: 'kind', containerKind: undefined }))).toBe(
      'policy manual (kind other)'
    );
    expect(policyText(rollout({ policy: 'manual', policySource: 'client', team: 'prysm' }))).toBe(
      'policy manual (client prysm)'
    );
    expect(policyText(rollout({ policy: 'manual', policySource: 'default' }))).toBe(
      'policy manual (default for images)'
    );
    expect(policyText(rollout({ policy: 'auto', policySource: 'deploy' }))).toBe('policy auto (Ansible deploy)');
    expect(policyText(rollout({ kind: 'reboot', policy: 'manual' }))).toBe('policy manual');
  });
});

describe('RolloutCard, host groups', () => {
  const waiting = rollout({
    hostGroup: 'benchmark-ci',
    team: 'prysm',
    hosts: [{ host: 'bench-1', state: 'pending', stage: 1, updatedAt: '2026-11-20T10:00:00Z' }],
  });
  const queue = new Map([
    [
      'bench-1',
      {
        host: 'bench-1',
        position: 1,
        reason: 'outside window, opens 2099-01-03T02:00:00Z',
        wait: 'window' as const,
        rollout: 'ro-1',
        rollouts: ['ro-1'],
      },
    ],
  ]);

  it('names the group, and lets a rollout that waits for the closed window pass it', async () => {
    const h = await createHarness({ mode: 'open' });
    const intents: ActionIntent[] = [];
    renderWithApp(
      <RolloutCard rollout={waiting} queue={queue} leases={new Map()} onAction={i => intents.push(i)} />,
      h
    );
    const user = userEvent.setup();

    const card = screen.getByRole('article', { name: 'prysm cl' });
    expect(card).toHaveTextContent('group benchmark-ci');
    expect(within(card).getByText('bench-1').closest('tr')).toHaveTextContent(
      /starts when the window opens at 2099-01-0\d \d\d:\d\d:00/
    );
    await user.click(within(card).getByRole('button', { name: 'Ignore window…' }));
    const intent = intents[0];
    if (intent?.kind !== 'call') throw new Error('no call intent');
    expect(intent.notes).toEqual(['Grant window: outside window, opens 2099-01-03T02:00:00Z']);
    expect(intent.make(' urgent ')).toEqual({ action: 'ignore-window', body: { rollout: 'ro-1', reason: 'urgent' } });
  });

  it('badges a rollout that ignores the window, and hides the team without the teams module', async () => {
    const h = await createHarness({ mode: 'open' });
    renderWithApp(
      <RolloutCard rollout={{ ...waiting, ignoreWindow: true }} queue={queue} leases={new Map()} onAction={() => {}} />,
      h,
      { network: true, teams: false }
    );

    const card = screen.getByRole('article', { name: 'prysm cl' });
    expect(within(card).getByText('ignores window')).toBeInTheDocument();
    expect(within(card).queryByRole('button', { name: 'Ignore window…' })).not.toBeInTheDocument();
    expect(card).not.toHaveTextContent('team prysm');
  });

  it('does not name the default group while it is the only one', async () => {
    const h = await createHarness({ mode: 'open' });
    renderWithApp(<RolloutCard rollout={rollout({})} queue={new Map()} leases={new Map()} onAction={() => {}} />, h);
    expect(screen.getByRole('article', { name: 'prysm cl' })).not.toHaveTextContent(/group default/);
  });
});
