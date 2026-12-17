// @ts-check

/*
 * Odea v2 — spawn-refusal-pure.js: pure rendering of the launch refusals and
 * failures a thread shows (spawn_refused, enriched launch_failed). The reason
 * of an owner's tool decision arrives as a code with the tool and the machine
 * as data (#971); the sentence is written here, in the interface's language.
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
  const toolModel = tool && model ? `${tool}/${model}` : (tool || model);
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
  if (code === 'tool_to_confirm' || code === 'tool_excluded') {
    return tp(`ev.${code}`, { outil: d.tool || '', machine: d.machine || '' });
  }
  return reason;
}

export function renderSpawnRefusal(d) {
  const isEn = currentAppLanguage() === 'en';
  const headline = formatSpawnRefusalHeadline(d);
  const reason = failureReason(d);
  const texte = reason ? (isEn ? `${headline}: ${reason}` : `${headline} : ${reason}`) : headline;
  return { famille: 'echec', ton: 'warn', qui: null, texte };
}

export function isStructuredSpawnRefusal(event, d) {
  if (event === 'spawn_refused') return true;
  return event === 'launch_failed' && (d.kind === 'spawn_refused' || !!(d.role || d.tool || d.model));
}
