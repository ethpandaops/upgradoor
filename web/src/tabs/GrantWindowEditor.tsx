import type { WindowSpan } from '../api/types';
import { IconButton } from '../components/icons';
import { Button, INPUT_CLASS, cx } from '../components/primitives';
import { MAX_WINDOW_SPANS, WEEKDAYS, parseWindow, spanProblem, windowText, type FieldSpec } from '../lib/settingsForm';
import { TreeMarks, type FieldState } from './settingsParts';

const NEW_SPAN: WindowSpan = { days: ['mon', 'tue', 'wed', 'thu', 'fri'], start: '08:00', duration: '8h' };

/**
 * GrantWindowEditor edits a grant window (fleet.GrantWindow): a list of
 * spans, each on some weekdays from a start in UTC for a duration. Without a
 * span the window is always open.
 */
export function GrantWindowEditor({ spec, state }: { spec: FieldSpec; state: FieldState }) {
  const spans = parseWindow(state.value) ?? [];
  const title = state.disabled ? state.reason : undefined;

  const update = (i: number, patch: Partial<WindowSpan>) => {
    state.set(windowText(spans.map((sp, j) => (j === i ? { ...sp, ...patch } : sp))));
  };

  return (
    <div role="group" aria-label={spec.label} className="flex flex-col gap-3 py-4">
      {spans.length === 0 ? (
        <p className="text-xs/5 text-muted">No span: the window is always open.</p>
      ) : (
        <ol className="flex flex-col gap-2">
          {spans.map((span, i) => {
            const n = i + 1;
            const problem = spanProblem(span);
            const bad = (part: 'start' | 'duration') => problem?.part === part && 'border-danger';
            return (
              <li key={i} aria-label={`Span ${n}`} className="flex flex-wrap items-center gap-x-4 gap-y-2">
                <div
                  role="group"
                  aria-label={`Days of span ${n}`}
                  className={cx(
                    'inline-flex rounded-sm border',
                    problem?.part === 'days' ? 'border-danger' : 'border-border-strong'
                  )}
                >
                  {WEEKDAYS.map(day => {
                    const on = span.days.includes(day);
                    return (
                      <button
                        key={day}
                        type="button"
                        aria-pressed={on}
                        disabled={state.disabled}
                        title={title}
                        onClick={() => {
                          update(i, { days: on ? span.days.filter(d => d !== day) : [...span.days, day] });
                        }}
                        className={cx(
                          'h-7 min-w-10 px-2 text-xs/5 font-medium capitalize first:rounded-l-xs last:rounded-r-xs disabled:cursor-not-allowed max-sm:h-9',
                          on ? 'bg-surface-selected text-foreground' : 'text-muted enabled:hover:bg-surface-hover',
                          state.disabled && !on && 'opacity-50'
                        )}
                      >
                        {day}
                      </button>
                    );
                  })}
                </div>
                <label className="flex items-center gap-1.5 text-xs/5 text-muted">
                  from
                  <input
                    type="text"
                    aria-label={`Start of span ${n}`}
                    aria-invalid={problem?.part === 'start' || undefined}
                    placeholder="HH:MM"
                    value={span.start}
                    disabled={state.disabled}
                    onChange={e => {
                      update(i, { start: e.target.value });
                    }}
                    className={cx(INPUT_CLASS, 'w-16 text-right font-mono max-sm:h-10', bad('start'))}
                  />
                  UTC for
                  <input
                    type="text"
                    aria-label={`Duration of span ${n}`}
                    aria-invalid={problem?.part === 'duration' || undefined}
                    placeholder="e.g. 4h"
                    value={span.duration}
                    disabled={state.disabled}
                    onChange={e => {
                      update(i, { duration: e.target.value });
                    }}
                    className={cx(INPUT_CLASS, 'w-20 text-right font-mono max-sm:h-10', bad('duration'))}
                  />
                </label>
                <IconButton
                  icon="close"
                  label={`Remove span ${n}`}
                  disabled={state.disabled}
                  reason={state.reason}
                  onClick={() => {
                    state.set(windowText(spans.filter((_, j) => j !== i)));
                  }}
                />
              </li>
            );
          })}
        </ol>
      )}
      <div>
        <Button
          disabled={state.disabled || spans.length >= MAX_WINDOW_SPANS}
          title={title}
          onClick={() => {
            state.set(windowText([...spans, NEW_SPAN]));
          }}
        >
          Add span
        </Button>
      </div>
      <TreeMarks fields={[{ spec, state }]} />
    </div>
  );
}
