// @ts-check
/*
 * Odea v2 — machines-accounts-pure.js: the accounts of the Subscriptions screen: the scopes of their quota rows, the accounts to show, the unmeasured quota, the owner's toggles and marks, the labels of a reliability and of a machine state. It reads nothing of the other machine modules: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

import { tn, tp } from './i18n-pure.js';
import { groupByScope, QUOTA_ABSENT_CODES, scopeLabel } from './plan-metering.js';
import { filterOrphanAccounts, isLocalAccount, QUOTA_RELIABILITY_KEYS } from './account-quota-pure.js';

/** Groups an account's quota rows by scope, each with its localized label. */
export function accountQuotaScopes(quotas) {
  return groupByScope(quotas).map(({ scope, quotas: items }) => ({
    scope,
    label: scopeLabel(scope),
    quotas: items,
  }));
}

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
 * Per-account toggle for automatic selection on unmeasured free accounts:
 * wired to POST /api/v3/ui/tool-accounts/{id}/auto-pick. Paid accounts never
 * use auto_pick (they require measured quotas), so the toggle is hidden on paid
 * and local accounts while remaining visible on unmeasured free accounts to
 * allow opting out (`excluded`).
 */
export function accountAutoPickToggle(c) {
  const effectiveTier = String(c?.effective_billing_tier || c?.billing_tier || '').trim().toLowerCase();
  const visible = !isLocalAccount(c) && quotaUnmeasured(c) && effectiveTier === 'free';
  const autoPick = c?.auto_pick === true;
  const compte = c?.label || c?.provider_label || c?.provider || '';
  return {
    visible,
    autoPick,
    next: !autoPick,
    label: `${autoPick ? '✓' : '+'} ${tp('abonnements.auto_pick')}`,
    ariaLabel: tp('abonnements.auto_pick_aria', { compte }),
    tip: tp(autoPick ? 'abonnements.auto_pick_on_tip' : 'abonnements.auto_pick_off_tip'),
    cssClass: autoPick ? 'cp-mark cp-autopick on' : 'cp-mark cp-autopick',
  };
}

/**
 * Per-account manual-only toggle: accounts are eligible for automatic arbitration by
 * default unless the owner explicitly sets `manual_only: true`.
 */
export function accountManualOnlyToggle(c) {
  const manualOnly = c?.manual_only === true;
  const label = c?.label || c?.provider_label || c?.provider || '';
  return {
    manualOnly,
    next: !manualOnly,
    label: tp(manualOnly ? 'machines.manual_only_on' : 'machines.manual_only_off'),
    ariaLabel: tp(manualOnly ? 'machines.manual_only_disable_aria' : 'machines.manual_only_enable_aria', { compte: label }),
    tip: tp(manualOnly ? 'machines.manual_only_on_tip' : 'machines.manual_only_off_tip'),
    cssClass: manualOnly ? 'cp-manual on' : 'cp-manual',
  };
}

/**
 * Provider suspension toggle shown on each account card (#121): suspension holds for the
 * whole provider (every card of that provider shows it), and a suspended provider is never
 * used by Odea, neither by arbitration nor by an explicit --tool / --model, until the
 * owner resumes it.
 */
export function accountSuspendToggle(c) {
  const suspended = c?.suspended === true;
  const fournisseur = c?.provider_label || c?.provider || c?.label || '';
  return {
    suspended,
    next: !suspended,
    label: tp(suspended ? 'machines.suspended_on' : 'machines.suspended_off', { fournisseur }),
    ariaLabel: tp(suspended ? 'machines.suspended_resume_aria' : 'machines.suspended_suspend_aria', { fournisseur }),
    tip: tp(suspended ? 'machines.suspended_on_tip' : 'machines.suspended_off_tip', { fournisseur }),
    cssClass: suspended ? 'cp-suspend on' : 'cp-suspend',
  };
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
