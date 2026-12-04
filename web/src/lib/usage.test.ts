import { describe, expect, it } from 'vitest';

import type { Resources } from '../api/types';
import { fleetUsage, hostUsage, matchesUsageWord, usageLevel, usageWord } from './usage';

const GIB = 2 ** 30;

describe('hostUsage', () => {
  it('rounds to whole percents', () => {
    const r: Resources = {
      cpu: { cores: 8, load1: 1, load5: 1, load15: 1, busy: 37.6 },
      memory: { total: 64 * GIB, available: 16 * GIB, swapTotal: 0, swapUsed: 0 },
    };
    expect(hostUsage(r)).toEqual({ cpu: 38, memory: 75 });
  });

  it('takes the fullest filesystem, with Use% as df rounds it', () => {
    const r: Resources = {
      cpu: { cores: 8, load1: 1, load5: 1, load15: 1 },
      memory: { total: 0, available: 0, swapTotal: 0, swapUsed: 0 },
      disks: [
        { mount: '/', total: 100, used: 50, available: 45 },
        { mount: '/data', total: 100, used: 10, available: 90 },
        { mount: '/empty', total: 0, used: 0, available: 0 },
      ],
    };
    expect(hostUsage(r)).toEqual({
      disk: 53,
      disks: [
        { mount: '/', used: 53 },
        { mount: '/data', used: 10 },
      ],
    });
  });

  it('leaves out what the agent has not read yet', () => {
    const r: Resources = {
      cpu: { cores: 8, load1: 0, load5: 0, load15: 0 },
      memory: { total: 0, available: 0, swapTotal: 0, swapUsed: 0 },
    };
    expect(hostUsage(r)).toBeUndefined();
    expect(hostUsage(undefined)).toBeUndefined();
  });
});

describe('fleetUsage', () => {
  it('averages, finds the worst host and counts the busy ones', () => {
    const got = fleetUsage([
      { name: 'a', usage: { cpu: 20, memory: 95 } },
      { name: 'b', usage: { cpu: 85, memory: 50 } },
      { name: 'c', usage: { cpu: 92 } },
      { name: 'd' },
    ]);

    expect(got.cpu).toEqual({ known: 3, average: 197 / 3, worst: { host: 'c', value: 92 }, warning: 2, critical: 1 });
    expect(got.memory).toEqual({ known: 2, average: 72.5, worst: { host: 'a', value: 95 }, warning: 1, critical: 1 });
    expect(got.disk).toEqual({ known: 0, warning: 0, critical: 0 });

    const disks = fleetUsage([
      { name: 'a', usage: { disk: 40, disks: [{ mount: '/', used: 40 }] } },
      {
        name: 'b',
        usage: {
          disk: 91,
          disks: [
            { mount: '/', used: 30 },
            { mount: '/data', used: 91 },
          ],
        },
      },
    ]);
    expect(disks.disk.worst).toEqual({ host: 'b', value: 91, detail: '/data' });
  });
});

describe('usage filter words', () => {
  it('keep the hosts at the threshold or more', () => {
    expect(usageWord('memory', 90)).toBe('memory>=90');
    expect(matchesUsageWord('memory>=90', { memory: 90 })).toBe(true);
    expect(matchesUsageWord('memory>=90', { memory: 89 })).toBe(false);
    expect(matchesUsageWord('cpu>=80', undefined)).toBe(false);
    expect(matchesUsageWord('geth', { cpu: 99 })).toBeUndefined();
    expect(matchesUsageWord('disk>=90', { disk: 91 })).toBe(true);
    expect(matchesUsageWord('disk>=90', { cpu: 99 })).toBe(false);
  });

  it('levels', () => {
    expect([79, 80, 89, 90].map(usageLevel)).toEqual(['ok', 'warning', 'warning', 'danger']);
  });
});
