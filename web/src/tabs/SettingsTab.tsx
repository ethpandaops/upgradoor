import { useId, useMemo, useState, type ReactNode, type SyntheticEvent } from 'react';
import { createPortal } from 'react-dom';

import { errorText } from '../api/client';
import { list, type HostGroups, type Policy, type Settings, type SettingsBody } from '../api/types';
import { useApp } from '../appContext';
import { useActions } from '../components/ActionDialog';
import { useLive } from '../components/Live';
import { RelTime } from '../components/RelTime';
import { IntentAction } from '../components/SelectionBar';
import { usePermissions } from '../components/Permissions';
import { Badge, Button, Card, ErrorBanner, INPUT_CLASS, InfoTip, Loading, Switch, cx } from '../components/primitives';
import { useQuery } from '../hooks/useQuery';
import { useUnsavedWork } from '../hooks/useUnsavedWork';
import { auditHash } from '../lib/auditCatalog';
import { absoluteTime } from '../lib/format';
import { armIntent, scopeIntent } from '../lib/intents';
import {
  LAYER_FIELDS,
  changedSettings,
  dirtyKeys,
  errorField,
  fieldSpec,
  groupNameProblem,
  toForm,
  toLayerForm,
  validateForm,
  valueText,
  type FieldSpec,
  type LayerForm,
  type SettingKey,
  type SettingsForm,
  type SettingsPatch,
} from '../lib/settingsForm';
import { layout, type AreaSpec, type SectionSpec } from '../lib/settingsLayout';
import { ActionPolicies } from './ActionPolicies';
import { GrantWindowEditor } from './GrantWindowEditor';
import { ImagePolicyMatrix } from './ImagePolicyMatrix';
import {
  FieldLabel,
  FieldRow,
  InheritField,
  Mark,
  POLICY_CHOICES,
  PolicySwitch,
  Problem,
  type Choice,
  type FieldState,
} from './settingsParts';

/**
 * SettingsTab edits the scheduler settings, laid out by settingsLayout, and
 * below them the settings of each host group. A form is loaded once (it is
 * not refreshed by the stream, so typing is never overwritten). Saving sends
 * the settings that changed, and nothing else.
 */
export function SettingsTab() {
  const { api, config } = useApp();
  const loaded = useQuery(s => api.settings(s), { key: 'settings-form' });
  const [saved, setSaved] = useState<SettingsBody | null>(null);
  const areas = useMemo(() => layout(config.modules), [config.modules]);

  // The answer of the last save is newer than what was loaded.
  const body = saved ?? loaded.data;

  return (
    <div className="mx-auto grid w-full max-w-6xl grid-cols-1 gap-8 lg:grid-cols-[11rem_minmax(0,1fr)]">
      <SectionNav areas={areas} />
      <div className="flex min-w-0 flex-col gap-6">
        <StatusCards />
        {body ? (
          <>
            <SettingsEditor
              // A new stored state (after a save or a reload) resets the form.
              key={JSON.stringify(body.settings)}
              label="Settings"
              areas={areas}
              stored={toForm(body.settings)}
              defaults={toForm(body.defaults)}
              kinds={list(body.kinds)}
              idPrefix={SECTION_PREFIX}
              history={auditHash({ group: 'settings' })}
              save={async patch => {
                // Without a base nothing is null.
                setSaved(await api.putSettings(patch as Partial<Settings>));
              }}
              onReload={() => {
                setSaved(null);
                loaded.refresh();
              }}
            />
            <HostGroupsArea global={body} />
          </>
        ) : loaded.loading ? (
          <Loading what="settings" />
        ) : (
          <ErrorBanner error={loaded.error} what="the settings" onRetry={loaded.refresh} />
        )}
      </div>
    </div>
  );
}

const SECTION_PREFIX = 'settings-';
const GROUPS_ID = 'settings-host-groups';

/** SectionNav lists the sections beside the form on a wide window; a click scrolls to one. */
function SectionNav({ areas }: { areas: readonly AreaSpec[] }) {
  const links = [
    ...areas.map(area => ({
      id: area.id,
      title: area.title,
      to: area.sections.map(s => ({ id: SECTION_PREFIX + s.id, title: s.title })),
    })),
    { id: 'groups', title: 'Host groups', to: [{ id: GROUPS_ID, title: 'Group settings' }] },
  ];

  return (
    <nav aria-label="Settings sections" className="hidden lg:block">
      <div className="sticky top-20 flex flex-col gap-4">
        {links.map(area => (
          <div key={area.id} className="flex flex-col gap-1">
            <span className="px-2 text-xs/5 font-semibold tracking-wide text-faint uppercase">{area.title}</span>
            {area.to.map(link => (
              <button
                key={link.id}
                type="button"
                onClick={() => {
                  document.getElementById(link.id)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
                }}
                className="rounded-sm px-2 py-1 text-left text-sm/5 text-muted hover:bg-surface-hover hover:text-foreground"
              >
                {link.title}
              </button>
            ))}
          </div>
        ))}
      </div>
    </nav>
  );
}

/** StatusCards state what the scheduler does now, apart from what can be edited. */
function StatusCards() {
  const plan = useLive('plan').data;
  const actions = useActions();
  if (!plan) return null;

  const w = plan.deployWindow;

  return (
    <div className="flex flex-col gap-4">
      {actions.notice}
      <Card
        title="Initial deployment window"
        aside={w.open && <IntentAction icon="check" label="Arm now…" onAction={actions.request} intent={armIntent()} />}
      >
        <p aria-label="Deployment window state" className="text-sm/6">
          {w.armedAt !== undefined ? (
            <>
              Armed <RelTime value={w.armedAt} />.
            </>
          ) : w.until === undefined ? (
            'Disabled.'
          ) : w.open ? (
            <>
              <Badge tone="warning">Open</Badge> until {absoluteTime(w.until)}, <RelTime value={w.until} />.
            </>
          ) : (
            <>
              Ended <RelTime value={w.until} />.
            </>
          )}
        </p>
        <p className="text-xs/5 text-muted">
          After the first start on a fresh store only Ansible deploys are granted until it ends. Its length is the
          controller&rsquo;s <span className="font-mono">deployWindow</span> config key.
        </p>
      </Card>
      {actions.dialog}
    </div>
  );
}

/** Field is what a section needs to render its settings. */
type Field = (key: SettingKey) => FieldState;

/**
 * SettingsEditor is a settings form over the stored values. With a base it
 * edits a host group's layer: a setting it leaves out inherits the base, and
 * saving one back to inherit sends null.
 */
function SettingsEditor({
  label,
  areas,
  stored,
  base,
  defaults,
  kinds,
  idPrefix,
  history,
  save,
  onReload,
}: {
  /** label names the form. */
  label: string;
  areas: readonly AreaSpec[];
  stored: LayerForm;
  base?: SettingsForm;
  defaults: SettingsForm;
  /** kinds are the kinds of the managed containers. */
  kinds: readonly string[];
  /** idPrefix starts the ids of the sections. */
  idPrefix: string;
  /** history links the audit entries of these settings. */
  history: string;
  save: (patch: SettingsPatch) => Promise<void>;
  onReload: () => void;
}) {
  const formId = useId();
  const { can, audit } = usePermissions();
  const mayWrite = can({ action: 'settings' });
  const layer = base !== undefined;

  const [form, setForm] = useState<LayerForm>(stored);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<{ error: unknown; field: SettingKey | undefined } | undefined>(undefined);

  const full = useMemo(() => ({ ...base, ...form }) as SettingsForm, [base, form]);
  const errors = useMemo(() => validateForm(form, base), [form, base]);
  const dirty = useMemo(() => dirtyKeys(form, stored, layer), [form, stored, layer]);
  const invalid = Object.keys(errors).length > 0;
  useUnsavedWork(dirty.length > 0);

  const edit = (key: SettingKey, value: string | undefined) => {
    setForm(prev => {
      const next = { ...prev, [key]: value };
      if (value === undefined) Reflect.deleteProperty(next, key);
      return next;
    });
    // What the controller said was about the value that was sent.
    if (saveError?.field === key) setSaveError(undefined);
  };

  const field: Field = key => ({
    value: full[key],
    stored: stored[key] ?? base?.[key] ?? '',
    fallback: defaults[key],
    error: errors[key] ?? (saveError?.field === key ? errorText(saveError.error) : undefined),
    dirty: dirty.includes(key),
    disabled: saving || !mayWrite.allowed,
    reason: mayWrite.allowed ? undefined : mayWrite.reason,
    set: value => {
      edit(key, value);
    },
    layer: base && {
      inherits: form[key] === undefined,
      inherited: base[key],
      inherit: () => {
        edit(key, undefined);
      },
    },
  });

  // A value as the list of changes shows it.
  const shown = (spec: FieldSpec, value: string | undefined) =>
    value === undefined ? `inherit · ${valueText(spec, base?.[spec.key] ?? '', layer)}` : valueText(spec, value, layer);

  const submit = async (e: SyntheticEvent) => {
    e.preventDefault();
    if (invalid || dirty.length === 0 || saving || !mayWrite.allowed) return;

    setSaving(true);
    setSaveError(undefined);
    try {
      // Only what changed: the controller keeps what the body does not name.
      await save(changedSettings(form, stored, base));
    } catch (error) {
      setSaveError({ error, field: errorField(errorText(error), layer ? LAYER_FIELDS : undefined) });
    } finally {
      setSaving(false);
    }
  };

  return (
    <form id={formId} aria-label={label} onSubmit={e => void submit(e)} className="flex flex-col gap-8" noValidate>
      {areas.map(area => (
        <div key={area.id} className="flex flex-col gap-4">
          <h2 className="text-xs/5 font-semibold tracking-wide text-faint uppercase">{area.title}</h2>
          {area.sections.map(section => (
            <SectionCard
              key={section.id}
              id={idPrefix + section.id}
              section={section}
              field={field}
              form={full}
              formId={formId}
              kinds={kinds}
            />
          ))}
        </div>
      ))}

      <div className="sticky bottom-0 flex flex-col gap-2 rounded-lg border border-border bg-surface p-3 shadow-md">
        {/* What a save will send, before it is sent. */}
        {dirty.length > 0 && (
          <ul aria-label="Changes to save" className="flex flex-wrap gap-x-6 gap-y-1 text-xs/5">
            {dirty.map(key => {
              const spec = fieldSpec(key);
              return (
                <li key={key} className={cx(errors[key] && 'text-danger')}>
                  <span className="font-medium">{spec.label}</span>{' '}
                  <span className="font-mono text-muted">{shown(spec, stored[key])}</span>
                  {' → '}
                  <span className="font-mono">{shown(spec, form[key])}</span>
                </li>
              );
            })}
          </ul>
        )}

        {saveError !== undefined && (
          <p role="alert" className="rounded-sm border border-danger bg-danger-subtle px-2 py-1 text-xs/5 text-danger">
            Could not save the settings: {errorText(saveError.error)}
          </p>
        )}

        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="submit"
            variant="primary"
            disabled={invalid || dirty.length === 0 || saving || !mayWrite.allowed}
            title={mayWrite.allowed ? undefined : mayWrite.reason}
          >
            {saving ? 'Saving…' : dirty.length > 1 ? `Save ${dirty.length} changes` : 'Save'}
          </Button>
          <Button
            disabled={dirty.length === 0 || saving}
            onClick={() => {
              setForm(stored);
              setSaveError(undefined);
            }}
          >
            Discard changes
          </Button>
          <Button variant="ghost" disabled={saving} onClick={onReload}>
            Reload
          </Button>
          <span role="status" className="text-xs/5 text-muted">
            {!mayWrite.allowed
              ? `Read only: ${mayWrite.reason}.`
              : dirty.length === 0
                ? 'No unsaved changes.'
                : invalid
                  ? 'Fix the marked fields to save.'
                  : `${dirty.length} unsaved ${dirty.length === 1 ? 'change' : 'changes'}. Every change is recorded in the audit log.`}
          </span>
          {audit && (
            <a href={history} className="ml-auto text-xs/5 text-accent hover:underline">
              Change history
            </a>
          )}
        </div>
      </div>
    </form>
  );
}

/**
 * HostGroupsArea edits the settings of a named host group: a group with
 * hosts, one with settings of its own, or one added here, whose settings are
 * stored with its first save. The default group's settings are the global
 * ones above.
 */
function HostGroupsArea({ global }: { global: SettingsBody }) {
  const { api, config } = useApp();
  const loaded = useQuery(s => api.hostGroups(s), { key: 'host-groups' });
  const [saved, setSaved] = useState<HostGroups | null>(null);
  const [added, setAdded] = useState<string[]>([]);
  const [picked, setPicked] = useState('');

  const areas = useMemo(() => layout(config.modules, true), [config.modules]);
  const base = useMemo(() => toForm(global.settings), [global.settings]);
  const defaults = useMemo(() => toForm(global.defaults), [global.defaults]);

  const groups = list((saved ?? loaded.data)?.groups).filter(g => g.name !== '');
  const names = [...new Set([...groups.map(g => g.name), ...added])].sort((a, b) => a.localeCompare(b));
  const name = names.includes(picked) ? picked : (names[0] ?? '');
  const view = groups.find(g => g.name === name);
  const stored = useMemo(() => toLayerForm(view?.settings ?? {}), [view?.settings]);

  return (
    <section id={GROUPS_ID} aria-label="Host groups" className="flex scroll-mt-20 flex-col gap-4">
      <div className="flex flex-col gap-0.5">
        <h2 className="text-xs/5 font-semibold tracking-wide text-faint uppercase">Host groups</h2>
        <p className="text-xs/5 text-muted">
          A host group follows the settings above, except for what it sets itself. Hosts without a group follow them
          alone.
        </p>
      </div>
      <div className="flex flex-wrap items-end gap-x-6 gap-y-3">
        {names.length > 0 && (
          <label className="flex flex-col gap-1 text-xs/5 font-medium">
            Group
            <select
              value={name}
              onChange={e => {
                setPicked(e.target.value);
              }}
              className={cx(INPUT_CLASS, 'min-w-48 font-mono max-sm:h-10')}
            >
              {names.map(n => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
          </label>
        )}
        <AddGroup
          names={names}
          onAdd={n => {
            setAdded(prev => [...prev, n]);
            setPicked(n);
          }}
        />
      </div>
      {loaded.error !== undefined && !loaded.data ? (
        <ErrorBanner error={loaded.error} what="the host groups" onRetry={loaded.refresh} />
      ) : loaded.loading ? (
        <Loading what="host groups" />
      ) : name === '' ? (
        <p className="text-sm/6 text-muted">No host group yet: every host follows the settings above.</p>
      ) : (
        <SettingsEditor
          // A group, or its new stored state, starts a new form.
          key={`${name}:${JSON.stringify(view?.settings ?? {})}`}
          label={`Settings of the group ${name}`}
          areas={areas}
          stored={stored}
          base={base}
          defaults={defaults}
          kinds={list(view?.kinds)}
          idPrefix={`${GROUPS_ID}-`}
          history={auditHash({ target: `hostgroup:${name}` })}
          save={async patch => {
            setSaved(await api.putHostGroupSettings(name, patch));
          }}
          onReload={() => {
            setSaved(null);
            loaded.refresh();
          }}
        />
      )}
    </section>
  );
}

/** AddGroup names a host group that has no hosts yet, so its settings can be set before they enrol. */
function AddGroup({ names, onAdd }: { names: readonly string[]; onAdd: (name: string) => void }) {
  const [text, setText] = useState('');
  const name = text.trim();
  const problem = name === '' ? null : groupNameProblem(name, names);

  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-end gap-2">
        <label className="flex flex-col gap-1 text-xs/5 font-medium">
          New group
          <input
            type="text"
            value={text}
            placeholder="e.g. benchmark-ci"
            aria-invalid={problem !== null || undefined}
            onChange={e => {
              setText(e.target.value);
            }}
            onKeyDown={e => {
              if (e.key === 'Enter') e.preventDefault();
            }}
            className={cx(INPUT_CLASS, 'w-48 font-mono max-sm:h-10', problem && 'border-danger')}
          />
        </label>
        <Button
          disabled={name === '' || problem !== null}
          onClick={() => {
            onAdd(name);
            setText('');
          }}
        >
          Add group
        </Button>
      </div>
      {problem && (
        <span role="alert" className="text-xs/5 text-danger">
          The name {problem}.
        </span>
      )}
    </div>
  );
}

/**
 * SectionCard is one section: its title, what it governs and its master
 * control in the header, its settings in the form grid below. A setting
 * whose parent is another field of the section is drawn inside that field.
 */
function SectionCard({
  id,
  section,
  field,
  form,
  formId,
  kinds,
}: {
  id: string;
  section: SectionSpec;
  field: Field;
  form: SettingsForm;
  formId: string;
  /** kinds are the kinds of the fleet's managed containers. */
  kinds: readonly string[];
}) {
  const nested = new Set(section.fields.map(f => f.key));
  const rows = section.fields.filter(f => f.parent === undefined || !nested.has(f.parent));
  const master = section.master;
  const masterState = master && field(master.key);

  if (master?.byAction) return <PauseSection id={id} section={section} spec={master} />;

  // A field that inherits the master shows the master above its matrix, not in the header.
  const matrix = master && section.fields.find(f => f.kind === 'kinds' && f.parent === master.key);

  return (
    <section id={id} aria-label={section.title} className="scroll-mt-20 rounded-lg border border-border bg-surface">
      <header className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3 border-b border-border px-4 py-4 sm:px-5">
        <div className="flex min-w-0 flex-col gap-0.5">
          <h3 className="text-sm/6 font-semibold">{section.title}</h3>
          <p className="text-xs/5 text-muted">{section.about}</p>
        </div>
        {master && masterState && !matrix && (
          <div className="flex flex-col items-start gap-1 sm:items-end">
            <PolicySwitch
              label={master.label}
              value={masterState.value as Policy}
              disabled={masterState.disabled}
              reason={masterState.reason}
              onChange={choice => {
                masterState.set(choice);
              }}
            />
            <Mark spec={master} state={masterState} />
            <Problem state={masterState} />
          </div>
        )}
      </header>
      <div className="flex flex-col divide-y divide-border px-4 sm:px-5">
        {rows.map(spec => {
          const id = `${formId}-${spec.key}`;
          switch (spec.kind) {
            case 'kinds': {
              const child = section.fields.find(f => f.parent === spec.key);
              if (!master || !masterState) return null;
              return (
                <ImagePolicyMatrix
                  key={spec.key}
                  root={{ spec: master, state: masterState }}
                  kinds={{ spec, state: field(spec.key) }}
                  teams={child && { spec: child, state: field(child.key) }}
                  form={form}
                  fleetKinds={kinds}
                />
              );
            }
            case 'actions':
              return <ActionPolicies key={spec.key} spec={spec} state={field(spec.key)} />;
            case 'window': {
              const state = field(spec.key);
              const editor = <GrantWindowEditor key={spec.key} spec={spec} state={state} />;
              return state.layer ? (
                <SettingRow key={spec.key} spec={spec} state={state} id={id}>
                  {editor}
                </SettingRow>
              ) : (
                editor
              );
            }
            default:
              return <SettingRow key={spec.key} spec={spec} state={field(spec.key)} id={id} />;
          }
        })}
      </div>
      {section.clientPolicyNote && (
        <p className="border-t border-border px-4 py-3 text-xs/5 text-muted sm:px-5">
          A team can also set its own policy on the{' '}
          <a href="#clients" className="text-accent underline">
            Clients tab
          </a>
          .
        </p>
      )}
    </section>
  );
}

/**
 * PauseSection is the global pause: the switch above every rollout. It is
 * the pause and resume action with its confirmation, not a field of the form,
 * and shows the state the scheduler last planned with.
 */
function PauseSection({ id, section, spec }: { id: string; section: SectionSpec; spec: FieldSpec }) {
  const plan = useLive('plan').data;
  const actions = useActions();
  const paused = plan?.paused ?? false;

  return (
    <section
      id={id}
      aria-label={section.title}
      className={cx(
        'scroll-mt-20 rounded-lg border',
        paused ? 'border-warning bg-warning-subtle' : 'border-border-strong bg-surface'
      )}
    >
      {actions.notice}
      <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3 px-4 py-4 sm:px-5">
        <div className="flex min-w-0 flex-col gap-0.5">
          <div className="flex items-center gap-1.5">
            <h3 className="text-sm/6 font-semibold">{section.title}</h3>
            <InfoTip label={spec.label}>
              <span className="block">{spec.hint}</span>
              <span className="mt-1 block text-muted">
                Setting: <span className="font-mono">{spec.key}</span>
              </span>
            </InfoTip>
          </div>
          <p className="text-xs/5 text-muted">{section.about}</p>
        </div>
        <div className="flex items-center gap-3">
          <span aria-label="Global pause state">
            {paused ? <Badge tone="warning">Paused</Badge> : <Badge tone="success">Running</Badge>}
          </span>
          {plan &&
            (paused ? (
              <IntentAction
                icon="resume"
                label="Resume all…"
                onAction={actions.request}
                intent={scopeIntent('resume', 'Resume everything', '')}
              />
            ) : (
              <IntentAction
                icon="pause"
                label="Pause all…"
                onAction={actions.request}
                intent={scopeIntent('pause', 'Pause everything', '')}
              />
            ))}
        </div>
      </div>
      {/* Outside the form: Enter in the dialog must not submit the settings. */}
      {actions.dialog && createPortal(actions.dialog, document.body)}
    </section>
  );
}

/**
 * SettingRow is one setting in the form grid. A layer's setting has its
 * inherit control; children are an editor of its own value, below the row.
 */
function SettingRow({
  spec,
  state,
  id,
  children,
}: {
  spec: FieldSpec;
  state: FieldState;
  id: string;
  children?: ReactNode;
}) {
  const helpId = `${id}-help`;
  const own = state.layer?.inherits !== true;
  const labelled = own && ['percent', 'share', 'count', 'duration'].includes(spec.kind);
  const control = <Control id={id} helpId={helpId} spec={spec} state={state} />;
  const editor = own ? children : undefined;

  const row = (
    <FieldRow label={<FieldLabel spec={spec} state={state} htmlFor={labelled ? id : undefined} helpId={helpId} />}>
      <div className="flex min-h-7 items-center gap-2">
        {state.layer ? (
          <LayerControl spec={spec} state={state}>
            {control}
          </LayerControl>
        ) : (
          control
        )}
      </div>
      {/* An editor below has the notes of its own. */}
      {!editor && (
        <>
          <Mark spec={spec} state={state} />
          <Problem state={state} />
        </>
      )}
    </FieldRow>
  );

  return editor ? (
    <div>
      {row}
      {editor}
    </div>
  ) : (
    row
  );
}

const SWITCH_CHOICES: readonly Choice<string>[] = [
  { value: 'true', label: 'On' },
  { value: 'false', label: 'Off' },
];

/** LayerControl is the inherit control of a layer's setting: a policy or switch in its select, else the control beside it. */
function LayerControl({ spec, state, children }: { spec: FieldSpec; state: FieldState; children: ReactNode }) {
  const layer = state.layer;
  if (!layer) return children;
  const choices = spec.kind === 'policy' ? POLICY_CHOICES : spec.kind === 'switch' ? SWITCH_CHOICES : undefined;

  return (
    <InheritField<string>
      label={choices ? spec.label : `${spec.label}: inherit or own`}
      own={layer.inherits ? undefined : state.value}
      inherited={layer.inherited}
      text={v => valueText(spec, v, true)}
      choices={choices}
      disabled={state.disabled}
      reason={state.reason}
      onChange={v => {
        if (v === undefined) layer.inherit();
        else state.set(v);
      }}
    >
      {children}
    </InheritField>
  );
}

/** Control is the input of a setting, with its unit. Inputs have one width, units one column. */
function Control({ id, helpId, spec, state }: { id: string; helpId: string; spec: FieldSpec; state: FieldState }) {
  const invalid = state.error !== undefined;

  switch (spec.kind) {
    case 'actions':
    case 'kinds':
    case 'teams':
    case 'window':
      // The policies per name and the grant window have editors of their own.
      return null;
    case 'switch':
      return (
        <>
          <Switch
            label={spec.label}
            describedBy={helpId}
            checked={state.value === 'true'}
            disabled={state.disabled}
            onChange={on => {
              state.set(on ? 'true' : 'false');
            }}
          />
          <span className="text-xs/5 text-muted">{state.value === 'true' ? 'On' : 'Off'}</span>
        </>
      );
    case 'policy':
      return (
        <PolicySwitch
          label={spec.label}
          value={state.value as Policy}
          disabled={state.disabled}
          reason={state.reason}
          onChange={choice => {
            state.set(choice);
          }}
        />
      );
    case 'duration':
      return (
        <input
          id={id}
          aria-describedby={helpId}
          aria-invalid={invalid || undefined}
          type="text"
          placeholder="e.g. 30m"
          value={state.value}
          disabled={state.disabled}
          onChange={e => {
            state.set(e.target.value);
          }}
          className={cx(INPUT_CLASS, 'w-28 text-right font-mono max-sm:h-10', invalid && 'border-danger')}
        />
      );
    case 'percent':
    case 'share':
    case 'count':
      return (
        <>
          <input
            id={id}
            aria-describedby={helpId}
            aria-invalid={invalid || undefined}
            type="number"
            inputMode="decimal"
            min={spec.min}
            max={spec.max}
            step={spec.step ?? 1}
            value={state.value}
            disabled={state.disabled}
            onChange={e => {
              state.set(e.target.value);
            }}
            className={cx(INPUT_CLASS, 'w-28 text-right font-mono max-sm:h-10', invalid && 'border-danger')}
          />
          {spec.unit && <span className="text-xs/5 text-muted">{spec.unit}</span>}
        </>
      );
  }
}
