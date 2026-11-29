import { screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

import { hex } from '../mock/fixture';
import { createHarness, renderWithApp } from '../test/harness';
import { LeasePage } from './LeasePage';

const verifying = `ls-${hex('lease/lighthouse-geth-2', 16)}`;

describe('LeasePage', () => {
  it('shows a lease to a visitor without a login, from the public route only', async () => {
    const h = await createHarness({ mode: 'auth', loggedIn: false });
    renderWithApp(<LeasePage id={verifying} />, h);

    const card = await screen.findByRole('region', { name: `Lease ${verifying}` });
    expect(card).toHaveTextContent('lighthouse-geth-2');
    expect(card).toHaveTextContent('verifying');
    expect(screen.getByRole('list', { name: 'Timeline' })).toHaveTextContent('Granted');
    expect(within(screen.getByRole('table', { name: 'Steps' })).getAllByRole('row').length).toBeGreaterThan(1);
    expect(h.userCalls().map(c => c.path)).toEqual([`/api/v1/public/leases/${verifying}`]);
  });

  it('says when a lease is unknown', async () => {
    const h = await createHarness({ mode: 'auth', loggedIn: false });
    renderWithApp(<LeasePage id="ls-nope" />, h);

    expect(await screen.findByRole('alert')).toHaveTextContent('unknown lease');
  });
});
