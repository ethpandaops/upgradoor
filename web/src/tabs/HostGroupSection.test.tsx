import { describe, expect, it } from 'vitest';

import type { HostGroupRow } from '../api/types';
import { groupFacts } from './HostGroupSection';

const NOW = Date.parse('2026-12-05T10:00:00Z');

function group(patch: Partial<HostGroupRow> = {}): HostGroupRow {
  return {
    name: 'ci',
    hosts: 2,
    budget: { totalWeight: 0, allowedWeight: 0, unavailableWeight: 0, leasedHosts: 0, maxLeasedHosts: 1 },
    paused: false,
    network: false,
    windowOpen: true,
    settings: { policyImage: 'manual' },
    effective: {
      policyImage: 'manual',
      policyPackages: 'auto',
      policyReboot: 'auto',
      maxLeasedPercent: 25,
      canary: true,
      grantWindow: {},
    },
    ...patch,
  };
}

const labels = (g: HostGroupRow) => groupFacts(g, NOW).map(f => f.label);

describe('groupFacts', () => {
  it('names the effective policies, marks the inherited ones, and leaves out what is on by default', () => {
    expect(labels(group())).toEqual([
      'image: manual',
      'packages: inherit · auto',
      'reboot: inherit · auto',
      '25% at once',
    ]);
    expect(labels(group({ name: '', settings: {} }))).toEqual([
      'image: manual',
      'packages: auto',
      'reboot: auto',
      '25% at once',
    ]);
  });

  it('says canary off, the window, paused and what keeps the group busy', () => {
    const spans = { spans: [{ days: ['sat' as const], start: '02:00', duration: '4h0m0s' }] };
    const closed = group({
      windowOpen: false,
      windowNext: '2026-12-05T12:00:00Z',
      paused: true,
      busy: 'snapshot: snapshot due (on snapshotter-1)',
      effective: { ...group().effective, canary: false, grantWindow: spans },
    });

    expect(labels(closed).slice(4)).toEqual([
      'canary off',
      'window closed · opens in 2h',
      'paused',
      'busy: snapshot: snapshot due (on snapshotter-1)',
    ]);
    // Past windowNext the window is open before the next plan says so.
    expect(labels({ ...closed, windowNext: '2026-12-05T09:59:00Z' })).toContain('window open');
    expect(labels({ ...closed, windowOpen: true })).toContain('window open');
  });
});
