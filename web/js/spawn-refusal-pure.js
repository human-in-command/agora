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
import { formatDateTime } from './formats-pure.js';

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

/** The exhausted-subscription sentence (#912, #1039): label/tool as data, remedy included. */
export function exhaustedFailureText(d) {
  const main = tp('ev.account_exhausted', { label: String(d.label || d.provider || '').trim(), outil: String(d.tool || '').trim() });
  const reset = d.resets_at ? new Date(d.resets_at) : null;
  if (reset && Number.isFinite(reset.getTime())) {
    return `${main} ${tp('ev.account_exhausted_reset', { reset: formatDateTime(reset, currentAppLanguage()) })}`;
  }
  return main;
}

/** The cause of a failure, then what to do when Odea knows it. */
export function failureReason(d) {
  const reason = String(d.reason || d.raison || '').trim();
  if (d.sign_in) {
    const what = tp('ev.sign_in_again', { outil: d.tool || '', suite: d.machine ? tp('ev.on_machine', { machine: d.machine }) : '' });
    return reason ? `${reason}. ${what}` : what;
  }
  // A known launch refusal: the sentence comes from the code, with its facts
  // as data and the remedy in the interface language (#1039); the raw reason
  // stays only for a code the interface does not know.
  const code = String(d.reason_code || '').trim();
  if (code === 'tool_to_confirm' || code === 'tool_excluded' || code === 'no_usable_model') {
    return tp(`ev.${code}`, { outil: d.tool || '', machine: d.machine || '' });
  }
  if (code === 'repository_needs_approval' || code === 'repository_not_approved') {
    return tp('ev.repository_needs_approval', {
      repository: String(d.repository || d.path || '').trim(),
      machine: d.machine || '', outil: d.tool || '',
    });
  }
  if (code === 'account_exhausted') return exhaustedFailureText(d);
  return reason;
}

/**
 * The interface-language sentence (with remedy) of a synchronous launch
 * refusal, from its code and structured details; null when the code is not
 * one the interface translates (#1039). `err`: the `api()` error
 * (`{status, body}`); `body`: what was sent (`machine`, `tool`, `repository`).
 */
export function launchRefusalText(err, body) {
  const b = err && err.body;
  if (!b) return null;
  const code = String(b.error || b.reason_code || '').trim();
  const sent = body || {};
  const val = (...keys) => {
    for (const k of keys) { if (b[k]) return String(b[k]); if (sent[k]) return String(sent[k]); }
    return '';
  };
  if (code === 'repository_needs_approval' || code === 'repository_not_approved') {
    return tp('ev.repository_needs_approval', {
      repository: val('path', 'repository', 'folder'),
      machine: val('machine'), outil: val('tool'),
    });
  }
  if (code === 'tool_to_confirm' || code === 'tool_excluded' || code === 'no_usable_model') {
    return tp(`ev.${code}`, { outil: val('tool'), machine: val('machine') });
  }
  if (code === 'account_exhausted') {
    return exhaustedFailureText({ label: val('label', 'provider'), tool: val('tool'), resets_at: b.resets_at || '' });
  }
  return null;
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
