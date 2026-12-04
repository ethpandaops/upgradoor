import { describe, expect, it } from 'vitest';

import type { HostGroupSettings } from '../api/types';
import golden from '../api/wire.golden.json';
import { AREAS, FIELDS, LAYER_FIELDS, SECTIONS, layout, sectionFields } from './settingsLayout';

// Every key of fleet.HostGroupSettings: the type fails to check for one that is missing.
const GROUP_KEYS: Record<keyof HostGroupSettings, true> = {
  maxUnavailablePercent: true,
  maxLeasedPercent: true,
  maxIndependentPercent: true,
  readyStableFor: true,
  readinessTimeout: true,
  minPeers: true,
  policyImage: true,
  policyPackages: true,
  policyReboot: true,
  actionPolicies: true,
  pauseAfterCanaryImage: true,
  pauseAfterCanaryPackages: true,
  pauseAfterCanaryReboot: true,
  canary: true,
  paused: true,
  grantWindow: true,
};

const keysOf = (areas: ReturnType<typeof layout>) =>
  areas.flatMap(a => a.sections.flatMap(sectionFields)).map(f => f.key);

describe('the settings layout', () => {
  // The settings as the controller serves them (written by TestWireFiles): a
  // setting the controller gains and the layout does not place fails here.
  const served = Object.keys((golden.rest.settings as { settings: object }).settings).sort();

  it('places every setting the controller serves exactly once', () => {
    const placed = SECTIONS.flatMap(sectionFields).map(f => f.key);
    expect([...placed].sort()).toEqual(served);
    expect(new Set(placed).size).toBe(placed.length);
    expect(FIELDS.map(f => f.key)).toEqual(placed);
  });

  it('names each section once, and has no section without a setting', () => {
    const ids = AREAS.flatMap(a => a.sections.map(s => s.id));
    expect(new Set(ids).size).toBe(ids.length);
    for (const section of SECTIONS) expect(sectionFields(section).length, section.id).toBeGreaterThan(0);
  });

  it('keeps every parent in the section of its child, as a chain without loops', () => {
    for (const section of SECTIONS) {
      const keys = new Map(sectionFields(section).map(f => [f.key, f]));
      expect(section.master?.parent, `${section.id} master`).toBeUndefined();

      for (const field of section.fields) {
        if (field.parent === undefined) continue;
        expect(keys.has(field.parent), `${field.key} -> ${field.parent}`).toBe(true);
        // Only a policy per name has entries that inherit.
        expect(['kinds', 'teams'], field.key).toContain(field.kind);

        const seen = new Set([field.key]);
        for (let p = keys.get(field.parent); p; p = p.parent === undefined ? undefined : keys.get(p.parent)) {
          expect(seen.has(p.key), `${field.key} loops`).toBe(false);
          seen.add(p.key);
        }
      }
    }
  });

  it('nests the image policies three levels: images, kind, team', () => {
    const images = SECTIONS.find(s => s.id === 'images');
    expect(images?.master?.key).toBe('policyImage');
    const parent = (key: string) => images?.fields.find(f => f.key === key)?.parent;
    expect(parent('policyKinds')).toBe('policyImage');
    expect(parent('policyClients')).toBe('policyKinds');
  });

  it('puts the global pause first, above the rollout kinds with their policy in the header', () => {
    const masters = SECTIONS.flatMap(s => (s.master ? [s.master] : []));
    expect(masters.map(m => m.key)).toEqual(['paused', 'policyImage', 'policyPackages', 'policyReboot']);
    expect(SECTIONS[0]?.master?.byAction).toBe(true);
    for (const m of masters.slice(1)) expect(m.kind).toBe('policy');
  });

  it('marks exactly the settings a host group can set', () => {
    expect(LAYER_FIELDS.map(f => f.key).sort()).toEqual(Object.keys(GROUP_KEYS).sort());
  });

  it('lays a host group form out as rows: no master, no action, with the group texts', () => {
    const areas = layout({ network: true, teams: true }, true);
    expect(keysOf(areas)).toEqual(LAYER_FIELDS.map(f => f.key));
    const sections = areas.flatMap(a => a.sections);
    for (const s of sections) expect(s.master, s.id).toBeUndefined();
    const pause = sections.find(s => s.id === 'pause');
    expect(pause?.title).toBe('Pause');
    expect(pause?.fields[0]).toMatchObject({ key: 'paused', label: 'Pause group', byAction: false });
  });

  it('leaves out what a module that is off is about, placed as before', () => {
    expect(keysOf(layout({ network: true, teams: true }))).toEqual(FIELDS.map(f => f.key));

    const bare = keysOf(layout({ network: false, teams: false }));
    for (const key of [
      'policyClients',
      'maxUnavailablePercent',
      'minParticipationPercent',
      'maxFinalityLagEpochs',
      'readyAttestations',
      'minPeers',
      'readyPeerShare',
    ])
      expect(bare, key).not.toContain(key);
    expect(bare).toContain('policyKinds');
    expect(
      layout({ network: true, teams: false })
        .flatMap(a => a.sections)
        .some(s => s.clientPolicyNote)
    ).toBe(false);
    expect(keysOf(layout({ network: false, teams: true }, true))).not.toContain('maxUnavailablePercent');
  });
});
