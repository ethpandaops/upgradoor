import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

import type { Lease } from '../api/types';
import { LeaseProgress } from './LeaseProgress';

const lease = (operation?: Partial<NonNullable<Lease['operation']>>) =>
  ({
    state: 'granted',
    needs: [{ kind: 'packages' }],
    operation: operation && { steps: [], ...operation },
  }) as unknown as Lease;

describe('LeaseProgress', () => {
  it('has a restore step only for a lease that ran a drain hook', () => {
    const { unmount } = render(<LeaseProgress lease={lease({ phase: 'verifying' })} />);
    expect(screen.getByRole('list', { name: 'Step 4 of 5: Verify' })).toBeInTheDocument();
    unmount();

    render(<LeaseProgress lease={lease({ phase: 'restoring', hooks: { drain: { exitCode: 0 } } })} />);
    expect(screen.getByRole('list', { name: 'Step 5 of 6: Restore' })).toBeInTheDocument();
  });
});
