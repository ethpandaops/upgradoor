import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';

import { createHarness, renderWithApp } from '../test/harness';
import { SettingsTab } from './SettingsTab';

describe('GrantWindowEditor', () => {
  it('adds, edits and removes spans, and saves the window as a whole', async () => {
    const user = userEvent.setup();
    const h = await createHarness({ mode: 'auth', loggedIn: true });
    renderWithApp(<SettingsTab />, h);

    const group = await screen.findByRole('group', { name: 'Grant window' });
    expect(group).toHaveTextContent('always open');

    await user.click(within(group).getByRole('button', { name: 'Add span' }));
    await user.click(within(group).getByRole('button', { name: 'Add span' }));
    expect(within(group).getAllByRole('listitem')).toHaveLength(2);
    await user.click(within(group).getByRole('button', { name: 'Remove span 2' }));

    const days = within(group).getByRole('group', { name: 'Days of span 1' });
    for (const day of ['tue', 'wed', 'thu']) await user.click(within(days).getByRole('button', { name: day }));
    await user.click(within(days).getByRole('button', { name: 'sun' }));
    expect(within(days).getByRole('button', { name: 'sun' })).toHaveAttribute('aria-pressed', 'true');

    const start = within(group).getByRole('textbox', { name: 'Start of span 1' });
    await user.clear(start);
    await user.type(start, '2:00');
    expect(start).toHaveAttribute('aria-invalid', 'true');
    expect(group).toHaveTextContent('span 1 start must be HH:MM');
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    await user.clear(start);
    await user.type(start, '22:00');

    const duration = within(group).getByRole('textbox', { name: 'Duration of span 1' });
    await user.clear(duration);
    await user.type(duration, '4h');

    expect(screen.getByRole('list', { name: 'Changes to save' })).toHaveTextContent(
      'Grant window always open → mon fri sun 22:00 UTC for 4h'
    );
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await vi.waitFor(() => {
      expect(h.calls.find(c => c.method === 'PUT')).toBeDefined();
    });
    const sent = { grantWindow: { spans: [{ days: ['mon', 'fri', 'sun'], start: '22:00', duration: '4h' }] } };
    expect(h.calls.find(c => c.method === 'PUT')?.body).toStrictEqual(sent);
    expect(h.controller.data.settings.grantWindow).toStrictEqual(sent.grantWindow);
  });
});
