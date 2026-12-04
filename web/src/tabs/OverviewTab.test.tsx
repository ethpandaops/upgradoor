import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { list, type Gate, type LiveViews, type PublicImage } from '../api/types';
import type * as wireModule from '../api/wire';
import { LIGHTHOUSE_IMAGE } from '../mock/fixture';
import { createHarness, renderWithApp, PRIMARY } from '../test/harness';
import { ImageSummary, OverviewTab } from './OverviewTab';

const noTab = () => undefined;

/** rewrite.views, when set, changes the views the page assembled from the stream. */
const rewrite: { views?: (views: Partial<LiveViews>) => Partial<LiveViews> } = {};

vi.mock('../api/wire', async importOriginal => {
  const wire = await importOriginal<typeof wireModule>();
  return {
    ...wire,
    buildViews: (...args: Parameters<typeof wire.buildViews>) => {
      const views = wire.buildViews(...args);
      return rewrite.views ? rewrite.views(views) : views;
    },
  };
});

afterEach(() => {
  rewrite.views = undefined;
});

describe('OverviewTab, logged out (public data only)', () => {
  it('shows the gate, the participation and the images, and requests no authenticated route', async () => {
    const h = await createHarness({ mode: 'auth', loggedIn: false });
    renderWithApp(<OverviewTab onOpenTab={noTab} />, h);

    const gate = await screen.findByRole('region', { name: 'Network gate' });
    expect(gate).toHaveTextContent('Open');
    expect(gate).toHaveTextContent('Finality lag 2 epochs');

    expect(await screen.findByRole('region', { name: 'Participation' })).toHaveTextContent(/[\d.]+%/);
    // Per slot, and without a login without host rows.
    expect(
      await screen.findByRole('img', { name: /^Attestations: \d+ of \d+ included in slots \d+–\d+ \([\d.]+%\)$/ })
    ).toBeInTheDocument();

    const images = await screen.findByRole('region', { name: 'Client images' });
    const lighthouse = (await within(images).findByText(LIGHTHOUSE_IMAGE)).closest('tr');
    expect(lighthouse).toHaveTextContent('3/7');
    expect(lighthouse).toHaveTextContent('roll pending');

    // The branch is ahead of the image: the head, what the image is built from, and what the hosts run.
    expect(lighthouse).toHaveTextContent('build pending');
    expect(lighthouse).toHaveTextContent(/next builder run \d\d:45/);
    const row = within(lighthouse as HTMLElement);
    expect(row.getByRole('link', { name: 'sigp/lighthouse@unstable' })).toHaveAttribute(
      'href',
      'https://github.com/sigp/lighthouse/tree/unstable'
    );
    expect(row.getByRole('link', { name: '7c1f9be' })).toHaveAttribute(
      'href',
      'https://github.com/sigp/lighthouse/commit/7c1f9be2a0e4d3b6c5a49788f6e5d4c3b2a19087'
    );
    // The image's commit opens what it lacks; the hosts behind run an older one.
    expect(row.getAllByRole('link', { name: 'd450b29' })[0]).toHaveAttribute(
      'href',
      'https://github.com/sigp/lighthouse/compare/d450b29...7c1f9be2a0e4d3b6c5a49788f6e5d4c3b2a19087'
    );
    expect(lighthouse).toHaveTextContent('d450b29×39f8e7d6×4');
    // An image whose branch head is built and rolled everywhere says so.
    const geth = (await within(images).findByText('ethpandaops/geth:master')).closest('tr');
    expect(within(geth as HTMLElement).getAllByRole('link', { name: '1df30b1' })).toHaveLength(3);
    expect(geth).toHaveTextContent('✓ up to date');
    expect(geth).not.toHaveTextContent('pending');
    // A check that failed claims nothing.
    const lodestar = (await within(images).findByText('chainsafe/lodestar:next')).closest('tr');
    expect(lodestar).toHaveTextContent('? not verified');
    expect(lodestar).not.toHaveTextContent('up to date');
    // Nor does a branch whose head could not be read count as having none.
    const teku = (await within(images).findByText('consensys/teku:develop')).closest('tr');
    expect(teku).toHaveTextContent('? not verified');
    expect(teku).not.toHaveTextContent('rolled');
    // The images are listed by layer, the execution clients first, under one set of column headers.
    expect(
      within(images)
        .getAllByRole('columnheader')
        .map(h => h.textContent)
    ).toEqual(
      expect.arrayContaining(['Image', 'Branch', 'Branch head', 'Image built from', 'Running', 'Status', 'Hosts'])
    );
    expect(within(images).getByRole('rowgroup', { name: 'Execution clients' })).toHaveTextContent(
      'ethpandaops/geth:master'
    );
    expect(within(images).getByRole('rowgroup', { name: 'Consensus clients' })).toHaveTextContent(LIGHTHOUSE_IMAGE);
    expect(images).toHaveTextContent('1 build pending');
    // The lookup on request needs a login.
    expect(within(images).queryByRole('button', { name: 'Check registries now' })).not.toBeInTheDocument();

    expect(await screen.findByRole('region', { name: 'Updates pending' })).toHaveTextContent(/of 24 hosts/);

    // Nothing about single hosts' work is on the public page.
    for (const name of ['In progress', 'Up next', 'Needs attention', 'Outage budget', 'Scheduler']) {
      expect(screen.queryByRole('region', { name })).not.toBeInTheDocument();
    }
    const legend = await screen.findByRole('list', { name: 'Legend' });
    expect(legend).toHaveTextContent('AttestedMissedGate threshold 90%');
    expect(legend).not.toHaveTextContent('Update by upgradoor');
    expect(screen.getByText(/Log in to see which hosts are being updated/)).toBeInTheDocument();

    expect(h.userCalls()).toEqual([]);
    expect(h.calls.every(c => c.authorization === null)).toBe(true);
  });

  it('shows what the controller pushes without asking again', async () => {
    const h = await createHarness({ mode: 'auth', loggedIn: false });
    renderWithApp(<OverviewTab onOpenTab={noTab} />, h);

    const gate = await screen.findByRole('region', { name: 'Network gate' });
    expect(gate).toHaveTextContent('Open');

    h.controller.setGateFailing(true);

    await waitFor(() => {
      expect(gate).toHaveTextContent('Closed');
    });
    // The window of the graph was asked for once; everything after it came over the stream.
    expect(h.calls.map(c => c.path).sort()).toEqual(['/api/v1/public/events', '/api/v1/public/slots?window=10800']);
  });

  it('shows a closed gate with its reasons', async () => {
    const h = await createHarness({ mode: 'auth', loggedIn: false });
    h.controller.setGateFailing(true);
    renderWithApp(<OverviewTab onOpenTab={noTab} />, h);

    const gate = await screen.findByRole('region', { name: 'Network gate' });
    expect(gate).toHaveTextContent('Closed');
    expect(gate).toHaveTextContent('finality lag 5 epochs > 3');
    expect(gate).toHaveTextContent(/participation [\d.]+% < 90%/);
  });
});

describe('OverviewTab, logged in', () => {
  it('shows the budget, what is in progress, what is next and what is stuck', async () => {
    const h = await createHarness({ mode: 'auth', loggedIn: true });
    renderWithApp(<OverviewTab onOpenTab={noTab} />, h);

    const progress = await screen.findByRole('region', { name: 'In progress' });
    const lease = (await within(progress).findByText('lighthouse-geth-2')).closest('li');
    expect(lease).toHaveTextContent('Image roll');
    expect(within(lease as HTMLElement).getByRole('list', { name: 'Step 6 of 6: Ready check' })).toBeInTheDocument();
    expect(lease).toHaveTextContent(/node at head with peers, ready in (\d+m )?\d+s/);

    expect(screen.getByRole('region', { name: 'Outage budget' })).toHaveTextContent(
      /[\d.]+% of 10% validators offline/
    );
    expect(screen.getByRole('region', { name: 'Scheduler' })).toHaveTextContent('1 in progress · 3 up next · 8 stuck');

    // Up next holds only what waits and starts by itself, in queue order.
    const next = screen.getByRole('region', { name: 'Up next' });
    const hosts = within(next)
      .getAllByRole('listitem')
      .map(li => li.textContent);
    expect(hosts).toHaveLength(3);
    expect(hosts[0]).toMatch(
      /^1lighthouse-nethermind-1Image rollwaits: validators down: [\d.]+% now, [\d.]+% with this host, limit 10%$/
    );
    // A failed pull is tried again without anybody acting.
    expect(hosts).toContainEqual(
      expect.stringMatching(/lighthouse-geth-4Image rollwaits: waiting to pull its image again after a failed pull$/)
    );
    // A bootnode costs the budget nothing and waits for nothing: the queue does not hold it.
    expect(next).not.toHaveTextContent('bootnode-1');
    expect(next).not.toHaveTextContent('teku-besu-1');
    // What was off is drawn as blocks, each with a name of its own, not only a colour; no row per host.
    const graph = screen.getByRole('region', { name: 'Participation and outages' });
    expect(await within(graph).findByRole('button', { name: 'nimbus-nethermind-1: offline' })).toBeInTheDocument();
    expect(within(graph).getAllByRole('button', { name: /: image roll/ }).length).toBeGreaterThanOrEqual(3);

    const attention = screen.getByRole('region', { name: 'Needs attention' });
    expect(attention).toHaveTextContent('waits for approval');
    expect(attention).toHaveTextContent('4 hosts wait.');
    expect(attention).toHaveTextContent('is halted');
    expect(attention).toHaveTextContent('is paused after the canary');
    expect(attention).toHaveTextContent('prysm-geth-3 is silent');

    // The graph has a row per host: the one being updated, the one whose
    // update failed, and one without validators that was updated.
    const legend = screen.getByRole('list', { name: 'Legend' });
    expect(legend).toHaveTextContent('Image roll');
    expect(legend).toHaveTextContent('Offline');
    const chart = screen.getByRole('img', { name: /^Attestations: \d+ of \d+ included in .*; \d+ outage blocks$/ });
    // Two bands, whatever the number of hosts; a failed roll is a block of its own.
    expect(within(chart).getByText('Updates')).toBeInTheDocument();
    expect(within(chart).getByText('Offline')).toBeInTheDocument();
    expect(within(chart).getByRole('button', { name: 'nimbus-nethermind-1: image roll, failed' })).toBeInTheDocument();
    expect(within(chart).queryByText('bootnode-1')).not.toBeInTheDocument();
    expect(screen.getByText(/One column is 4 slots \(48s\).* 5 hosts were off in this window/)).toBeInTheDocument();

    expect(h.userCalls().every(c => c.authorization === 'Bearer mock-token')).toBe(true);
  });

  it('approves a waiting rollout from the attention list', async () => {
    const user = userEvent.setup();
    const h = await createHarness({ mode: 'auth', loggedIn: true });
    renderWithApp(<OverviewTab onOpenTab={noTab} />, h);

    const attention = await screen.findByRole('region', { name: 'Needs attention' });
    await user.click(await within(attention).findByRole('button', { name: 'Approve…' }));
    const dialog = screen.getByRole('dialog');
    expect(dialog).toHaveTextContent('Approve rollout: Reboot');
    await user.click(within(dialog).getByRole('button', PRIMARY));

    await vi.waitFor(() => {
      expect(h.calls.filter(c => c.method === 'POST')).toHaveLength(1);
    });
    expect(h.calls.find(c => c.method === 'POST')?.path).toBe('/api/v1/actions/resume');
    await vi.waitFor(() => {
      expect(screen.getByRole('region', { name: 'Needs attention' })).not.toHaveTextContent('waits for approval');
    });
  });

  it('says until when the deployment window holds the hosts, and arms it from the attention list', async () => {
    const user = userEvent.setup();
    const h = await createHarness({ mode: 'auth', loggedIn: true });
    h.controller.openDeployWindow();
    renderWithApp(<OverviewTab onOpenTab={noTab} />, h);

    const attention = await screen.findByRole('region', { name: 'Needs attention' });
    const row = (await within(attention).findByText(/^Initial deployment window until /)).closest('li');
    if (!row) throw new Error('no deployment window in the attention list');
    expect(row).toHaveTextContent('Nothing but Ansible deploys is granted');
    await user.click(within(row).getByRole('button', { name: 'Arm now…' }));

    const dialog = screen.getByRole('dialog');
    expect(dialog).toHaveTextContent('end the initial deployment window');
    await user.click(within(dialog).getByRole('button', PRIMARY));

    await vi.waitFor(() => {
      expect(h.calls.find(c => c.method === 'POST')?.path).toBe('/api/v1/actions/arm-deploy-window');
    });
    await vi.waitFor(() => {
      expect(screen.getByRole('region', { name: 'Needs attention' })).not.toHaveTextContent(
        'Initial deployment window'
      );
    });
  });

  it('approves an auto rollout that waits at the closed gate from the attention list', async () => {
    const user = userEvent.setup();
    const h = await createHarness({ mode: 'open' });
    h.controller.setGateFailing(true);
    renderWithApp(<OverviewTab onOpenTab={noTab} />, h);

    const attention = await screen.findByRole('region', { name: 'Needs attention' });
    const row = (await within(attention).findAllByText(/ waits at the closed gate$/))[0]?.closest('li');
    if (!row) throw new Error('no rollout waits at the closed gate');
    expect(row).toHaveTextContent('approved, it rolls one host at a time');
    await user.click(within(row).getByRole('button', { name: 'Approve…' }));

    const dialog = screen.getByRole('dialog');
    const notes = within(dialog).getByRole('list', { name: 'Current state' });
    expect(notes).toHaveTextContent(/Network gate closed: /);
    expect(notes).toHaveTextContent('one host at a time');
    await user.click(within(dialog).getByRole('button', PRIMARY));

    await vi.waitFor(() => {
      expect(h.calls.find(c => c.method === 'POST')?.path).toBe('/api/v1/actions/resume');
    });
  });

  it('lists a paused scheduler and a closed gate first', async () => {
    const h = await createHarness({ mode: 'open' });
    h.controller.setGateFailing(true);
    renderWithApp(<OverviewTab onOpenTab={noTab} />, h);

    const attention = await screen.findByRole('region', { name: 'Needs attention' });
    const first = (await within(attention).findAllByRole('listitem'))[0];
    expect(first).toHaveTextContent('The network gate is closed');

    // A host holds a lease, so the closed gate lets nobody pass: every host
    // that could be served waits for it. The host that waits to pull its
    // image again is the only one up next.
    expect(first).toHaveTextContent(/\d+ hosts? waits? for it to open/);
    const next = screen.getByRole('region', { name: 'Up next' });
    expect(
      within(next)
        .getAllByRole('listitem')
        .map(li => li.textContent)
    ).toEqual(['1lighthouse-geth-4Image rollwaits: waiting to pull its image again after a failed pull']);
  });

  it('speaks of hosts, not validators, on a fleet without validators', async () => {
    const h = await createHarness({ mode: 'open' });
    const empty = (gate: Gate): Gate => ({
      ...gate,
      ok: true,
      reasons: [],
      network: { ...gate.network, livenessKnown: true, tracked: 0, live: 0 },
    });

    // The mock's fleet has validators: rewrite what the page reads from its stream.
    rewrite.views = views => ({
      ...views,
      ...(views['public-network'] ? { 'public-network': empty(views['public-network']) } : {}),
      slots: { rows: [] },
      ...(views.plan
        ? {
            plan: {
              ...views.plan,
              gate: empty(views.plan.gate),
              budget: { totalWeight: 0, allowedWeight: 0, unavailableWeight: 0, leasedHosts: 1, maxLeasedHosts: 2 },
            },
          }
        : {}),
    });
    const slots = await h.api.slots(3 * 3600);
    vi.spyOn(h.api, 'slots').mockResolvedValue({
      ...slots,
      assigned: list(slots.assigned).map(() => 0),
      included: list(slots.included).map(() => 0),
    });
    renderWithApp(<OverviewTab onOpenTab={noTab} />, h);

    const budget = await screen.findByRole('region', { name: 'Outage budget' });
    expect(budget).toHaveTextContent('1 of 2 hosts down');
    expect(budget).toHaveTextContent('only the host limit applies');
    expect(screen.getByRole('region', { name: 'Participation' })).toHaveTextContent(
      'No host of this fleet has validators'
    );
    expect(await screen.findByText('No validators to watch on this fleet')).toBeInTheDocument();
  });
});

describe('OverviewTab, modules and host groups', () => {
  it('shows no gate, participation or slots without a network, and does not wait for the gate', async () => {
    const h = await createHarness({ mode: 'open' });
    h.controller.setGateFailing(true);
    renderWithApp(<OverviewTab onOpenTab={noTab} />, h, { network: false, teams: true });

    expect(await screen.findByRole('region', { name: 'Hosts' })).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'Updates pending' })).toBeInTheDocument();
    expect(await screen.findByRole('region', { name: 'Scheduler' })).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Network gate' })).not.toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Participation' })).not.toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Participation and outages' })).not.toBeInTheDocument();
    const attention = await screen.findByRole('region', { name: 'Needs attention' });
    expect(attention).not.toHaveTextContent(/network gate|closed gate/);
    expect(h.calls.some(c => c.path.includes('slots'))).toBe(false);
  });

  it('lists the host groups and names the budget tile after the default group', async () => {
    const h = await createHarness({ mode: 'open', fleet: 'groups' });
    renderWithApp(<OverviewTab onOpenTab={noTab} />, h);

    const card = await screen.findByRole('region', { name: 'Host groups' });
    const row = async (name: string) => (await within(card).findByText(name)).closest('tr') as HTMLElement;
    // The network-bound group with validators shows their budget too.
    expect(await row('mock-devnet-0')).toHaveTextContent(/\d \/ \d+ · [\d.]+% of [\d.]+% validators offline/);
    // Group, hosts, needs, busy, leased against the limit, state.
    expect(await row('sync-test-ci')).toHaveTextContent(/^sync-test-ci1\d1\d \/ 1/);
    expect(await row('benchmark-ci')).toHaveTextContent(/^benchmark-ci0000 \/ 0window closed/);
    expect(screen.getByRole('region', { name: 'Outage budget · mock-devnet-0' })).toBeInTheDocument();
  });

  it('shows no host groups and the plain budget tile on a devnet', async () => {
    const h = await createHarness({ mode: 'open' });
    renderWithApp(<OverviewTab onOpenTab={noTab} />, h);

    expect(await screen.findByRole('region', { name: 'Outage budget' })).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Host groups' })).not.toBeInTheDocument();
  });
});

describe('OverviewTab, what happened in a span of the graph', () => {
  it('opens a block: who was off, the lease and what the rollout moves the containers to', async () => {
    const user = userEvent.setup();
    const h = await createHarness({ mode: 'auth', loggedIn: true });
    const onOpenTab = vi.fn();
    renderWithApp(<OverviewTab onOpenTab={onOpenTab} />, h);

    const graph = await screen.findByRole('region', { name: 'Participation and outages' });
    await user.click(await within(graph).findByRole('button', { name: 'nimbus-nethermind-1: offline' }));

    let panel = screen.getByRole('complementary', { name: 'What happened: Offline · nimbus-nethermind-1' });
    expect(panel).toHaveTextContent('What was off, and why');
    expect(panel).toHaveTextContent('upgradoor was not working on it: no lease explains this span');

    // A roll: the panel names the rollout and the images it moves to.
    const rolls = within(graph).getAllByRole('button', { name: /: image roll/ });
    await user.click(rolls[rolls.length - 1] as HTMLElement);
    panel = screen.getByRole('complementary', { name: /^What happened: Image roll · / });
    expect(panel).toHaveTextContent(/Rollout|Lease/);
    expect(within(panel).getAllByText('Image roll').length).toBeGreaterThan(0);

    // From the panel to the host and to the rollouts.
    await user.click(within(panel).getByRole('button', { name: 'Rollouts →' }));
    // It opens the list that holds the lease of the span.
    expect(onOpenTab).toHaveBeenCalledWith('rollouts', expect.stringMatching(/^leases(\/recent)?$/));
    await user.click(
      within(panel).getAllByRole('button', { name: /^(?!Rollouts)[a-z]+-[a-z]+-\d+$/ })[0] as HTMLElement
    );
    expect(onOpenTab).toHaveBeenCalledWith('hosts');

    await user.click(within(panel).getByRole('button', { name: 'Close (Esc)' }));
    expect(screen.queryByRole('complementary')).not.toBeInTheDocument();
  });

  it('opens a column without a login with the public numbers only', async () => {
    const h = await createHarness({ mode: 'auth', loggedIn: false });
    renderWithApp(<OverviewTab onOpenTab={noTab} />, h);

    const chart = await screen.findByRole('img', { name: /^Attestations: / });
    fireEvent.click(chart, { clientX: 400, clientY: 40 });

    const panel = screen.getByRole('complementary', { name: /^What happened: Slots? \d+/ });
    expect(panel).toHaveTextContent('Participation');
    expect(panel).toHaveTextContent('Log in to see which hosts missed and what was being rolled on them.');
    expect(panel).not.toHaveTextContent('What was off, and why');
    expect(h.userCalls()).toEqual([]);
  });
});

describe('ImageSummary', () => {
  const head = '1df30b18d9ed35ee9d28ffd4648442c2204554ad';
  const built: PublicImage = {
    image: 'ethpandaops/geth:master',
    kind: 'execution',
    hostsOn: ['a'],
    hostsBehind: [],
    source: { repo: 'ethereum/go-ethereum', ref: 'master', commit: head, head },
  };

  it('says all is rolled when every followed image is on its head', () => {
    render(<ImageSummary images={[built]} />);
    expect(screen.getByText(/every image is on its branch head and rolled/)).toBeInTheDocument();
  });

  it('claims nothing while a branch head could not be read', () => {
    const unread: PublicImage = {
      image: 'consensys/teku:develop',
      kind: 'consensus',
      hostsOn: ['b'],
      hostsBehind: [],
      source: { repo: 'consensys/teku', ref: 'develop', error: '401 Unauthorized' },
    };
    render(<ImageSummary images={[built, unread]} />);
    expect(screen.queryByText(/every image is on its branch head/)).not.toBeInTheDocument();
  });

  it('claims nothing while the newest check of a head that was read before failed', () => {
    const stale: PublicImage = {
      ...built,
      source: { repo: 'ethereum/go-ethereum', ref: 'master', commit: head, head, error: 'upstream: 503' },
    };
    render(<ImageSummary images={[stale]} />);
    expect(screen.queryByText(/every image is on its branch head/)).not.toBeInTheDocument();
  });
});
