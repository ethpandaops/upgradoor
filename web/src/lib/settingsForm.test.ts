import { describe, expect, it } from 'vitest';

import { defaultSettings } from '../mock/fixture';
import type { SettingsBody } from '../api/types';
import golden from '../api/wire.golden.json';
import {
  FIELDS,
  LAYER_FIELDS,
  changedSettings,
  dirtyKeys,
  errorField,
  fieldSpec,
  fromForm,
  groupNameProblem,
  kindPolicy,
  kindRows,
  teamRows,
  sameValue,
  toForm,
  toLayerForm,
  validateField,
  validateForm,
  valueText,
  type FieldSpec,
} from './settingsForm';

const share = FIELDS.find(f => f.key === 'readyPeerShare') as FieldSpec;

describe('the ready peer share field', () => {
  it('takes a share the way people type it', () => {
    for (const text of ['0', '0.25', '.5', '0.', '1', ' 0.4 ']) {
      expect(validateField(share, text), text).toBeNull();
    }

    for (const text of ['', '.', '1.5', '-0.1', 'half', '0,5', '1e-1']) {
      expect(validateField(share, text), text).not.toBeNull();
    }
  });

  it('sends .5 as the number 0.5 and sees it as the same value', () => {
    const form = { ...toForm(defaultSettings()), readyPeerShare: '.5' };

    expect(fromForm(form).readyPeerShare).toBe(0.5);
    expect(sameValue(share, '.5', '0.5')).toBe(true);
  });

  it('is off by default', () => {
    expect(defaultSettings().readyPeerShare).toBe(0);
    expect(toForm(defaultSettings()).readyPeerShare).toBe('0');
  });
});

describe('the readiness fields', () => {
  const attestations = fieldSpec('readyAttestations');
  const stable = fieldSpec('readyStableFor');

  it('take 1 to 32 slots and 0 to 30m', () => {
    for (const text of ['1', '2', '32']) expect(validateField(attestations, text), text).toBeNull();
    for (const text of ['0', '33', '1.5']) expect(validateField(attestations, text), text).not.toBeNull();

    for (const text of ['0', '0s', '90s', '30m']) expect(validateField(stable, text), text).toBeNull();
    for (const text of ['30m1s', '1h', 'soon']) expect(validateField(stable, text), text).not.toBeNull();
  });

  it('send 0 as a Go duration', () => {
    const form = { ...toForm(defaultSettings()), readyStableFor: '0' };
    expect(fromForm(form).readyStableFor).toBe('0s');
  });
});

describe('the baseline grace and the pull limit', () => {
  it('take a grace between ready stable for and the readiness timeout', () => {
    const form = toForm(defaultSettings());
    expect(form.baselineGrace).toBe('15m');
    expect(validateForm(form).baselineGrace).toBeUndefined();

    expect(validateForm({ ...form, baselineGrace: '45m' }).baselineGrace).toBe(
      'must be between Ready stable for and Readiness timeout'
    );
    expect(validateForm({ ...form, baselineGrace: '30s' }).baselineGrace).toBe(
      'must be between Ready stable for and Readiness timeout'
    );
    expect(validateForm({ ...form, baselineGrace: 'soon' }).baselineGrace).toBe(
      'must be a duration like 30m, 90s or 1h30m'
    );
    expect(fromForm({ ...form, baselineGrace: '20m' }).baselineGrace).toBe('20m');
  });

  it('take 0 to 10000 pulls at once, 0 for no bound', () => {
    const pulls = fieldSpec('maxConcurrentPulls');
    for (const text of ['0', '10', '10000']) expect(validateField(pulls, text), text).toBeNull();
    for (const text of ['-1', '10001', '2.5', '']) expect(validateField(pulls, text), text).not.toBeNull();
    expect(fromForm({ ...toForm(defaultSettings()), maxConcurrentPulls: '0' }).maxConcurrentPulls).toBe(0);
  });

  it('find the setting a message names first', () => {
    expect(errorField('baselineGrace must be between readyStableFor and readinessTimeout')).toBe('baselineGrace');
  });
});

describe('the settings form', () => {
  it('find the setting a message of the controller is about', () => {
    expect(errorField('minPeers must be at least 1')).toBe('minPeers');
    expect(errorField('leaseTTL must be at least 1m')).toBe('leaseTtl');
    expect(errorField('pauseAfterCanaryImage must be a boolean')).toBe('pauseAfterCanaryImage');
    expect(errorField('a valid bearer token is required')).toBeUndefined();
  });

  it('send only the settings that changed', () => {
    const stored = (golden.rest.settings as unknown as SettingsBody).settings;
    const form = { ...toForm(stored), minPeers: '5', leaseTtl: '1800s' };

    expect(changedSettings(form, toForm(stored))).toEqual({ minPeers: 5 });
  });
});

describe('the policy per kind', () => {
  const kinds = fieldSpec('policyKinds');

  it('offers the kinds of the fleet, those with a policy, and other last', () => {
    expect(kindRows(['el', 'cl', 'snooper'], { blobber: 'manual', other: 'auto' }, { cl: 'manual' })).toEqual([
      'el',
      'cl',
      'snooper',
      'blobber',
      'other',
    ]);
    expect(kindRows([])).toEqual(['other']);
  });

  it('sends the whole map when it changed, and sees another order as the same', () => {
    const stored = { ...defaultSettings(), policyKinds: { cl: 'manual' as const, other: 'auto' as const } };
    const form = { ...toForm(stored), policyKinds: '{"other":"auto","cl":"manual","vc":"manual"}' };

    expect(changedSettings(form, toForm(stored))).toEqual({
      policyKinds: { cl: 'manual', other: 'auto', vc: 'manual' },
    });
    expect(sameValue(kinds, '{"other":"auto","cl":"manual"}', toForm(stored).policyKinds)).toBe(true);
  });

  it('says what is set, and refuses what is no kind to policy', () => {
    expect(valueText(kinds, '{}')).toBe('every kind inherits');
    expect(valueText(kinds, '{"cl":"manual","other":"auto"}')).toBe('cl manual, other auto');
    expect(validateField(kinds, '{"none":"manual"}')).toBe('none is not a kind');
    expect(validateField(kinds, '{"cl":"sometimes"}')).toBe('must be an object of kind to auto or manual');
    expect(validateField(kinds, '{"cl":"manual"}')).toBeNull();
  });
});

describe('the policy per team', () => {
  const teams = fieldSpec('policyClients');

  it('lists the teams of each kind, and those with a policy under it', () => {
    const rows = teamRows(
      [
        { name: 'lighthouse', kinds: ['cl', 'vc', 'cl'] },
        { name: 'geth', kinds: ['el'] },
        { name: 'exporter', kinds: [''] },
      ],
      { cl: { gone: 'manual' }, el: { geth: 'auto' } }
    );
    expect(Object.fromEntries(rows)).toEqual({
      cl: ['gone', 'lighthouse'],
      vc: ['lighthouse'],
      el: ['geth'],
      other: ['exporter'],
    });
  });

  it('inherits the kind, which inherits the image policy', () => {
    const form = { ...toForm(defaultSettings()), policyImage: 'manual', policyKinds: '{"cl":"auto"}' };
    expect(kindPolicy(form, 'cl')).toBe('auto');
    expect(kindPolicy(form, 'el')).toBe('manual');
  });

  it('is sent as a whole map and says what is set', () => {
    const stored = defaultSettings();
    const form = { ...toForm(stored), policyClients: '{"vc":{},"cl":{"teku":"auto","lighthouse":"manual"}}' };
    expect(changedSettings(form, toForm(stored))).toEqual({
      policyClients: { cl: { lighthouse: 'manual', teku: 'auto' } },
    });
    expect(sameValue(teams, '{"el":{}}', '{}')).toBe(true);
    expect(valueText(teams, '{}')).toBe('every team inherits');
    expect(valueText(teams, form.policyClients)).toBe('lighthouse cl manual, teku cl auto');
    expect(validateField(teams, '{"el":{"geth":"later"}}')).toBe(
      'must be an object of kind to an object of team to auto or manual'
    );
    expect(validateField(teams, '{"geth":"manual"}')).not.toBeNull();
  });
});

describe('the grant window', () => {
  const window = fieldSpec('grantWindow');
  const span = (days: string, start: string, duration: string) =>
    `{"spans":[{"days":${JSON.stringify(days.split(' '))},"start":"${start}","duration":"${duration}"}]}`;

  it('is always open by default and says when it opens', () => {
    expect(toForm(defaultSettings()).grantWindow).toBe('{}');
    expect(valueText(window, '{}')).toBe('always open');
    expect(valueText(window, span('mon wed', '02:00', '4h'))).toBe('mon wed 02:00 UTC for 4h');
  });

  it('takes spans as fleet.GrantWindow.Validate does', () => {
    expect(validateField(window, span('mon', '23:45', '24h'))).toBeNull();
    expect(validateField(window, '{"spans":[{"days":[],"start":"02:00","duration":"1h"}]}')).toBe(
      'span 1 needs at least one day'
    );
    expect(validateField(window, span('mon mon', '02:00', '1h'))).toMatch(/^span 1 lists a day/);
    expect(validateField(window, span('mon', '2:00', '1h'))).toBe('span 1 start must be HH:MM, like 02:30');
    expect(validateField(window, span('mon', '24:00', '1h'))).not.toBeNull();
    expect(validateField(window, span('mon', '02:00', '10m'))).toBe('span 1 duration must be between 15m and 24h');
    expect(validateField(window, '[]')).toBe('must be an object with a list of spans');
  });

  it('is sent as a whole with the days in week order, and sees the stored form as the same', () => {
    const stored = {
      ...defaultSettings(),
      grantWindow: { spans: [{ days: ['mon' as const], start: '02:00', duration: '4h0m0s' }] },
    };
    expect(toForm(stored).grantWindow).toBe(span('mon', '02:00', '4h'));
    expect(sameValue(window, span('mon', '02:00', '240m'), toForm(stored).grantWindow)).toBe(true);

    const form = { ...toForm(stored), grantWindow: span('fri mon', '02:00', '4h') };
    expect(changedSettings(form, toForm(stored))).toEqual({
      grantWindow: { spans: [{ days: ['mon', 'fri'], start: '02:00', duration: '4h' }] },
    });
    expect(changedSettings({ ...form, grantWindow: '{}' }, toForm(stored))).toEqual({ grantWindow: {} });
  });

  it('finds a controller message about it', () => {
    expect(errorField('grantWindow: start "2:00" is not HH:MM')).toBe('grantWindow');
  });
});

describe('a host group layer', () => {
  const base = toForm(defaultSettings());

  it('holds only what the group sets', () => {
    expect(toLayerForm({ maxLeasedPercent: 50, canary: false, readyStableFor: '2m0s' })).toEqual({
      maxLeasedPercent: '50',
      canary: 'false',
      readyStableFor: '2m',
    });
  });

  it('checks what it holds, and baselineGrace of the base against it', () => {
    expect(validateForm({ minPeers: '0' }, base)).toEqual({ minPeers: 'must be at least 1' });
    // The base's own values are not the layer's problem.
    expect(validateForm({}, { ...base, minPeers: '0' })).toEqual({});
    expect(validateForm({ readyStableFor: '20m' }, base)).toEqual({
      readyStableFor: 'must be at most Baseline grace (15m)',
    });
    expect(validateForm({ readinessTimeout: '10m' }, base)).toEqual({
      readinessTimeout: 'must be at least Baseline grace (15m)',
    });
  });

  it('sends what changed, null for a setting it no longer holds', () => {
    const stored = { maxLeasedPercent: '50', canary: 'false', actionPolicies: '{"prune":"auto"}' };
    const form = { canary: 'false', policyReboot: 'auto', actionPolicies: '{"prune":"auto","fsck":"manual"}' };

    expect(dirtyKeys(form, stored, true)).toEqual(['policyReboot', 'actionPolicies', 'maxLeasedPercent']);
    expect(changedSettings(form, stored, base)).toEqual({
      policyReboot: 'auto',
      actionPolicies: { fsck: 'manual', prune: 'auto' },
      maxLeasedPercent: null,
    });
    // In a layer an action's manual is its own: it overrides an auto of the base.
    expect(valueText(fieldSpec('actionPolicies'), form.actionPolicies, true)).toBe('fsck manual, prune auto');
  });

  it('maps a controller message to a setting of the layer', () => {
    expect(errorField('baselineGrace must be between readyStableFor and readinessTimeout', LAYER_FIELDS)).toBe(
      'readyStableFor'
    );
  });

  it('takes a group name as the controller does', () => {
    expect(groupNameProblem('sync-test-ci', [])).toBeNull();
    expect(groupNameProblem('a.b_c', [])).toBeNull();
    expect(groupNameProblem('-a', [])).toMatch(/^must start/);
    expect(groupNameProblem('a b', [])).toMatch(/^must start/);
    expect(groupNameProblem('x'.repeat(254), [])).toMatch(/^must start/);
    expect(groupNameProblem('ci', ['ci'])).toBe('is a group already');
  });
});
