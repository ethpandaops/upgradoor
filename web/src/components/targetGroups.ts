import { useMemo } from 'react';

import { list, type HostGroupRow, type HostListing } from '../api/types';
import { useLive } from './Live';

/** TargetGroups is what the host groups of an action's hosts say about it. */
export interface TargetGroups {
  /** several are the groups of hosts of more than one group, sorted ("default" for the default one); empty otherwise. */
  several: string[];
  /** closed is the one group whose grant window is closed now, and when it opens next. */
  closed?: { group: string; next?: string };
}

/** groupName names a host group for a person. */
export const groupName = (group: string) => group || 'default';

/**
 * targetGroups finds the host groups of the hosts (all: every host). The
 * controller refuses an action on hosts of several groups, and keeps one out
 * of a closed grant window unless it ignores the window.
 */
export function targetGroups(
  hosts: readonly string[],
  all: boolean,
  listings: readonly HostListing[],
  rows: readonly HostGroupRow[],
  now: number
): TargetGroups {
  const picked = new Set(hosts);
  const groups = [...new Set(listings.filter(h => all || picked.has(h.name)).map(h => h.group ?? ''))];
  if (groups.length > 1) return { several: groups.map(groupName).sort() };

  const row = groups.length === 1 ? rows.find(r => r.name === groups[0]) : undefined;
  const next = row?.windowNext;
  // Between two plans the window opens by the clock.
  const closed =
    row !== undefined &&
    (row.effective.grantWindow.spans?.length ?? 0) > 0 &&
    !row.windowOpen &&
    !(next !== undefined && Date.parse(next) <= now);
  return { several: [], closed: closed ? { group: groupName(row.name), next } : undefined };
}

/** useTargetGroups is targetGroups over the stream. */
export function useTargetGroups(hosts: readonly string[], all: boolean, enabled = true): TargetGroups {
  const listings = useLive('hosts', enabled).data?.hosts;
  const rows = useLive('hostGroups', enabled).data?.groups;
  return useMemo(() => targetGroups(hosts, all, list(listings), list(rows), Date.now()), [hosts, all, listings, rows]);
}
