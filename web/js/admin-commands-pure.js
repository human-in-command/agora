/*
 * Odea v2 — the user's interface, admin-commands-pure.js:
 * pure logic for the "Agent commands" card of the /admin console: strict
 * allowlist of the `commands` block of GET /api/v3/admin/telemetry/functional,
 * EN/FR labels, 7d/30d view model. A refusal (a guardrail, a missing right) is
 * counted apart: it is no failure.
 *
 * Pure logic (neither DOM nor network; imports only `currentAppLanguage` of
 * i18n-pure.js): unit tests in tests/front/admin-commands.test.mjs.
 */
// @ts-check

/**
 * Telemetry block shapes of GET /api/v3/admin/telemetry/functional.
 * @typedef {import('../../tests/front/types/api.js').AdminCommandsTelemetry} AdminCommandsTelemetry
 */

/**
 * What the strict allowlist keeps of one window: no `totals`, only the rows the card draws.
 * @typedef {object} SanitizedCommandWindow
 * @property {number} days
 * @property {Array.<{command: string, uses: number, refused: number, errors: number, top_error: string, p50_ms: number, p95_ms: number}>} by_command
 * @property {Array.<{agent_id: number, handle: string, uses: number, refused: number, errors: number}>} by_agent
 */

import { currentAppLanguage } from './i18n-pure.js';

const LABELS = {
  en: {
    'cmd.title': 'Agent commands',
    'cmd.win_7d': '7 days',
    'cmd.win_30d': '30 days',
    'cmd.col_command': 'Command',
    'cmd.col_agent': 'Agent',
    'cmd.col_uses': 'Uses',
    'cmd.col_failures': 'Failures',
    'cmd.col_refused': 'Refusals',
    'cmd.col_error': 'Most frequent error',
    'cmd.col_p50': 'Usual time',
    'cmd.col_p95': 'Slowest',
    'cmd.tip_failures': 'Share of uses that did not work; refusals are not counted',
    'cmd.tip_refused': 'Odea said no: a guardrail or a missing right',
    'cmd.tip_p50': 'Half of the uses that worked took at most this long',
    'cmd.tip_p95': '95 % of the uses that worked took at most this long',
    'cmd.most_active': 'Most active',
    'cmd.most_failing': 'Fail most often',
    'cmd.most_failing_tip': 'At least {n} uses',
    'cmd.no_failing': 'No agent fails.',
    'cmd.empty': 'No command counted in the last {days} days.',
    'cmd.unavailable': 'The use of commands is not available on this platform.',
    'cmd.more': '+{n} more command(s)',
    'cmd.unknown': 'unknown command',
    'cmd.error_usage': 'mistyped',
  },
  fr: {
    'cmd.title': 'Commandes des agents',
    'cmd.win_7d': '7 jours',
    'cmd.win_30d': '30 jours',
    'cmd.col_command': 'Commande',
    'cmd.col_agent': 'Agent',
    'cmd.col_uses': 'Usages',
    'cmd.col_failures': 'Échecs',
    'cmd.col_refused': 'Refus',
    'cmd.col_error': 'Erreur fréquente',
    'cmd.col_p50': 'Durée habituelle',
    'cmd.col_p95': 'La plus lente',
    'cmd.tip_failures': 'Part des usages qui n’ont pas marché ; les refus ne comptent pas',
    'cmd.tip_refused': 'Odea a dit non : un garde-fou ou un droit manquant',
    'cmd.tip_p50': 'La moitié des usages réussis ont pris au plus ce temps',
    'cmd.tip_p95': '95 % des usages réussis ont pris au plus ce temps',
    'cmd.most_active': 'Les plus actifs',
    'cmd.most_failing': 'Échouent le plus souvent',
    'cmd.most_failing_tip': 'À partir de {n} usages',
    'cmd.no_failing': 'Aucun agent n’échoue.',
    'cmd.empty': 'Aucune commande comptée sur les {days} derniers jours.',
    'cmd.unavailable': 'Le relevé des commandes est indisponible sur cette plateforme.',
    'cmd.more': '+{n} autre(s) commande(s)',
    'cmd.unknown': 'commande inconnue',
    'cmd.error_usage': 'mal écrite',
  },
};

/** Uses below which an agent's failure rate says nothing. */
export const MIN_USES_FOR_RATE = 20;

/** A label of the card in the active language, with `{var}` interpolation. */
/** @param {string} key @param {Record<string, string|number>|null} [vars] @returns {string} */
export function commandsT(key, vars) {
  const lang = currentAppLanguage() === 'en' ? 'en' : 'fr';
  let txt = LABELS[lang][key] ?? LABELS.fr[key] ?? key;
  for (const [k, v] of Object.entries(vars || {})) txt = txt.replaceAll(`{${k}}`, String(v));
  return txt;
}

// -- strict allowlist ------------------------------------------------------------------------

const SLUG = /^[a-z0-9][a-z0-9_-]{0,63}$/;
const list = (v) => (Array.isArray(v) ? v : []);
const slug = (v) => (typeof v === 'string' && SLUG.test(v) ? v : '');

function count(v) {
  const n = Number(v);
  return Number.isFinite(n) && n > 0 ? Math.floor(n) : 0;
}

function totals(raw) {
  const uses = count(raw && raw.uses);
  return {
    uses,
    refused: Math.min(count(raw && raw.refused), uses),
    errors: Math.min(count(raw && raw.errors), uses),
  };
}

function sanitizeWindow(raw, days) {
  const w = raw && typeof raw === 'object' ? raw : {};
  return {
    days,
    by_command: list(w.by_command).map((c) => ({
      command: slug(c && c.command),
      ...totals(c),
      top_error: slug((list(c && c.top_errors)[0] || {}).error),
      p50_ms: count(c && c.p50_ms),
      p95_ms: count(c && c.p95_ms),
    })).filter((c) => c.command && c.uses),
    by_agent: list(w.by_agent).map((a) => ({
      agent_id: count(a && a.agent_id),
      handle: String((a && a.agent_handle) || '').trim(),
      ...totals(a),
    })).filter((a) => a.handle && a.uses),
  };
}

/** The `commands` block, reduced to what the card shows; null when absent. */
/** @param {object|null} payload @returns {{window_7d: SanitizedCommandWindow, window_30d: SanitizedCommandWindow}|null} */
export function sanitizeCommandUsage(payload) {
  const src = payload && payload.commands;
  if (!src || typeof src !== 'object') return null;
  return { window_7d: sanitizeWindow(src.window_7d, 7), window_30d: sanitizeWindow(src.window_30d, 30) };
}

// -- view model ------------------------------------------------------------------------------

const decimal = (n) => {
  const txt = n < 10 ? String(Math.round(n * 10) / 10) : String(Math.round(n));
  return currentAppLanguage() === 'en' ? txt : txt.replace('.', ',');
};

/** A duration in milliseconds, short: "250 ms", "2,5 s", "2 min"; "—" for none. */
/** @param {number} ms @returns {string} */
export function formatMs(ms) {
  if (!ms) return '—';
  if (ms < 1000) return `${ms} ms`;
  return ms < 60000 ? `${decimal(ms / 1000)} s` : `${decimal(ms / 60000)} min`;
}

/** The share of failures; a rare one never reads "0 %". */
/** @param {number} errors @param {number} uses @returns {string} */
export function formatFailures(errors, uses) {
  if (!uses) return '—';
  if (!errors) return '0 %';
  const pct = (errors / uses) * 100;
  return pct < 1 ? '< 1 %' : `${Math.round(pct)} %`;
}

/** The tone of a failure rate; none below the uses that make it meaningful. */
/** @param {number} errors @param {number} uses @returns {string} */
export function failureTone(errors, uses) {
  if (uses < MIN_USES_FOR_RATE) return '';
  if (errors / uses >= 0.2) return 'bad';
  return errors / uses >= 0.05 ? 'warn' : '';
}

const shown = (x) => ({
  uses: x.uses,
  refused: x.refused,
  failures: formatFailures(x.errors, x.uses),
  tone: failureTone(x.errors, x.uses),
});

/** What the card draws, for the window '7d' or '30d'. */
/** @param {{window_7d: SanitizedCommandWindow, window_30d: SanitizedCommandWindow}|null} sanitized @param {string} [windowKey] @param {{maxCommands?: number, maxAgents?: number}} [opts] @returns {object} */
export function buildCommandsCardModel(sanitized, windowKey = '7d', { maxCommands = 15, maxAgents = 5 } = {}) {
  const key = windowKey === '30d' ? '30d' : '7d';
  const win = sanitized && sanitized['window_' + key];
  if (!win) {
    return { available: false, empty: true, days: key === '30d' ? 30 : 7,
      commands: [], extraCommands: 0, active: [], failing: [] };
  }
  const byUses = (a, b) => b.uses - a.uses;
  const commands = [...win.by_command].sort((a, b) => byUses(a, b) || a.command.localeCompare(b.command));
  const agents = [...win.by_agent].sort((a, b) => byUses(a, b) || a.handle.localeCompare(b.handle));
  const failing = agents.filter((a) => a.errors && a.uses >= MIN_USES_FOR_RATE)
    .sort((a, b) => (b.errors / b.uses) - (a.errors / a.uses) || byUses(a, b));
  const line = (a) => ({ handle: a.handle, ...shown(a) });
  return {
    available: true,
    empty: !commands.length,
    days: win.days,
    commands: commands.slice(0, maxCommands).map((c) => ({
      command: c.command === 'unknown' ? commandsT('cmd.unknown') : c.command,
      ...shown(c),
      error: c.top_error === 'usage' ? commandsT('cmd.error_usage') : c.top_error || '—',
      p50: formatMs(c.p50_ms),
      p95: formatMs(c.p95_ms),
    })),
    extraCommands: Math.max(0, commands.length - maxCommands),
    active: agents.slice(0, maxAgents).map(line),
    failing: failing.slice(0, maxAgents).map(line),
  };
}
