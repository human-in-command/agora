/*
 * Agora v2 — the user's interface, access-pure.js:
 * the access of a thread. A thread is "Libre" (an agent of the account joins it on its own)
 * or "Sur invitation" (one only enters when invited). The word "ouvert" is never used here:
 * it already means a thread that is not finished.
 *
 * On the view of a thread, the server carries `access` ('free' | 'invitation', the effective
 * access), `access_editable` (bool) and `access_reason` (the reason in one sentence when it
 * cannot be changed); on a list row, `access` only. A server that does not send `access` yet
 * shows nothing.
 *
 * Pure logic, no imports (neither DOM nor network): unit tests in
 * tests/front/acces-50.test.mjs.
 */

const FREE = 'free';
const INVITATION = 'invitation';

/** The label of the pill, or null if the access is missing or unknown. */
import { tp } from './i18n-pure.js';
export function accessLabel(t) {
  const a = t && t.access;
  if (a === FREE) return tp('acc.open');
  if (a === INVITATION) return tp('acc.invite_only');
  return null;
}

/**
 * The tooltip of the pill: what the access means, then, if the server gave it and the access
 * cannot be changed, why.
 */
export function accessTooltip(t) {
  const a = t && t.access;
  if (a !== FREE && a !== INVITATION) return null;
  const base = a === FREE
    ? tp('acc.open_tip')
    : tp('acc.invite_tip');
  const reason = t.access_editable === true ? '' : String(t.access_reason || '').trim();
  return reason ? `${base} ${reason}` : base;
}

/**
 * The action offered in the ⋯ menu: `{cible, libelle, confirmation}`, or null when the
 * access is unknown or cannot be changed. Switching to "libre" opens an access: it asks for
 * a confirmation (`confirmation`, the text); switching to "invitation" asks for none
 * (`confirmation` null).
 */
export function accessAction(t) {
  if (!t || t.access_editable !== true) return null;
  if (t.access === FREE) {
    return { cible: INVITATION, libelle: tp('acc.to_invite'), confirmation: null };
  }
  if (t.access === INVITATION) {
    return { cible: FREE, libelle: tp('acc.to_open'),
      confirmation: tp('acc.to_open_confirm') };
  }
  return null;
}

/** The body of the PUT that changes the access. */
export function accessBody(target) {
  return { access: target === FREE ? FREE : INVITATION };
}
