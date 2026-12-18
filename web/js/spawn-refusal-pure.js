// @ts-check

/*
 * Odea v2 — spawn-refusal-pure.js: pure rendering of the launch refusals and
 * failures a thread shows (spawn_refused, enriched launch_failed). The reason
 * of an owner's tool decision, or of a launch with no usable model, arrives as
 * a code with the tool and the machine as data (#971); the sentence is written here, in the interface's language.
 * Any other reason is shown as received.
 *
 * Pure logic (neither DOM nor network).
 */

import { currentAppLanguage, tp } from './i18n-pure.js';

export function formatSpawnRefusalHeadline(d) {
  const isEn = currentAppLanguage() === 'en';
  const failed = d.state === 'failed';
  const role = String(d.role || '').trim();
  const machine = String(d.machine || '').trim();
  const tool = String(d.tool || '').trim();
  const model = String(d.model || '').trim();
  // A model already qualified by the tool's own provider (`opencode/muse…`) is not prefixed again.
  const toolModel = tool && model && !model.startsWith(`${tool}/`) ? `${tool}/${model}` : (model || tool);
  let headline = isEn
    ? (role ? `Spawn ${failed ? 'failed' : 'refused'} for "${role}"` : `Spawn ${failed ? 'failed' : 'refused'}`)
    : `Lancement ${failed ? 'échoué' : 'refusé'}${role ? ` pour « ${role} »` : ''}`;
  if (machine) headline += isEn ? ` on ${machine}` : ` sur ${machine}`;
  if (toolModel) headline += ` (${toolModel})`;
  return headline;
}

/** The cause of a failure, then what to do when Odea knows it. */
export function failureReason(d) {
  const reason = String(d.reason || d.raison || '').trim();
  if (d.sign_in) {
    const what = tp('ev.sign_in_again', { outil: d.tool || '', suite: d.machine ? tp('ev.on_machine', { machine: d.machine }) : '' });
    return reason ? `${reason}. ${what}` : what;
  }
  // A tool the owner keeps out: the sentence comes from the code, with the
  // tool and the machine as data; the raw reason stays for any other case.
  const code = String(d.reason_code || '').trim();
  if (code === 'tool_to_confirm' || code === 'tool_excluded' || code === 'no_usable_model') {
    return tp(`ev.${code}`, { outil: d.tool || '', machine: d.machine || '' });
  }
  return reason;
}

/**
 * #1007: the refusals a launch chain collected before its start or its final failure,
 * rendered as a list ("grok a refusé : quota exhausted"), or '' when there are none.
 */
export function chainRefusalList(d) {
  const refusals = d && Array.isArray(d.refusals) ? d.refusals : [];
  return refusals
    .map((r) => r && (r.label || r.provider)
      ? tp('ev.chain_refused', { qui: String(r.label || r.provider).trim(), raison: String(r.cause || '').trim() })
      : '')
    .filter(Boolean)
    .join(', ');
}

export function renderSpawnRefusal(d) {
  const isEn = currentAppLanguage() === 'en';
  const headline = formatSpawnRefusalHeadline(d);
  let reason = failureReason(d);
  // A chain's final failure also lists what was refused before (#1007 B).
  const refusals = chainRefusalList(d);
  if (refusals) reason = reason ? `${reason}. ${tp('ev.chain_failures', { liste: refusals })}` : tp('ev.chain_failures', { liste: refusals });
  const texte = reason ? (isEn ? `${headline}: ${reason}` : `${headline} : ${reason}`) : headline;
  return { famille: 'echec', ton: 'warn', qui: null, texte };
}

export function isStructuredSpawnRefusal(event, d) {
  if (event === 'spawn_refused') return true;
  return event === 'launch_failed' && (d.kind === 'spawn_refused' || !!(d.role || d.tool || d.model));
}
