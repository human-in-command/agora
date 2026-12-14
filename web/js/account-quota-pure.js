/* Shared, DOM-free account and quota rules for the front end. */

import { providerName } from './outils.js';

export const QUOTA_LEVEL_THRESHOLDS = Object.freeze({ orange: 70, darkOrange: 85 });

export function isLocalAccount(account) {
  return !!account && (account.type === 'local' || account.billing_tier === 'local');
}

export function filterOrphanAccounts(accounts) {
  const all = Array.isArray(accounts) ? accounts : [];
  const boundProviders = new Set(all.filter((c) => c && c.suspended !== true
    && ((c.machines || []).length > 0 || (c.installations || []).length > 0)).map((c) => c.provider));
  if (!boundProviders.size) return all;
  return all.filter((c) => !(c && boundProviders.has(c.provider) && c.suspended !== true
    && (c.machines || []).length === 0 && (c.installations || []).length === 0));
}

export function canonicalAccountName(account, all = []) {
  if (!account) return '';
  const provider = String(account.provider || '').toLowerCase();
  const knownProvider = providerName(provider);
  let name = isLocalAccount(account)
    ? account.label || account.provider_label || account.provider || ''
    : knownProvider !== provider ? knownProvider
      : account.provider_label || account.label || account.provider || '';
  name = String(name || '').trim();
  const duplicates = (all || []).filter((c) => c && c.provider === account.provider);
  if (duplicates.length > 1 && account.label && !isLocalAccount(account)) name += ` · ${account.label}`;
  return name;
}

export function quotaLevelTier(value) {
  const n = Number(value);
  if (!Number.isFinite(n)) return 'bas';
  return n >= QUOTA_LEVEL_THRESHOLDS.darkOrange ? 'haut'
    : n >= QUOTA_LEVEL_THRESHOLDS.orange ? 'moyen' : 'bas';
}

export function quotaGaugeClass(value) {
  return quotaLevelTier(value);
}

export const QUOTA_WINDOW_KEYS = Object.freeze({
  '5h': 'machines.window_5h', day: 'machines.window_day', jour: 'machines.window_day',
  week: 'machines.week', semaine: 'machines.week', cycle: 'machines.month', month: 'machines.month',
});
export const QUOTA_RELIABILITY_KEYS = Object.freeze({
  official: 'machines.reliability_official', observed: 'machines.reliability_observed',
  assumed: 'machines.reliability_assumed',
});
