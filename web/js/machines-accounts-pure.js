// @ts-check
/*
 * Odea v2 — machines-accounts-pure.js: the accounts of the Subscriptions screen: the scopes of their quota rows, the accounts to show, the unmeasured quota, the owner's toggles and marks, the labels of a reliability and of a machine state. It reads nothing of the other machine modules: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

import { tn, tp } from './i18n-pure.js';
import { QUOTA_ABSENT_CODES } from './plan-metering.js';
import { filterOrphanAccounts, isLocalAccount, QUOTA_RELIABILITY_KEYS } from './account-quota-pure.js';

export { isLocalAccount };

/**
 * The accounts of the Subscriptions screen: every account of a provider whose filling the
 * server knows how to read (`filling_known`), every local provider account, and every
 * account that is really there even though nothing measures it — declared on a machine, read
 * once, or suspended: its owner sets its marks, its levels and its suspension on its card.
 * When a provider already has an active machine-bound account, unbound non-suspended orphan
 * rows for that provider are omitted even if they carry a quota or belong to a known provider,
 * so duplicate ghost cards do not appear while keeping database history intact.
 * Only a bare row stays out: declared on no machine, never read, not suspended (a provider
 * Odea never picks by itself and that has nothing to show). The only subscription of its
 * owner always shows.
 */
export function shownAccounts(accounts) {
  // An account nothing connects stays here, where its owner acts on it (#942).
  const deduped = filterOrphanAccounts(accounts, { keepUnconnectedSiblings: true });
  if (new Set(deduped.map((c) => c.provider)).size <= 1) return deduped;
  const known = new Set(deduped.filter((c) => c.filling_known !== false).map((c) => c.provider));
  return deduped.filter((c) => known.has(c.provider) || isLocalAccount(c)
    || (c.machines || []).length > 0 || (c.installations || []).length > 0
    || (c.quotas || []).length > 0 || c.suspended === true);
}

/**
 * An account Odea does not know how to fill (`filling_known` false) and that nothing ever
 * measured: its card says "quota not measured", a neutral line. A measured account whose
 * reading fails keeps its warning (`quota_readable`).
 */
export function quotaUnmeasured(c) {
  return !!c && c.filling_known === false && (c.quotas || []).length === 0;
}

/** Whether a machine entry of an account reports a real read failure. */
export function machineReadFailed(m) {
  return !!m && !!(m.error_code || m.error) && !QUOTA_ABSENT_CODES.has(m.error_code);
}

/**
 * The owner's marks on a subscription (#211): ZDR yes or no (clicking the mark in place
 * lifts it: not said), supervised by a company or not. Each button carries the body it
 * posts to `/ui/tool-accounts/{id}/marks`.
 */
export function accountMarkToggles(c) {
  const compte = c?.label || c?.provider_label || c?.provider || '';
  const zdr = c?.zdr === 'yes' ? 'yes' : 'no';
  const supervised = c?.supervised === true;
  const state = tp(`machines.zdr_mark_${zdr}`);
  const cssClass = (on) => (on ? 'cp-mark on' : 'cp-mark');
  return {
    zdrState: zdr,
    zdrTip: tp('machines.zdr_mark_tip', { etat: state }),
    zdr: ['yes', 'no'].map((value) => ({
      on: zdr === value,
      // A strict 2-state choice: clicking the active answer changes nothing.
      noopWhenOn: true,
      label: tp(`machines.${value}_word`),
      ariaLabel: tp('machines.zdr_mark_aria', { compte, valeur: tp(`machines.${value}_word`) }),
      cssClass: cssClass(zdr === value),
      body: { zdr: value },
    })),
    supervised: {
      on: supervised,
      label: `${supervised ? '✓' : '+'} ${tp('machines.supervised')}`,
      ariaLabel: tp('machines.supervised_aria', { compte }),
      tip: tp('machines.supervised_tip'),
      cssClass: cssClass(supervised),
      body: { supervised: !supervised },
    },
  };
}

// -- labels of the accounts and of the quotas
// -----------------------------------------------------------------------
//
// The tables carry keys, translated at use (`tp`): the interface language can change
// after module load. Read by the Machines screen (the name of an account in a machine's
// inventory, the reliability of a capability) and by the Subscriptions screen.

/** The reliability of a measure, in words; an unknown value is shown as served. */
const RELIABILITY = QUOTA_RELIABILITY_KEYS;
export const reliability = (f) => (RELIABILITY[f] ? tp(RELIABILITY[f]) : f);

/** The state of an account on a machine (the owner's choice), in words. */
const MACHINE_STATE = { detected: 'machines.inv_to_confirm', confirmed: 'machines.inv_confirmed', excluded: 'machines.inv_excluded' };
export const machineState = (e) => (MACHINE_STATE[e] ? tp(MACHINE_STATE[e]) : e);

/**
 * The line under the title of the Subscriptions screen: "3 accounts · 2 providers", or
 * that none is declared.
 */
export function subscriptionsSubtitle({ comptes: accounts = 0, fournisseurs: providers = 0 } = {}) {
  if (!accounts) return tp('abonnements.none');
  return [tn('abonnements.accounts', accounts), tn('abonnements.providers', providers)].join(' · ');
}
