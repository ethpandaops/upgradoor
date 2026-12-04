import { act, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import { ApiError } from '../api/client';
import { hex } from '../mock/fixture';
import { createHarness, fakeClock, renderWithApp, type Harness } from '../test/harness';
import { LeasePage } from './LeasePage';

const verifying = `ls-${hex('lease/lighthouse-geth-2', 16)}`;

const leaseCalls = (h: Harness) => h.calls.filter(c => c.path.startsWith('/api/v1/public/leases/')).length;

describe('LeasePage', () => {
  it('shows a lease to a visitor without a login, from the public route only', async () => {
    const h = await createHarness({ mode: 'auth', loggedIn: false });
    renderWithApp(<LeasePage id={verifying} />, h);

    const card = await screen.findByRole('region', { name: `Lease ${verifying}` });
    expect(card).toHaveTextContent('lighthouse-geth-2');
    expect(card).toHaveTextContent('verifying');
    const timeline = screen.getByRole('list', { name: 'Timeline' });
    expect(timeline).toHaveTextContent('Granted');
    expect(within(timeline).getByText('Host disrupted').parentElement).not.toHaveTextContent('not yet');
    expect(within(screen.getByRole('table', { name: 'Steps' })).getAllByRole('row').length).toBeGreaterThan(1);
    expect(h.userCalls().map(c => c.path)).toEqual([`/api/v1/public/leases/${verifying}`]);
  });

  it('names no validators and no node step without a network', async () => {
    const h = await createHarness({ mode: 'auth', loggedIn: false });
    renderWithApp(<LeasePage id={verifying} />, h, { network: false, teams: true });

    const card = await screen.findByRole('region', { name: `Lease ${verifying}` });
    expect(card).not.toHaveTextContent('Validators');
    expect(screen.getByRole('list', { name: 'Timeline' })).not.toHaveTextContent('Node back at head');
  });

  it('says when a lease is unknown, and stops asking', async () => {
    fakeClock();
    const h = await createHarness({ mode: 'auth', loggedIn: false });
    renderWithApp(<LeasePage id="ls-nope" />, h);

    expect(await screen.findByText(/Unknown lease/)).toHaveTextContent('Unknown lease ls-nope.');
    expect(leaseCalls(h)).toBe(1);

    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(leaseCalls(h)).toBe(1);
  });

  it('retries after an error that may pass', async () => {
    fakeClock();
    const h = await createHarness({ mode: 'auth', loggedIn: false });
    vi.spyOn(h.api, 'publicLease').mockRejectedValueOnce(new ApiError(503, 'controller starting'));
    renderWithApp(<LeasePage id={verifying} />, h);

    expect(await screen.findByRole('alert')).toHaveTextContent('controller starting');
    expect(leaseCalls(h)).toBe(0);

    await act(() => vi.advanceTimersByTimeAsync(15_000));
    expect(screen.getByRole('region', { name: `Lease ${verifying}` })).toHaveTextContent('lighthouse-geth-2');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });
});
