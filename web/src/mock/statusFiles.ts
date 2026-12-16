// The status files of the mock: what a deployment daemon on three hosts of
// the fixture writes, in the three states the host details show.

import type { HostDetail, StatusFile } from '../api/types';

const REVISION = '20261216T082246Z-64b96fc';
const PREVIOUS = '20261215T171005Z-3d1e0a2';

/**
 * addStatusFiles gives three hosts a status file named applier: lighthouse-geth-1 applied the desired revision and
 * is idle, lighthouse-geth-2 failed to apply it and retries, lighthouse-geth-3 has no such file. lighthouse-geth-1
 * has a second file with nested values.
 */
export function addStatusFiles(hosts: Map<string, HostDetail>, at: (secondsAgo: number) => string): void {
  const set = (name: string, files: StatusFile[]) => {
    const host = hosts.get(name);
    if (host) host.statusFiles = files;
  };

  set('lighthouse-geth-1', [
    {
      name: 'applier',
      modTime: at(41 * 60),
      content: {
        network: 'pilot-devnet-0',
        node: 'lighthouse-geth-1',
        phase: 'idle',
        desired: REVISION,
        applied: REVISION,
        attempt: 0,
        started_at: at(46 * 60 + 31),
        last_success: at(41 * 60),
        updated_at: at(41 * 60),
      },
    },
    {
      name: 'snapshot',
      modTime: at(3 * 3600 + 12 * 60),
      content: {
        enabled: true,
        last: { slot: 7148032, size_gb: 412.7, at: at(3 * 3600 + 12 * 60) },
        targets: ['s3', 'local'],
        note: null,
      },
    },
  ]);

  set('lighthouse-geth-2', [
    {
      name: 'applier',
      modTime: at(2 * 60 + 5),
      content: {
        network: 'pilot-devnet-0',
        node: 'lighthouse-geth-2',
        phase: 'failed',
        desired: REVISION,
        applied: PREVIOUS,
        task: 'geerlingguy.docker : apt update',
        attempt: 3,
        error: 'ansible-playbook: exit status 2',
        started_at: at(4 * 60 + 40),
        last_success: at(15 * 3600 + 7 * 60),
        next_retry: at(-6 * 60),
        updated_at: at(2 * 60 + 5),
      },
    },
  ]);

  set('lighthouse-geth-3', [
    {
      name: 'applier',
      modTime: '0001-01-01T00:00:00Z',
      error: 'stat /var/lib/devnet/status.json: no such file or directory',
    },
  ]);
}
