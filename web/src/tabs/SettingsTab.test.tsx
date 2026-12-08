import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';

import { ApiError } from '../api/client';
import { list } from '../api/types';
import { hasUnsavedWork } from '../hooks/useUnsavedWork';
import { createHarness, renderWithApp, PRIMARY } from '../test/harness';
import { SettingsTab } from './SettingsTab';

async function openSettings() {
  const h = await createHarness({ mode: 'auth', loggedIn: true });
  renderWithApp(<SettingsTab />, h);
  const form = await screen.findByRole('form', { name: 'Settings' });
  return { h, form, user: userEvent.setup() };
}

/** rowOf is the line of a setting: its control and the note below it. */
function rowOf(form: HTMLElement, label: string): HTMLElement {
  const row = within(form).getByLabelText(label).closest('[data-setting]');
  if (!(row instanceof HTMLElement)) throw new Error(`no row for ${label}`);
  return row;
}

const section = (name: string) => screen.getByRole('region', { name });
const policy = (form: HTMLElement, label: string) =>
  within(within(form).getByRole('group', { name: label })).getByRole('button', { pressed: true });

describe('SettingsTab', () => {
  it('shows the stored settings in sections, with the unit at the control', async () => {
    const { form, h } = await openSettings();

    expect(within(section('Budget')).getByLabelText('Max unavailable')).toHaveValue(10);
    expect(section('Budget')).toHaveTextContent('%');
    expect(within(section('Network gate')).getByLabelText('Min participation')).toHaveValue(90);
    expect(within(section('Network gate')).getByLabelText('Max finality lag')).toHaveValue(3);
    expect(rowOf(form, 'Max finality lag')).toHaveTextContent('epochs');
    expect(rowOf(form, 'Max finality lag')).toHaveTextContent('No new lease while finality lags more than this.');

    const readiness = section('Readiness after an operation');
    expect(within(readiness).getByLabelText('Ready attestations')).toHaveValue(2);
    expect(rowOf(form, 'Ready attestations')).toHaveTextContent('slots');
    expect(within(readiness).getByLabelText('Ready stable for')).toHaveValue('1m');
    expect(within(readiness).getByLabelText('Min peers')).toHaveValue(3);
    expect(within(section('Timeouts')).getByLabelText('Readiness timeout')).toHaveValue('30m');
    // Off by default; the fixture has it on at a quarter, which the line says.
    expect(within(readiness).getByLabelText('Ready peer share')).toHaveValue(0.25);
    expect(rowOf(form, 'Ready peer share')).toHaveTextContent('default 0');
    expect(rowOf(form, 'Ready peer share')).toHaveTextContent('× median');
    expect(rowOf(form, 'Ready attestations')).not.toHaveTextContent('default');

    expect(within(section('Timeouts')).getByLabelText('Lease TTL')).toHaveValue('30m');
    expect(within(section('Timeouts')).getByLabelText('Host stale after')).toHaveValue('2m');

    // A kind of rollout is a section: its policy in the header (for images above its matrix), its canary switch inside.
    const images = section('Image rollouts');
    expect(within(images).queryByRole('banner')).not.toHaveTextContent('Auto');
    expect(policy(form, 'Policy: images')).toHaveTextContent('Auto');
    expect(
      within(within(section('Reboots')).getByRole('banner')).getByRole('group', { name: 'Policy: reboots' })
    ).toBeInTheDocument();
    expect(policy(form, 'Policy: reboots')).toHaveTextContent('Manual');
    expect(within(images).getByRole('switch', { name: 'Pause after canary: images' })).toBeChecked();
    expect(
      within(section('Package upgrades')).getByRole('switch', { name: 'Pause after canary: packages' })
    ).not.toBeChecked();
    expect(within(section('Image rollouts')).getByLabelText('Lookup interval')).toHaveValue('5m');

    expect(within(section('Pause all')).getByLabelText('Global pause state')).toHaveTextContent('Running');
    expect(within(form).queryByRole('switch', { name: 'Global pause' })).not.toBeInTheDocument();

    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(within(form).getByRole('status')).toHaveTextContent('No unsaved changes.');
    expect(screen.queryByRole('list', { name: 'Changes to save' })).not.toBeInTheDocument();
    expect(h.calls.filter(c => c.method === 'PUT')).toEqual([]);
  });

  it('states the deployment window and arms it while it is open; its length is no setting', async () => {
    const h = await createHarness({ mode: 'auth', loggedIn: true, fleet: 'quiet' });
    renderWithApp(<SettingsTab />, h);
    const user = userEvent.setup();

    const card = await screen.findByRole('region', { name: 'Initial deployment window' });
    const state = within(card).getByLabelText('Deployment window state');
    expect(state).toHaveTextContent(/^Open until /);
    const form = await screen.findByRole('form', { name: 'Settings' });
    expect(within(form).queryByLabelText('Deployment window')).not.toBeInTheDocument();

    await user.click(within(card).getByRole('button', { name: 'Arm now…' }));
    const dialog = screen.getByRole('dialog');
    await user.click(within(dialog).getByRole('button', PRIMARY));

    await waitFor(() => {
      expect(state).toHaveTextContent(/^Armed /);
    });
    expect(within(card).queryByRole('button', { name: 'Arm now…' })).not.toBeInTheDocument();
    expect(h.calls.filter(c => c.method === 'POST').map(c => c.path)).toEqual(['/api/v1/actions/arm-deploy-window']);
  });

  it('has a column per kind a team runs, the other kinds below, each inheriting the image policy', async () => {
    const { h, user } = await openSettings();

    const matrix = within(section('Image rollouts')).getByRole('table', { name: 'Image policies per kind and team' });
    const columns = within(matrix)
      .getAllByRole('columnheader')
      .map(th => th.textContent);
    expect(columns).toEqual(['Team', 'el', 'cl', 'vc']);
    const alone = within(section('Image rollouts'))
      .getByRole('list', { name: 'Kinds without teams' })
      .querySelectorAll('li');
    expect([...alone].map(li => li.getAttribute('aria-label'))).toEqual(['Kind snooper-el', 'Kind other']);
    expect(list((await h.api.settings()).kinds)).toContain('snooper-el');

    // An inheriting cell names the value it follows, and its tooltip the chain.
    const cl = within(matrix).getByRole('combobox', { name: 'Image policy of the kind cl' });
    expect(cl).toHaveValue('inherit');
    expect(cl).toHaveDisplayValue('Inherit · auto');
    expect(cl).toHaveAttribute('title', 'inherits all images: auto');

    await user.selectOptions(cl, 'manual');
    await user.selectOptions(
      within(section('Image rollouts')).getByRole('combobox', { name: 'Image policy of the kind other' }),
      'auto'
    );
    const images = section('Image rollouts');
    expect(images).toHaveTextContent('Kind policieschangedreset to default');
    expect(within(images).getByRole('button', { name: 'Reset Kind policies to its default' })).toHaveAttribute(
      'title',
      'Default: every kind inherits'
    );
    expect(cl).toHaveAttribute('title', 'own value: manual');

    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(h.calls.filter(c => c.method === 'PUT')).toHaveLength(1);
    });
    expect(h.calls.find(c => c.method === 'PUT')?.body).toStrictEqual({
      policyKinds: { cl: 'manual', other: 'auto' },
    });
    // The answer of the save is the new stored state: nothing is changed any more.
    await waitFor(() => {
      expect(within(screen.getByRole('form', { name: 'Settings' })).getByRole('status')).toHaveTextContent(
        'No unsaved changes.'
      );
    });
    expect(
      within(screen.getByRole('form', { name: 'Settings' })).getByRole('combobox', {
        name: 'Image policy of the kind cl',
      })
    ).toHaveValue('manual');
  });

  it('has a row per team with a cell for each kind it runs, inheriting that kind or with its own', async () => {
    const { h, user } = await openSettings();

    const matrix = within(section('Image rollouts')).getByRole('table', { name: 'Image policies per kind and team' });
    const cell = (team: string, kind: string) =>
      within(matrix).getByRole('combobox', { name: `Image policy of the team ${team} for ${kind}` });

    // lighthouse runs cl and vc: one row, two cells, no el cell.
    const lighthouse = within(matrix).getByRole('row', { name: 'Team lighthouse' });
    expect(within(lighthouse).getAllByRole('combobox')).toHaveLength(2);
    expect(within(lighthouse).getByLabelText('lighthouse runs no el')).toBeInTheDocument();
    expect(cell('lighthouse', 'cl')).toHaveAttribute('title', 'inherits cl: auto');

    // The kind is manual: its teams that inherit follow it, the image policy stays auto.
    await user.selectOptions(within(matrix).getByRole('combobox', { name: 'Image policy of the kind cl' }), 'manual');
    expect(cell('lighthouse', 'cl')).toHaveDisplayValue('Inherit · manual');
    expect(cell('lighthouse', 'cl')).toHaveAttribute('title', 'inherits cl: manual');
    expect(cell('lighthouse', 'vc')).toHaveDisplayValue('Inherit · auto');

    // A team's own policy is for one kind.
    await user.selectOptions(cell('lighthouse', 'cl'), 'auto');
    expect(cell('lighthouse', 'cl')).toHaveValue('auto');
    expect(cell('lighthouse', 'vc')).toHaveValue('inherit');

    // besu has its own el policy in the fixture: back to inherit removes it.
    expect(cell('besu', 'el')).toHaveValue('manual');
    await user.selectOptions(cell('besu', 'el'), 'inherit');

    await user.click(screen.getByRole('button', { name: 'Save 2 changes' }));
    await waitFor(() => {
      expect(h.calls.filter(c => c.method === 'PUT')).toHaveLength(1);
    });
    expect(h.calls.find(c => c.method === 'PUT')?.body).toStrictEqual({
      policyKinds: { cl: 'manual' },
      policyClients: { cl: { lighthouse: 'auto' } },
    });
  });

  it('makes a kind a column once a team has a policy for it', async () => {
    const h = await createHarness({ mode: 'auth', loggedIn: true });
    await h.api.putSettings({ policyClients: { 'snooper-el': { tools: 'manual' } } });
    renderWithApp(<SettingsTab />, h);
    await screen.findByRole('form', { name: 'Settings' });

    const matrix = within(section('Image rollouts')).getByRole('table', { name: 'Image policies per kind and team' });
    expect(
      within(matrix)
        .getAllByRole('columnheader')
        .map(th => th.textContent)
    ).toEqual(['Team', 'el', 'cl', 'vc', 'snooper-el']);
    expect(within(matrix).getByRole('combobox', { name: 'Image policy of the team tools for snooper-el' })).toHaveValue(
      'manual'
    );
    expect(within(section('Image rollouts')).getByRole('listitem', { name: 'Kind other' })).toBeInTheDocument();
  });

  it('pauses everything with the pause action, apart from the form', async () => {
    const { form, h, user } = await openSettings();

    const pause = section('Pause all');
    await user.click(within(pause).getByRole('button', { name: 'Pause all…' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', PRIMARY));

    await waitFor(() => {
      expect(within(pause).getByLabelText('Global pause state')).toHaveTextContent('Paused');
    });
    expect(within(pause).getByRole('button', { name: 'Resume all…' })).toBeInTheDocument();
    expect(h.calls.filter(c => c.method === 'POST').map(c => c.path)).toEqual(['/api/v1/actions/pause']);
    expect(within(form).getByText('No unsaved changes.')).toBeInTheDocument();
    expect(h.calls.filter(c => c.method === 'PUT')).toEqual([]);
  });

  it('keeps the long description behind the info icon', async () => {
    const { form, user } = await openSettings();

    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();

    // A click (or a tap) opens it; it says what the setting does, its range and its default.
    const info = within(form).getByRole('button', { name: 'About Max finality lag' });
    await user.click(info);
    const tip = screen.getByRole('tooltip');
    expect(tip).toHaveTextContent('No new lease while finality lags more than this many epochs.');
    expect(tip).toHaveTextContent('Valid: at least 2');
    expect(tip).toHaveTextContent('Default: 3 epochs');
    expect(info).toHaveAttribute('aria-expanded', 'true');

    await user.keyboard('{Escape}');
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();

    // Keyboard focus opens it too.
    act(() => {
      within(form).getByRole('button', { name: 'About Lease TTL' }).focus();
    });
    expect(screen.getByRole('tooltip')).toHaveTextContent('Time an agent has to start a granted lease');
  });

  it('saves only what changed, and says what will change before it does', async () => {
    const { form, h, user } = await openSettings();

    const maxUnavailable = within(form).getByLabelText('Max unavailable');
    await user.clear(maxUnavailable);
    await user.type(maxUnavailable, '12.5');
    const ttl = within(form).getByLabelText('Lease TTL');
    await user.clear(ttl);
    await user.type(ttl, '45m');
    await user.click(
      within(within(form).getByRole('group', { name: 'Policy: packages' })).getByRole('button', { name: 'Manual' })
    );
    expect(within(rowOf(form, 'Max unavailable')).getByText('changed')).toBeInTheDocument();
    expect(within(rowOf(form, 'Ready attestations')).queryByText('changed')).not.toBeInTheDocument();
    expect(within(form).getByRole('status')).toHaveTextContent('3 unsaved changes');

    const changes = within(screen.getByRole('list', { name: 'Changes to save' }))
      .getAllByRole('listitem')
      .map(li => li.textContent);
    expect(changes).toEqual(['Policy: packages auto → manual', 'Max unavailable 10 % → 12.5 %', 'Lease TTL 30m → 45m']);

    await user.click(screen.getByRole('button', { name: 'Save 3 changes' }));

    await waitFor(() => {
      expect(h.calls.filter(c => c.method === 'PUT')).toHaveLength(1);
    });
    const put = h.calls.find(c => c.method === 'PUT');
    expect(put?.path).toBe('/api/v1/settings');
    expect(put?.authorization).toBe('Bearer mock-token');
    expect(put?.body).toStrictEqual({
      maxUnavailablePercent: 12.5,
      leaseTtl: '45m',
      policyPackages: 'manual',
    });

    // The form now shows the stored answer and is clean again.
    await waitFor(() => {
      expect(within(screen.getByRole('form', { name: 'Settings' })).getByRole('status')).toHaveTextContent(
        'No unsaved changes.'
      );
    });
    const saved = screen.getByRole('form', { name: 'Settings' });
    expect(within(saved).getByLabelText('Max unavailable')).toHaveValue(12.5);
    expect(within(saved).getByLabelText('Lease TTL')).toHaveValue('45m');
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();

    // The controller stored it, kept what was not named, and audited the change.
    expect((await h.api.settings()).settings).toMatchObject({
      maxUnavailablePercent: 12.5,
      leaseTtl: '45m',
      readyPeerShare: 0.25,
    });
    const audit = await h.api.audit({ action: 'settings.' });
    expect(audit.entries?.[0]?.detail).toMatchObject({
      before: { maxUnavailablePercent: 10 },
      after: { maxUnavailablePercent: 12.5 },
    });

    // A value that differs from its default says so and can be reset to it.
    expect(rowOf(saved, 'Max unavailable')).toHaveTextContent('default 10');
    await user.click(within(saved).getByRole('button', { name: 'Reset Max unavailable to its default' }));
    expect(within(saved).getByLabelText('Max unavailable')).toHaveValue(10);
    expect(within(saved).getByRole('status')).toHaveTextContent('1 unsaved change.');
  });

  it('validates fields and blocks saving', async () => {
    const { form, h, user } = await openSettings();

    const cases: [string, string, string][] = [
      ['Max unavailable', '150', 'must be between 0 and 100'],
      ['Max finality lag', '1', 'must be at least 2'],
      ['Ready attestations', '1.5', 'must be a whole number'],
      ['Ready attestations', '0', 'must be at least 1'],
      ['Ready attestations', '33', 'must be at most 32'],
      ['Ready stable for', '31m', 'must be at most 30m'],
      ['Min peers', '0', 'must be at least 1'],
      ['Ready peer share', '1.5', 'must be between 0 and 1'],
      ['Lease TTL', '30', 'must be a duration like 30m, 90s or 1h30m'],
      ['Host stale after', '10s', 'must be at least 30s'],
      ['Readiness timeout', '30s', 'must be at least 1m'],
    ];

    for (const [label, value, message] of cases) {
      const input = within(form).getByLabelText(label);
      await user.clear(input);
      await user.type(input, value);
      expect(within(rowOf(form, label)).getByRole('alert')).toHaveTextContent(message);
      expect(input).toHaveAttribute('aria-invalid', 'true');
    }

    // The controls state their range themselves.
    expect(within(form).getByLabelText('Max unavailable')).toHaveAttribute('max', '100');
    expect(within(form).getByLabelText('Max finality lag')).toHaveAttribute('min', '2');

    // An empty number is not a number.
    await user.clear(within(form).getByLabelText('Min participation'));
    expect(within(rowOf(form, 'Min participation')).getByRole('alert')).toHaveTextContent('must be a number');

    expect(screen.getByRole('button', { name: /^Save/ })).toBeDisabled();
    expect(within(form).getByRole('status')).toHaveTextContent('Fix the marked fields to save.');
    // A reload of the page would lose the edits.
    expect(hasUnsavedWork()).toBe(true);

    await user.click(screen.getByRole('button', { name: 'Discard changes' }));
    expect(within(form).getByLabelText('Max unavailable')).toHaveValue(10);
    expect(hasUnsavedWork()).toBe(false);
    expect(within(form).queryByRole('alert')).not.toBeInTheDocument();
    expect(h.calls.filter(c => c.method === 'PUT')).toEqual([]);
  });

  it('treats an equivalent duration as unchanged', async () => {
    const { form, user } = await openSettings();

    const ttl = within(form).getByLabelText('Lease TTL');
    await user.clear(ttl);
    await user.type(ttl, '1800s');

    expect(within(form).getByRole('status')).toHaveTextContent('No unsaved changes.');
  });

  it('shows what the controller says about a field at that field', async () => {
    const { form, h, user } = await openSettings();

    const input = within(form).getByLabelText('Min peers');
    await user.clear(input);
    await user.type(input, '7');
    vi.spyOn(h.api, 'putSettings').mockRejectedValue(new ApiError(400, 'minPeers must be at most 5 on this fleet'));

    await user.click(screen.getByRole('button', { name: 'Save' }));

    expect(await within(rowOf(form, 'Min peers')).findByRole('alert')).toHaveTextContent(
      'minPeers must be at most 5 on this fleet'
    );
    expect(input).toHaveAttribute('aria-invalid', 'true');
    expect(within(rowOf(form, 'Ready attestations')).queryByRole('alert')).not.toBeInTheDocument();

    // It was about the value that was sent: another value clears it.
    await user.clear(input);
    await user.type(input, '5');
    expect(within(rowOf(form, 'Min peers')).queryByRole('alert')).not.toBeInTheDocument();
  });

  it('shows a failed save and keeps the edit', async () => {
    const { form, h, user } = await openSettings();

    const input = within(form).getByLabelText('Ready attestations');
    await user.clear(input);
    await user.type(input, '3');

    // The token is no longer accepted when the save is sent: the controller answers 401.
    h.auth.getToken = () => Promise.resolve('stale-token');

    await user.click(screen.getByRole('button', { name: 'Save' }));

    const alerts = await screen.findAllByRole('alert');
    expect(alerts.some(a => /Could not save the settings: .*HTTP 401/.test(a.textContent))).toBe(true);
    expect(within(form).getByLabelText('Ready attestations')).toHaveValue(3);
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled();
  });

  it('hides what a module the controller does not run is about', async () => {
    const h = await createHarness({ mode: 'auth', loggedIn: true, fleet: 'groups' });
    renderWithApp(<SettingsTab />, h, { network: false, teams: false });
    const form = await screen.findByRole('form', { name: 'Settings' });

    expect(within(form).queryByRole('region', { name: 'Network gate' })).not.toBeInTheDocument();
    expect(within(form).queryByLabelText('Max unavailable')).not.toBeInTheDocument();
    expect(within(form).queryByLabelText('Min peers')).not.toBeInTheDocument();
    expect(within(form).queryByLabelText('Ready attestations')).not.toBeInTheDocument();
    expect(within(form).getByLabelText('Max hosts at once')).toBeInTheDocument();
    // Without teams every kind is a row of its own, and the Clients tab is not mentioned.
    const images = within(form).getByRole('region', { name: 'Image rollouts' });
    expect(within(images).queryByRole('table')).not.toBeInTheDocument();
    expect(within(images).getByRole('combobox', { name: 'Image policy of the kind el' })).toBeInTheDocument();
    expect(images).not.toHaveTextContent('Clients tab');

    const group = await screen.findByRole('form', { name: 'Settings of the group benchmark-ci' });
    expect(within(group).queryByLabelText(/^Max unavailable/)).not.toBeInTheDocument();
    expect(within(group).queryByLabelText(/^Min peers/)).not.toBeInTheDocument();
    expect(within(group).getByLabelText('Max hosts at once: inherit or own')).toBeInTheDocument();
  });

  describe('host groups', () => {
    async function openGroup(name: string) {
      const h = await createHarness({ mode: 'auth', loggedIn: true, fleet: 'groups' });
      renderWithApp(<SettingsTab />, h);
      const user = userEvent.setup();
      const area = await screen.findByRole('region', { name: 'Host groups' });
      await user.selectOptions(await within(area).findByRole('combobox', { name: 'Group' }), name);
      const form = await within(area).findByRole('form', { name: `Settings of the group ${name}` });
      return { h, user, area, form };
    }
    const puts = (h: Awaited<ReturnType<typeof openGroup>>['h']) => h.calls.filter(c => c.method === 'PUT');

    it('lists the named groups, with and without hosts, and not the default one', async () => {
      const { area } = await openGroup('sync-test-ci');
      const options = within(within(area).getByRole('combobox', { name: 'Group' })).getAllByRole('option');
      expect(options.map(o => o.textContent)).toEqual(['benchmark-ci', 'sync-test-ci']);
    });

    it('shows each setting as its own or inherited, with the value it inherits', async () => {
      const { form, user } = await openGroup('sync-test-ci');

      // Policy and switch: inherit is a choice next to the own values.
      const images = within(form).getByRole('combobox', { name: 'Policy: images' });
      expect(images).toHaveValue('auto');
      expect(images).toHaveAttribute('title', 'own value: auto');
      const packages = within(form).getByRole('combobox', { name: 'Policy: packages' });
      expect(packages).toHaveValue('inherit');
      expect(packages).toHaveDisplayValue('Inherit · auto');
      expect(packages.className).toContain('border-dashed');
      expect(within(form).getByRole('combobox', { name: 'Canary' })).toHaveDisplayValue('Off');
      expect(within(form).getByRole('combobox', { name: 'Pause group' })).toHaveDisplayValue('Inherit · off');

      // A number: its own value in its input; an inherited one names the value, and own starts from it.
      expect(within(form).getByLabelText('Max hosts at once')).toHaveValue(50);
      const independent = within(form).getByRole('combobox', { name: 'Max independent: inherit or own' });
      expect(independent).toHaveDisplayValue(/^Inherit · \d+(\.\d+)? %$/);
      expect(within(form).queryByLabelText('Max independent')).not.toBeInTheDocument();
      await user.selectOptions(independent, 'own');
      expect(independent).not.toHaveClass('border-dashed');
      expect(within(form).getByLabelText('Max independent')).toBeInTheDocument();
      await user.selectOptions(independent, 'inherit');
      expect(within(form).queryByLabelText('Max independent')).not.toBeInTheDocument();

      // A duration.
      const stable = within(form).getByRole('combobox', { name: 'Ready stable for: inherit or own' });
      expect(stable).toHaveDisplayValue('Inherit · 1m');
      await user.selectOptions(stable, 'own');
      expect(within(form).getByLabelText('Ready stable for')).toHaveValue('1m');

      // The grant window: its editor while it is its own.
      const window = within(form).getByRole('combobox', { name: 'Grant window: inherit or own' });
      expect(window).toHaveDisplayValue('Inherit · always open');
      expect(within(form).queryByRole('button', { name: 'Add span' })).not.toBeInTheDocument();
      await user.selectOptions(window, 'own');
      await user.click(within(form).getByRole('button', { name: 'Add span' }));
      expect(within(form).getByRole('listitem', { name: 'Span 1' })).toBeInTheDocument();

      // The action policies: each action inherits the global policy, or has its own.
      const actions = within(form).getByRole('group', { name: 'Action policies' });
      const prune = await within(actions).findByRole('combobox', { name: 'Policy of the action docker-prune' });
      expect(prune).toHaveDisplayValue('Inherit · manual');
      await user.selectOptions(prune, 'auto');
      expect(prune).toHaveValue('auto');
    });

    it('saves only what changed, null for a setting given back to the global value', async () => {
      const { form, h, user } = await openGroup('sync-test-ci');

      await user.selectOptions(
        within(form).getByRole('combobox', { name: 'Max hosts at once: inherit or own' }),
        'inherit'
      );
      await user.selectOptions(within(form).getByRole('combobox', { name: 'Policy: packages' }), 'manual');
      await user.selectOptions(within(form).getByRole('combobox', { name: 'Canary' }), 'inherit');
      const changes = within(form)
        .getAllByRole('listitem')
        .filter(li => li.closest('ul')?.getAttribute('aria-label') === 'Changes to save')
        .map(li => li.textContent);
      expect(changes).toEqual([
        'Policy: packages inherit · auto → manual',
        'Max hosts at once 50 % → inherit · 10 %',
        'Canary off → inherit · on',
      ]);

      await user.click(within(form).getByRole('button', { name: 'Save 3 changes' }));
      await waitFor(() => {
        expect(puts(h)).toHaveLength(1);
      });
      expect(puts(h)[0]?.path).toBe('/api/v1/host-groups/sync-test-ci/settings');
      expect(puts(h)[0]?.body).toStrictEqual({ policyPackages: 'manual', maxLeasedPercent: null, canary: null });
      expect(h.controller.data.hostGroupLayers['sync-test-ci']).toStrictEqual({
        policyImage: 'auto',
        policyPackages: 'manual',
      });

      // The answer is the new stored state.
      const saved = await screen.findByRole('form', { name: 'Settings of the group sync-test-ci' });
      await waitFor(() => {
        expect(within(saved).getByRole('status')).toHaveTextContent('No unsaved changes.');
      });
      expect(within(saved).getByRole('combobox', { name: 'Policy: packages' })).toHaveValue('manual');
    });

    it('checks a layer against the global settings it inherits', async () => {
      const { form, user } = await openGroup('sync-test-ci');

      await user.selectOptions(within(form).getByRole('combobox', { name: 'Ready stable for: inherit or own' }), 'own');
      const stable = within(form).getByLabelText('Ready stable for');
      await user.clear(stable);
      await user.type(stable, '20m');
      expect(within(rowOf(form, 'Ready stable for')).getByRole('alert')).toHaveTextContent(
        'must be at most Baseline grace (15m)'
      );
      expect(within(form).getByRole('button', { name: 'Save' })).toBeDisabled();
    });

    it('shows what the controller says about a field at that field', async () => {
      const { form, h, user } = await openGroup('sync-test-ci');

      await user.selectOptions(within(form).getByRole('combobox', { name: 'Min peers: inherit or own' }), 'own');
      vi.spyOn(h.api, 'putHostGroupSettings').mockRejectedValue(
        new ApiError(400, 'scheduler: invalid action: minPeers must be at most 5 on this fleet')
      );
      await user.click(within(form).getByRole('button', { name: 'Save' }));

      expect(await within(rowOf(form, 'Min peers')).findByRole('alert')).toHaveTextContent(
        'minPeers must be at most 5 on this fleet'
      );
    });

    it('adds a group without hosts by a valid name, stored with its first save', async () => {
      const { area, h, user } = await openGroup('benchmark-ci');

      const input = within(area).getByLabelText('New group');
      await user.type(input, '-bad');
      expect(within(area).getByRole('alert')).toHaveTextContent('The name must start with a letter or digit');
      expect(within(area).getByRole('button', { name: 'Add group' })).toBeDisabled();
      await user.clear(input);
      await user.type(input, 'sync-test-ci');
      expect(within(area).getByRole('alert')).toHaveTextContent('The name is a group already.');

      await user.clear(input);
      await user.type(input, 'snapshotter');
      await user.click(within(area).getByRole('button', { name: 'Add group' }));
      expect(within(area).getByRole('combobox', { name: 'Group' })).toHaveValue('snapshotter');
      const form = within(area).getByRole('form', { name: 'Settings of the group snapshotter' });
      expect(within(form).getByRole('combobox', { name: 'Pause group' })).toHaveValue('inherit');

      await user.selectOptions(within(form).getByRole('combobox', { name: 'Pause group' }), 'true');
      await user.click(within(form).getByRole('button', { name: 'Save' }));
      await waitFor(() => {
        expect(puts(h)).toHaveLength(1);
      });
      expect(puts(h)[0]).toMatchObject({
        path: '/api/v1/host-groups/snapshotter/settings',
        body: { paused: true },
      });
      expect(h.controller.data.hostGroupLayers.snapshotter).toStrictEqual({ paused: true });
    });
  });
});
