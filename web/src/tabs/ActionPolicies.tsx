import { list, type Policy } from '../api/types';
import { useLive } from '../components/Live';
import { actionPolicyNames } from '../lib/hostActions';
import { parsePolicies, policiesText, type FieldSpec } from '../lib/settingsForm';
import { InheritField, POLICY_CHOICES, PolicySwitch, TreeMarks, TreeRow, type FieldState } from './settingsParts';

/**
 * ActionPolicies edits the policy of each host action (actionPolicies): the
 * actions the hosts report and those that have a policy, each auto or manual.
 * An action without a policy is manual. In a host group's layer each action
 * inherits the global policy or has its own.
 */
export function ActionPolicies({ spec, state }: { spec: FieldSpec; state: FieldState }) {
  const hosts = list(useLive('hosts').data?.hosts);
  const layer = state.layer;
  const policies = (layer?.inherits ? {} : parsePolicies(state.value)) ?? {};
  const inherited = (layer && parsePolicies(layer.inherited)) ?? {};
  const names = actionPolicyNames(hosts, { ...inherited, ...(parsePolicies(state.stored) ?? {}), ...policies });

  const set = (name: string, policy: Policy | undefined) => {
    const next = { ...policies };
    if (policy === undefined) Reflect.deleteProperty(next, name);
    else next[name] = policy;
    if (layer && Object.keys(next).length === 0) layer.inherit();
    else state.set(policiesText(next));
  };

  return (
    <div role="group" aria-label={spec.label} className="flex flex-col gap-2 py-4">
      {names.length === 0 ? (
        <p className="text-xs/5 text-muted">No host reports an action.</p>
      ) : (
        <ul className="flex flex-col">
          {names.map(name => (
            <li key={name}>
              <TreeRow depth={0} name={<span className="font-mono text-xs/5 font-medium">{name}</span>}>
                {layer ? (
                  <InheritField
                    label={`Policy of the action ${name}`}
                    own={policies[name]}
                    inherited={inherited[name] ?? 'manual'}
                    chain={`inherits the global policy: ${inherited[name] ?? 'manual'}`}
                    choices={POLICY_CHOICES}
                    disabled={state.disabled}
                    reason={state.reason}
                    onChange={p => {
                      set(name, p);
                    }}
                  />
                ) : (
                  <PolicySwitch
                    label={`Policy of the action ${name}`}
                    value={policies[name] ?? 'manual'}
                    disabled={state.disabled}
                    reason={state.reason}
                    onChange={p => {
                      set(name, p);
                    }}
                  />
                )}
              </TreeRow>
            </li>
          ))}
        </ul>
      )}
      <TreeMarks fields={[{ spec, state }]} />
    </div>
  );
}
