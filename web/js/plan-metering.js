/*
 * Agora v2 — the user's interface, plan-metering.js:
 * the PURE logic of the plan indicator, without DOM or import, tested alone
 * (tests/front/forfaits-mesure.test.mjs): what is the last known measure of a provider, how
 * old it is, and why the current measure fails ("429"). A failing measure never makes the
 * gauge disappear: the last real figure stays, with its age and cause (nothing invented,
 * only what has been read is shown).
 * The trend too: which window the curve follows (the shortest one the provider measures),
 * the series of the last 24 h and the deltas of the last half hour, hour and day. And the
 * credit burned over 7 days, in percentage points per 4 h, read on the longest window (week,
 * or cycle for Cursor) so every subscription shares one scale; colors follow the consumed
 * level alone.
 *
 * Native ES module, no build tool.
 */

import { OUTILS as SHEETS, providerName } from './outils.js';
import { localizeServerText, tp } from './i18n-pure.js';
import { formatDecimal, formatInteger, formatPercent } from './formats-pure.js';
import { localAccountStatus } from './subscription-models-pure.js';

// A measure older than 60 min is old (30 min before): same threshold as the server
// (`services/capabilities/accounts.py`).
export const STALE_S = 60 * 60;
const FEN_ORDER = ['5h', 'week'];
export const SCOPE_ORDER = ['', 'gemini', 'claude-gpt', 'fable', 'opus', 'sonnet'];

const SCOPE_KEY = {
  '': 'machines.scope_all',
  fable: 'machines.scope_fable',
  gemini: 'machines.scope_gemini',
  'claude-gpt': 'machines.scope_claude_gpt',
  opus: 'machines.scope_opus',
  sonnet: 'machines.scope_sonnet',
};
const SCOPE_SHORT_KEY = {
  gemini: 'forfaits.scope_gemini_short',
  'claude-gpt': 'forfaits.scope_claude_gpt_short',
};

/** Normalizes a quota scope (`""` for account-wide limits). */
export function normalizeScope(scope) {
  return String(scope || '').trim().toLowerCase();
}

/** Display label of a quota scope (`short`: compact tag for the header). */
export function scopeLabel(scope, { short = false } = {}) {
  const sc = normalizeScope(scope);
  if (!sc) return short ? '' : tp(SCOPE_KEY['']);
  if (short && SCOPE_SHORT_KEY[sc]) return tp(SCOPE_SHORT_KEY[sc]);
  if (SCOPE_KEY[sc]) return tp(SCOPE_KEY[sc]);
  return sc.charAt(0).toUpperCase() + sc.slice(1);
}

function scopeRank(scope) {
  const i = SCOPE_ORDER.indexOf(scope);
  return i >= 0 ? i : SCOPE_ORDER.length;
}

function windowRank(win) {
  const i = FEN_ORDER.indexOf(win);
  return i >= 0 ? i : FEN_ORDER.length;
}

/** Comparator sorting quota rows by canonical scope order, then window order. */
export function compareQuotaOrder(a, b) {
  const sa = normalizeScope(a && a.scope), sb = normalizeScope(b && b.scope);
  if (sa !== sb) {
    const r = scopeRank(sa) - scopeRank(sb);
    return r !== 0 ? r : sa.localeCompare(sb);
  }
  const wa = String((a && a.window) || ''), wb = String((b && b.window) || '');
  const wr = windowRank(wa) - windowRank(wb);
  return wr !== 0 ? wr : wa.localeCompare(wb);
}

function time(iso) {
  if (!iso) return null;
  const t = Date.parse(String(iso).replace(/(\.\d{3})\d+/, '$1'));
  return Number.isNaN(t) ? null : t;
}

const CODEX_NO_RECENT_RATE_LIMIT_RE = /^no recent codex session rate limit reported$/i;
const QUOTA_ENDPOINT_MISSING_RE = /^(.+?) does not expose a quota endpoint(?: \(optional quota_url not configured\))?$/i;
const QUOTA_ENDPOINT_MISSING_FR_RE = /^(.+?) n['’]expose pas de point de terminaison de quota(?: \(url de quota facultative non configurée\))?$/i;
const QUOTA_READING_UNSUPPORTED_RE = /^(.+?) does not implement quota reading$/i;
const QUOTA_READING_UNSUPPORTED_FR_RE = /^(.+?) (?:ne lit pas le quota|ne prend pas en charge la lecture du quota)$/i;
const QUOTA_READING_METHOD_UNSUPPORTED_RE = /^(?:adapter (\S+) does not implement|l['’]adaptateur (\S+) n['’]impl[ée]mente pas) (?:lire_quotas|read_quotas)\(\)$/i;

function localizedKnownCause(reason, short) {
  const unsupportedMethod = reason.match(QUOTA_READING_METHOD_UNSUPPORTED_RE);
  if (unsupportedMethod) return tp(short ? 'forfaits.cause_quota_unmeasured_short' : 'forfaits.cause_quota_unmeasured',
    short ? undefined : { outil: unsupportedMethod[1] || unsupportedMethod[2] });
  const unsupported = reason.match(QUOTA_READING_UNSUPPORTED_RE) || reason.match(QUOTA_READING_UNSUPPORTED_FR_RE);
  if (unsupported) return tp(short ? 'forfaits.cause_quota_unmeasured_short' : 'forfaits.cause_quota_unmeasured',
    short ? undefined : { outil: unsupported[1] });
  const endpoint = reason.match(QUOTA_ENDPOINT_MISSING_RE) || reason.match(QUOTA_ENDPOINT_MISSING_FR_RE);
  if (endpoint) return tp(short ? 'forfaits.cause_quota_endpoint_short' : 'forfaits.cause_quota_endpoint',
    short ? undefined : { compte: endpoint[1] });
  if (/^(?:no machine reads this account|aucune machine ne lit ce compte)$/i.test(reason)) {
    return tp('srv.no_machine_reads_account');
  }
  const localized = localizeServerText(reason);
  return localized !== reason ? localized : null;
}

/**
 * Translates known connector quota-reading failure reasons into the active UI language
 * (`short: true` for the compact ribbon card/chip, `short: false` for tooltips and detail
 * popovers). Unknown technical reasons use a localized generic sentence, or null when empty.
 */
export function localizeCause(cause, { short = false } = {}) {
  const r = String(cause || '').trim();
  if (!r) return null;
  if (CODEX_NO_RECENT_RATE_LIMIT_RE.test(r)) {
    return tp(short ? 'forfaits.cause_codex_no_recent_short' : 'forfaits.cause_codex_no_recent');
  }
  const known = localizedKnownCause(r, short);
  if (known) return known;
  if (/\((\d{3})\)/.test(r) || /\bHTTP \d{3}\b/i.test(r)) return short ? shortCause(r) : r;
  if (/injoignable/i.test(r)) return tp('machines.unreachable');
  return tp(short ? 'forfaits.cause_unknown_short' : 'forfaits.cause_unknown');
}

/**
 * The short word of a failure cause, for the header: known localized reasons first, then the
 * HTTP code when there is one ("429", "401"), or localized generic text for unknown causes.
 * null if nothing is said.
 */
export function shortCause(cause) {
  const r = String(cause || '').trim();
  if (!r) return null;
  if (CODEX_NO_RECENT_RATE_LIMIT_RE.test(r)) return tp('forfaits.cause_codex_no_recent_short');
  const known = localizedKnownCause(r, true);
  if (known) return known;
  const http = /\((\d{3})\)/.exec(r) || /\bHTTP (\d{3})\b/.exec(r);
  if (http) return http[1];
  if (/injoignable/.test(r)) return tp('machines.unreachable');
  return tp('forfaits.cause_unknown_short');
}

/**
 * The reason why an account's measure fails, or null: reading the account is said
 * impossible, or all machines that read it are in error (the most recent one prevails). A
 * machine that still measures = no failure. `perimee`: the measure is old, no machine
 * measures anymore; a machine without error only deferred its read (another machine, or the
 * shared backoff after a 429, reserves it): the last error told by a machine remains the
 * cause.
 */
export function accountCause(c, stale = false) {
  const ql = c.quota_readable;
  if (ql && ql.state === 'no' && ql.reason) return ql.reason;
  const machines = (c.machines || []).filter((p) => stale ? p.error : true);
  if (!machines.length || !machines.every((p) => p.error)) return null;
  const recent = machines.reduce((a, b) =>
    String(b.seen_at || '') > String(a.seen_at || '') ? b : a);
  return recent.error;
}

function quotaOrderValue(q) {
  if (!q) return -1;
  if (q.unit === 'amount') return Number(q.utilization ?? -1);
  const pct = quotaPercent(q);
  return pct != null ? pct : -1;
}

/**
 * Whether measure `q` prevails over `cur` for the same window: the more recent reading wins;
 * read at the same time (one provider reports several quota scopes, e.g. Gemini models and
 * Claude/GPT models), the most used one wins, since it is the one that binds first.
 */
export function prevails(q, cur) {
  if (!cur) return true;
  const a = String(q.measured_at || ''), b = String(cur.measured_at || '');
  if (a !== b) return a > b;
  return quotaOrderValue(q) > quotaOrderValue(cur);
}

/**
 * Per `(scope, window)`, the last known measure (two accounts of the same provider: the most
 * recent reading prevails, as in the database), ordered by scope then window (`5h`, `week`,
 * others). Removes nothing: a measure failing now keeps its last real value.
 */
export function measureLast(cs) {
  const byKey = new Map();
  for (const c of cs) for (const q of c.quotas || []) {
    const key = `${normalizeScope(q.scope)}\0${q.window}`;
    const cur = byKey.get(key);
    if (prevails(q, cur)) byKey.set(key, q);
  }
  return [...byKey.values()].sort(compareQuotaOrder);
}

// A window the provider no longer returns: its last measure lags more than 6 h behind the
// freshest of the block. Anthropic removed the 5 h window of Ultra accounts: its gauge
// stayed frozen at 0%.
const GONE_S = 6 * 3600;

/**
 * Groups quota rows by normalized scope in canonical order (`""` first, then known model
 * families), keeping windows ordered (`5h`, `week`, others) inside each group.
 */
export function groupByScope(qs) {
  const byScope = new Map();
  for (const q of [...(qs || [])].sort(compareQuotaOrder)) {
    const sc = normalizeScope(q.scope);
    if (!byScope.has(sc)) byScope.set(sc, []);
    byScope.get(sc).push(q);
  }
  return [...byScope.entries()].map(([scope, quotas]) => ({ scope, quotas }));
}

/**
 * The windows shown in the header (grouped by scope), and the freshest of them (it tells the
 * age of the whole block). A vanished window (GONE_S) is no longer shown; a measure failing
 * entirely keeps its gauges.
 */
export function shownWindows(cs) {
  const allOnes = measureLast(cs);
  const tMax = Math.max(...allOnes.map((q) => time(q.measured_at) ?? -Infinity));
  const qs = allOnes.filter((q) => {
    const t = time(q.measured_at);
    return t == null || (tMax - t) / 1000 <= GONE_S;
  });
  if (!qs.length) return { qs, montrees: [], groupes: [], fraiche: null };
  const groups = groupByScope(qs).map(({ scope, quotas }) => {
    const main = quotas.filter((q) => FEN_ORDER.includes(q.window));
    return { scope, quotas: main.length ? main : [quotas[0]] };
  });
  const shown = groups.flatMap((g) => g.quotas);
  const fresh = shown.reduce((a, b) =>
    String(b.measured_at || '') > String(a.measured_at || '') ? b : a);
  return { qs, montrees: shown, groupes: groups, fraiche: fresh };
}

/**
 * The primary scope of a provider: an explicit `primary_scope` declared on an account when
 * present in `shownWindows`, otherwise account-wide (`""`) when present, otherwise the first
 * scope in canonical `SCOPE_ORDER` (e.g. `gemini` before `claude-gpt`). Secondary scopes
 * remain visible in the detail sheet, without masking the primary quota.
 */
export function mainScope(cs) {
  const { groupes } = shownWindows(cs);
  if (!groupes.length) return '';
  const explicit = (cs || []).map((c) => c && c.primary_scope).find((s) => s != null && String(s).trim() !== '');
  if (explicit != null) {
    const norm = normalizeScope(explicit);
    if (groupes.some((g) => normalizeScope(g.scope) === norm)) return norm;
  }
  return groupes[0].scope;
}

/**
 * The state of a provider's block at instant `now` (ms): the age of its measure, whether it
 * is stale, the short cause of the current failure (that of the account carrying the
 * displayed measure), and `degrade`: the gauge shows a value that is no longer current, so
 * age and cause must then be visible.
 */
export function blockState(cs, now) {
  const { fraiche: fresh } = shownWindows(cs);
  if (!fresh) return { ageS: null, perimee: false, cause: null, causeDetail: null, quotaUnreadable: false, degrade: false };
  const t = time(fresh.measured_at);
  const ageS = t == null ? null : (now - t) / 1000;
  const stale = ageS != null && ageS > STALE_S;
  const carrier = cs.find((c) => (c.quotas || []).includes(fresh));
  const rawCause = carrier ? accountCause(carrier, stale) : null;
  const quotaUnreadable = !!(carrier && carrier.quota_readable && carrier.quota_readable.state === 'no'
    && rawCause === carrier.quota_readable.reason);
  const isCodexNoRecent = !!rawCause && CODEX_NO_RECENT_RATE_LIMIT_RE.test(String(rawCause).trim());
  const cause = isCodexNoRecent ? null : shortCause(rawCause);
  const causeDetail = rawCause ? localizeCause(rawCause) : null;
  return { ageS, perimee: stale, cause, causeDetail, quotaUnreadable,
    degrade: stale || cause != null || causeDetail != null };
}

// -- the trend -----------------------------------------------------------------------

// The request to the server covers two days + a margin: the 24 h delta compares the plan
// burned in the last 24 h to that of the previous 24 h (reference point at −48 h).
export const SINCE_HIST_MIN = 24 * 60;
export const REQUEST_HIST_MIN = 2 * SINCE_HIST_MIN + 60;

// The time windows, from shortest to longest: the trend follows the first one the provider
// measures. "solde…" does not belong: it is an amount, not a usage window; the provider
// cycle (Cursor, ~a month) comes after the week.
const TREND_ORDER = ['5h', 'week', 'cycle'];

/**
 * The shortest time window the provider measures on its primary scope (or an explicit
 * `scope`): the trend of the tile follows it (`5h` for GLM/Google, `week` for Anthropic,
 * `cycle` for Cursor). null if no time window is measured. With `now` (ms), a stale window
 * gives way to the next one.
 */
export function shortWindow(cs, now, scope = null) {
  const target = scope == null ? mainScope(cs, now) : normalizeScope(scope);
  const measured = new Set();
  const fresh = new Set();
  const collect = (filterScope) => {
    for (const c of cs) for (const q of c.quotas || []) {
      if (filterScope && normalizeScope(q.scope) !== target) continue;
      measured.add(q.window);
      const t = time(q.measured_at);
      if (now == null || (t != null && (now - t) / 1000 <= STALE_S)) fresh.add(q.window);
    }
  };
  collect(true);
  if (!measured.size) collect(false);
  return TREND_ORDER.find((f) => fresh.has(f))
    || TREND_ORDER.find((f) => measured.has(f)) || null;
}

/**
 * The series of a window of an account over the last `sinceMin` minutes (24 h by default),
 * from oldest to newest: measures actually received. When `scope` is passed (including `""`),
 * only measurements matching that scope are kept; when `scope` is omitted (null), simultaneous
 * measurements across scopes are merged by taking the highest utilization.
 */
export function windowSerie(account, hist, window, now, sinceMin = SINCE_HIST_MIN, scope = null) {
  if (!account || !hist || !window) return [];
  const cut = now - sinceMin * 60 * 1000;
  const wantScope = scope == null ? null : normalizeScope(scope);
  const seriesEntry = [];
  for (const m of hist.measurements || []) {
    const t = time(m.measured_at);
    if (m.tool_account_id !== account.id || m.window !== window || t == null || t < cut) continue;
    if (wantScope !== null && normalizeScope(m.scope) !== wantScope) continue;
    const last = seriesEntry[seriesEntry.length - 1];
    if (last && last.t === t) last.v = Math.max(last.v, m.utilization);
    else seriesEntry.push({ t, v: m.utilization });
  }
  return seriesEntry;
}

/**
 * Plan points burned between `serie[de]` and `serie[a]` inclusive: the sum of the increases
 * between consecutive measures; if a fixed block is reset between two measures (`v` falls
 * below half with more than a one-point gap), the new block counts what it burned from 0
 * (`serie[k].v`). A plain sliding decrease (`12,0 → 11,5`) adds nothing.
 */
export function betweenUsage(seriesEntry, of, a) {
  let s = 0;
  for (let k = of + 1; k <= a; k++) {
    const dv = seriesEntry[k].v - seriesEntry[k - 1].v;
    if (dv >= 0) s += dv;
    else if (seriesEntry[k - 1].v - seriesEntry[k].v > 1 && seriesEntry[k].v < seriesEntry[k - 1].v * 0.5)
      s += Math.max(0, seriesEntry[k].v);
  }
  return s;
}

/**
 * The points of a plan burned over the last `min` minutes. Null without a reading inside
 * the period and one near its start: nothing invented.
 */
export function windowBurn(seriesEntry, now, min) {
  const start = now - min * 60e3;
  let i = -1;
  while (i + 1 < seriesEntry.length && seriesEntry[i + 1].t <= start) i++;
  if (i < 0 || i === seriesEntry.length - 1 || start - seriesEntry[i].t > min * 30e3) return null;
  return betweenUsage(seriesEntry, i, seriesEntry.length - 1);
}

// -- the week's consumption ----------------------------------------------------------

// The consumption strip: 7 days in one-hour slices, the same bounds as the Network view,
// `since` at the very ceiling of the route (7 days, the retention of the per-minute table).
export const WEEK_MIN = 7 * 24 * 60;
export const SLICES_WEEK = 168;
export const DAYS_WEEK = 7;
// The drawing groups the hours (168 points would be unreadable at the tile size): one point
// every 4 h, 42 points over the week, readable; the hourly detail stays on hover.
export const AGG_WEEK = 4;

/**
 * The discreet marks of a curve of `nbSlices` hours, at zero height: the band of the last 24 h
 * (`bande24h`) and the thin daily ticks on the baseline (`coches`, with `recent` at −24 h
 * and `bord` at the ends).
 */
export function weekMarkers(nbSlices = SLICES_WEEK) {
  const strip24h = nbSlices > 24 ? { x: nbSlices - 24, largeur: 24 } : null;
  const checkedList = [];
  for (let j = 0; j * 24 <= nbSlices; j++) {
    const x = nbSlices - j * 24;
    checkedList.push({ x, recent: j === 1, bord: j === 0 || x === 0 });
  }
  return { bande24h: strip24h, coches: checkedList };
}

/**
 * The tool of a session → the provider of the tile; null: nothing to count (a human or an
 * application does not consume an AI plan). Cursor counts twice: its agents and its IDE draw
 * from the same group plan. Codex draws from OpenAI (`openai`, the name the study gives to
 * the machine provider, not yet written).
 * `fournisseur` of the tool sheet.
 */
const TOOL_PROVIDER = Object.fromEntries(Object.entries(SHEETS).filter(([, f]) => f.fournisseur)
  .map(([t, f]) => [t, f.fournisseur]));

/**
 * The tokens consumed per provider, slice by slice: from GET /api/v3/activity/history, the
 * very source of the strip of the Network view, whose slices are reused as they are (`n`
 * slices of `step_min` from `start`, the last partial). Each session contributes its input
 * and output tokens; a session without a plan tool does not count. Map provider → `n`
 * numbers (0 for empty slices). Stated limit: only sessions followed by Agora.
 */
export function tokensByProvider(hist, n = SLICES_WEEK) {
  const out = new Map();
  if (!hist || !Array.isArray(hist.sessions) || !(n > 0)) return out;
  const t0 = time(hist.start);
  const stepMs = (hist.step_min || 60) * 60 * 1000;
  if (t0 == null) return out;
  for (const s of hist.sessions) {
    const f = TOOL_PROVIDER[s.tool];
    if (!f) continue;
    const seriesEntry = out.get(f) || new Array(n).fill(0);
    for (const t of s.slices || []) {
      const dt = time(t.start);
      if (dt == null) continue;
      const i = Math.floor((dt - t0) / stepMs);
      if (i >= 0 && i < n) seriesEntry[i] += (t.input || 0) + (t.output || 0);
    }
    out.set(f, seriesEntry);
  }
  return out;
}

/**
 * The series summed by groups of `par` slices: the 168 hours of a week into 42 points of 4
 * h. An incomplete final group (series shorter than expected) is summed as it is; `par` ≤ 1
 * returns the series unchanged.
 */
export function aggregateBy(seriesEntry, by) {
  if (!(by > 1)) return seriesEntry;
  const out = [];
  for (let i = 0; i < seriesEntry.length; i += by) {
    let sum = 0;
    for (let j = i; j < Math.min(i + by, seriesEntry.length); j++) sum += seriesEntry[j] || 0;
    out.push(sum);
  }
  return out;
}

// The credit curve: 42 buckets of 4 h ending now, the same grid as the drawing.
export const BUCKETS_WEEK = SLICES_WEEK / AGG_WEEK;
export const BUCKET_WEEK_MS = AGG_WEEK * 3600 * 1000;

/**
 * Percentage points of one quota window burned per 4 h bucket over the last 7 days, read
 * from the quota history (GET /api/v3/ui/quotas/history). Each series is one account, one
 * scope and that window; the burn between two successive readings is the rise of
 * `utilization`, credited to the bucket of the later reading. A fall (the window was reset,
 * or a sliding window eased) restarts from the new value and counts nothing: never a
 * negative burn. When several series match (scopes, accounts), a bucket keeps the highest
 * burn, the most loaded one. A bucket holding no reading at all is null: a gap in the
 * readings is shown as a gap, never interpolated. `scope` (including `""`) keeps only that
 * scope. Returns null when no reading of the window falls in the 7 days.
 */
export function weekCreditBurn(accountIds, hist, window, nowMs,
                               { scope = null, buckets = BUCKETS_WEEK, bucketMs = BUCKET_WEEK_MS } = {}) {
  if (!hist || !window || nowMs == null || !(buckets > 0)) return null;
  const ids = new Set(accountIds || []);
  const wantScope = scope == null ? null : normalizeScope(scope);
  const start = nowMs - buckets * bucketMs;
  const series = new Map();
  for (const m of hist.measurements || []) {
    if (!ids.has(m.tool_account_id) || m.window !== window) continue;
    const sc = normalizeScope(m.scope);
    if (wantScope !== null && sc !== wantScope) continue;
    const t = time(m.measured_at);
    const v = Number(m.utilization);
    if (t == null || !Number.isFinite(v)) continue;
    const key = `${m.tool_account_id}|${sc}`;
    const list = series.get(key) || [];
    list.push({ t, v });
    series.set(key, list);
  }
  const out = new Array(buckets).fill(null);
  let any = false;
  for (const list of series.values()) {
    list.sort((a, b) => a.t - b.t);
    const burn = new Array(buckets).fill(null);
    for (let k = 0; k < list.length; k++) {
      const i = Math.floor((list[k].t - start) / bucketMs);
      if (i < 0 || i >= buckets) continue;
      const rise = k > 0 ? Math.max(0, list[k].v - list[k - 1].v) : 0;
      burn[i] = (burn[i] || 0) + rise;
    }
    for (let i = 0; i < buckets; i++) {
      if (burn[i] == null) continue;
      any = true;
      out[i] = out[i] == null ? burn[i] : Math.max(out[i], burn[i]);
    }
  }
  return any ? out : null;
}

/** Total and highest bucket of a credit curve (nulls skipped); null without a curve. */
export function creditCurveSummary(points) {
  if (!Array.isArray(points)) return null;
  let total = 0, peak = 0, seen = false;
  for (const v of points) {
    if (v == null || !Number.isFinite(v)) continue;
    seen = true;
    total += v;
    if (v > peak) peak = v;
  }
  return seen ? { total, peak } : null;
}

/**
 * One credit curve per scope of a subscription, for its detail sheet: `weekCreditBurn`
 * run per scope of `scopes` on the same `window`, each with its own total and peak —
 * every curve reads on its own scale, its peak written beside it. Scopes without a
 * readable curve are dropped; fewer than two left is not a multi-scope sheet: null.
 */
export function scopeCreditCurves(scopes, accountIds, hist, window, nowMs,
                                  { buckets = BUCKETS_WEEK, bucketMs = BUCKET_WEEK_MS } = {}) {
  const wanted = [...new Set((scopes || []).map((s) => normalizeScope(s)))].filter((s) => s != null);
  if (wanted.length < 2) return null;
  const out = [];
  for (const scope of wanted) {
    const points = weekCreditBurn(accountIds, hist, window, nowMs, { scope, buckets, bucketMs });
    const summary = points && creditCurveSummary(points);
    if (!summary) continue;
    out.push({ scope, points, total: summary.total, peak: summary.peak });
  }
  return out.length >= 2 ? out : null;
}

/**
 * Prepares stacked per-scope curves for the multi-scope detail sheet: preserves canonical
 * scope order, gives each curve its own vertical scale (`peak || 1`, never a shared peak
 * that would crush smaller scopes), normalizes readable buckets into `[0, 1]` ratios (gaps
 * stay null), and alternates the two color slots (`a`, `b`).
 */
export function stackedScopeCurves(curves) {
  if (!Array.isArray(curves) || !curves.length) return [];
  return curves.map((c, i) => {
    const peak = Number.isFinite(c.peak) && c.peak > 0 ? c.peak : 0;
    const scale = peak || 1;
    const points = Array.isArray(c.points) ? c.points : [];
    return {
      scope: c.scope,
      cls: i % 2 ? 'b' : 'a',
      peak,
      scale,
      points,
      ratios: points.map((v) => (v == null || !Number.isFinite(v) ? null : v / scale)),
    };
  });
}

/**
 * The abbreviation of a provider name for the phone header: the initial alone mixed up
 * "Claude", "GLM" and "Groupe". An acronym (capitals, 4 characters at most: "GLM") stays
 * whole; otherwise the first two letters ("Cl", "Gr").
 */
export function abbreviateName(name) {
  const n = String(name || '').trim();
  return /^[A-Z0-9]{1,4}$/.test(n) ? n : n.slice(0, 2);
}

/**
 * Display name for the header ribbon: "OpenRouter Free" for OpenRouter, "OpenCode Zen" for
 * the OpenCode subscription provider (distinct from the `opencode` CLI tool), the provider
 * label when the account label names an organization (e.g. enterprise Cursor), otherwise the
 * first word of the account label ("Claude", "GLM").
 */
export function ribbonDisplayName(c) {
  if (!c) return '';
  if (c.provider === 'openrouter') return 'OpenRouter Free';
  if (c.provider === 'opencode') return providerName('opencode');
  if (c.provider === 'cursor' && c.provider_label) return c.provider_label;
  return String(c.label || c.provider_label || c.provider || '').trim().split(/\s+/)[0];
}

// -- ribbon ordering, level tier, longest window & fold persistence ---------------

export const PLANS_FOLDED_KEY = 'agora.plans.folded';
export const DEFAULT_DAILY_REQUEST_LIMIT = 1000;
export const OPENROUTER_DAILY_LIMIT = DEFAULT_DAILY_REQUEST_LIMIT;
const WINDOW_LENGTH_RANK = { '5h': 1, jour: 2, day: 2, week: 3, semaine: 3, cycle: 4, month: 4 };
const TIER_SEVERITY = { stale: 0, open: 1, warm: 2, warn: 3, crit: 4, blocked: 5 };
const FREE_PLAN_RE = /^(?:free|trial|gratuit|essai)$/i;
export const BILLING_TIER_ORDER = Object.freeze(['local', 'free', 'paid']);
const BILLING_TIER_GROUP = { local: 0, free: 1, paid: 2 };
const BILLING_TIER_KEY = {
  local: 'forfaits.tier_local',
  free: 'forfaits.tier_free',
  paid: 'forfaits.tier_paid',
};

/**
 * Reads the persisted collapsed state of the header quota ribbon from storage.
 * Returns false on missing or unreadable storage.
 */
export function readPlansFolded(storage) {
  if (!storage || typeof storage.getItem !== 'function') return false;
  try {
    return storage.getItem(PLANS_FOLDED_KEY) === '1';
  } catch (e) {
    return false;
  }
}

/**
 * Persists the collapsed state of the header quota ribbon on the current device.
 * Returns true if written, false if storage is unavailable or refuses writes.
 */
export function writePlansFolded(storage, folded) {
  if (!storage || typeof storage.setItem !== 'function') return false;
  try {
    storage.setItem(PLANS_FOLDED_KEY, folded ? '1' : '0');
    return true;
  } catch (e) {
    return false;
  }
}

/** Total tokens consumed over the 7-day series of a provider (0 when untracked). */
export function weeklyTokenTotal(tokens) {
  if (!Array.isArray(tokens) || !tokens.length) return 0;
  let sum = 0;
  for (const v of tokens) {
    if (Number.isFinite(v) && v > 0) sum += v;
  }
  return sum;
}

function accountBillingTier(c) {
  if (!c) return 'paid';
  const tier = String(c.billing_tier || '').trim().toLowerCase();
  if (tier === 'local' || String(c.type || '').trim().toLowerCase() === 'local') return 'local';
  if (tier === 'free') return 'free';
  if (tier === 'paid') return 'paid';
  if (FREE_PLAN_RE.test(String(c.plan || '').trim())) return 'free';
  return 'paid';
}

/**
 * Billing tier of a provider's accounts (`'local'`, `'free'`, or `'paid'`), matching
 * Agora's automatic choice hierarchy (`Local -> Free -> Paid`).
 */
export function providerBillingTier(cs) {
  if (!Array.isArray(cs) || !cs.length) return 'paid';
  const tiers = cs.map(accountBillingTier);
  if (tiers.includes('local')) return 'local';
  if (tiers.every((t) => t === 'free')) return 'free';
  return 'paid';
}

/** Localized header-ribbon group tag for a billing tier (`Local`, `Gratuit`/`Free`, `Payant`/`Paid`). */
export function ribbonTierLabel(tier) {
  const key = BILLING_TIER_KEY[String(tier || '').trim().toLowerCase()] || BILLING_TIER_KEY.paid;
  return tp(key);
}

/**
 * Whether a provider's accounts are explicitly flagged as backup (`backup: true`).
 * Local, free and trial accounts belong to their own billing tiers (`Local -> Free -> Paid`),
 * never under Backup.
 */
export function isBackupProvider(cs) {
  if (!Array.isArray(cs) || !cs.length) return false;
  return cs.some((c) => c && c.backup === true);
}

/**
 * Whether a provider's accounts are marked manual-only by the owner (placed at the far
 * right of the header ribbon, after backup accounts, and excluded from automatic
 * arbitration).
 */
export function isManualOnlyProvider(cs, manualOnlyProviders = null) {
  if (!Array.isArray(cs) || !cs.length) return false;
  const prov = cs[0].provider;
  if (manualOnlyProviders && typeof manualOnlyProviders.has === 'function' && manualOnlyProviders.has(prov)) {
    return true;
  }
  return cs.some((c) => c && c.manual_only === true);
}

/**
 * Whether a provider is suspended by the owner (#121). Suspension holds per provider (the
 * server writes it on every account of the provider), so one flagged account is enough:
 * Agora never uses it, and its header icon is drawn struck through and placed last.
 */
export function isSuspendedProvider(cs) {
  if (!Array.isArray(cs) || !cs.length) return false;
  return cs.some((c) => c && c.suspended === true);
}

/**
 * The accounts feeding the header ribbon, after dropping unbound orphan duplicates — the
 * same rule the Subscriptions screen applies (`shownAccounts()` in `machines-pure.js`, #515):
 * when a provider has at least one non-suspended account really there (declared on a machine
 * or an installation), its unbound, non-suspended rows are excluded even when they carry a
 * stale quota window (e.g. an old `out_of_credit` week at 100%), so a legacy ghost row never
 * drives the provider tile beside the real account. An orphan alone keeps its place, and a
 * suspended account always stays visible.
 */
export function ribbonAccounts(accounts) {
  const all = accounts || [];
  const boundProviders = new Set(
    all.filter((c) => c && c.suspended !== true
      && ((c.machines || []).length > 0 || (c.installations || []).length > 0))
      .map((c) => c.provider),
  );
  if (!boundProviders.size) return all;
  return all.filter((c) => !(c && boundProviders.has(c.provider)
    && (c.machines || []).length === 0
    && (c.installations || []).length === 0
    && c.suspended !== true));
}

/**
 * Whether an account belongs in the header ribbon: it has quota windows to show, or it is
 * really there without any — its provider is suspended (a suspended provider is shown
 * everywhere, measured or not) or a machine declares it. A bare row, on no machine and never
 * read, stays out.
 */
export function ribbonKeepsAccount(c) {
  if (!c) return false;
  return (c.quotas || []).length > 0
    || c.suspended === true
    || (c.machines || []).length > 0
    || (c.installations || []).length > 0;
}

const LOCAL_STATE_TIER = { ready: 'open', cold: 'warm', busy: 'warn', offline: 'stale' };
const LOCAL_STATE_RANK = { ready: 0, cold: 1, busy: 2, offline: 3 };

/**
 * Ribbon entry for a local inference provider (no quota windows): live readiness state
 * (`ready` -> `open`, `cold` -> `warm`, `busy` -> `warn`, `offline` -> `stale`) and slot
 * occupancy (`X/Y`), placed in the `Local` billing tier rather than `unmeasured`.
 * Returns null when the provider is not local, is suspended, or already has quota windows.
 */
export function bareLocalEntry(cs, name, manualOnlyProviders = null) {
  if (!Array.isArray(cs) || !cs.length || isSuspendedProvider(cs)) return null;
  if (cs.some((c) => c && (c.quotas || []).length > 0)) return null;
  if (providerBillingTier(cs) !== 'local') return null;
  const statuses = cs.map((c) => localAccountStatus(c)).filter(Boolean);
  if (!statuses.length) return null;
  const primary = statuses.reduce((best, s) =>
    ((LOCAL_STATE_RANK[s.state] ?? 9) < (LOCAL_STATE_RANK[best.state] ?? 9) ? s : best));
  const slotsUsed = statuses.reduce((sum, s) => sum + (s.slotsUsed || 0), 0);
  const slotsMax = statuses.reduce((sum, s) => sum + (s.slotsMax || 0), 0);
  const slotsCompact = slotsMax > 0 ? `${slotsUsed}/${slotsMax}` : '';
  const summary = slotsCompact ? `${primary.label} · ${slotsCompact}` : primary.label;
  const tip = slotsMax > 0
    ? `${name} — ${primary.label} (${tp('abonnements.local_slots', { used: slotsUsed, max: slotsMax })})`
    : `${name} — ${primary.label}`;
  return {
    provider: cs[0].provider,
    name,
    local: true,
    bare: true,
    billingTier: 'local',
    backup: isBackupProvider(cs),
    manualOnly: isManualOnlyProvider(cs, manualOnlyProviders),
    state: LOCAL_STATE_TIER[primary.state] || 'stale',
    localState: primary.state,
    localLabel: primary.label,
    slotsUsed,
    slotsMax,
    slotsCompact,
    summary,
    tip,
    tokens7d: 0,
    cs,
  };
}

/**
 * The bare ribbon entry of a suspended provider with no quota window to show: just its
 * name, struck through, last in the ribbon. Returns null when the provider is not suspended.
 */
export function bareSuspendedEntry(cs, name) {
  if (!isSuspendedProvider(cs)) return null;
  return { provider: cs[0].provider, name, suspended: true, bare: true, tokens7d: 0, cs };
}

/**
 * The bare ribbon entry of a provider no window measures: just its name (with the full
 * explanation in its tooltip and on Subscriptions) — no gauge, no percentage — placed inside
 * its actual `Local -> Free -> Paid` billing tier (or explicit backup / manual-only group).
 * Returns null when the provider is suspended (the struck-through entry says it instead) or
 * when it has a quota window to show (the measured entry is drawn instead).
 */
export function bareUnmeasuredEntry(cs, name, manualOnlyProviders) {
  if (!Array.isArray(cs) || !cs.length || isSuspendedProvider(cs)) return null;
  if (cs.some((c) => c && (c.quotas || []).length > 0)) return null;
  return {
    provider: cs[0].provider,
    name,
    unmeasured: true,
    billingTier: providerBillingTier(cs),
    backup: isBackupProvider(cs),
    manualOnly: isManualOnlyProvider(cs, manualOnlyProviders),
    tokens7d: 0,
    cs,
  };
}

/**
 * Whether a quota window is counted in requests rather than opaque credit:
 * explicitly marked (`unit === 'requests'` or carrying a positive `limit`), or a
 * daily allowance window (`day` / `jour`, not an amount).
 */
export function isRequestQuota(q) {
  if (!q || q.unit === 'amount') return false;
  if (q.unit === 'requests') return true;
  if (q.limit != null && Number.isFinite(Number(q.limit)) && Number(q.limit) > 0) return true;
  const w = String(q.window || '').trim().toLowerCase();
  return w === 'day' || w === 'jour';
}

/**
 * Percentage utilization [0, 100] of a quota window, rounded to one decimal, or null
 * for an amount or unreadable reading. Prefers `q.utilization` when finite, otherwise
 * derives it from `used / limit`.
 */
export function quotaPercent(q) {
  if (!q || q.unit === 'amount') return null;
  if (q.utilization != null && Number.isFinite(Number(q.utilization))) {
    return Math.round(Number(q.utilization) * 10) / 10;
  }
  const used = Number(q.used);
  const limit = Number(q.limit);
  if (Number.isFinite(used) && Number.isFinite(limit) && limit > 0) {
    return Math.round(Math.max(0, Math.min(100, (used / limit) * 100)) * 10) / 10;
  }
  return null;
}

/**
 * Raw request count `{ used, limit }` of a request-counted quota, or null when the quota
 * is not counted in requests or has no known limit. Uses explicit `used`/`limit` when
 * present, otherwise derives `used` from `utilization` against the limit (defaulting to
 * `defaultLimit` for `day`/`jour` windows).
 */
export function quotaRequestCount(q, defaultLimit = DEFAULT_DAILY_REQUEST_LIMIT) {
  if (!isRequestQuota(q)) return null;
  const explicitLimit = q.limit != null && Number.isFinite(Number(q.limit)) && Number(q.limit) > 0
    ? Number(q.limit) : null;
  const w = String(q.window || '').trim().toLowerCase();
  const limit = explicitLimit ?? ((w === 'day' || w === 'jour') && defaultLimit > 0 ? defaultLimit : null);
  if (limit == null) return null;
  if (q.used != null && Number.isFinite(Number(q.used))) {
    return { used: Math.max(0, Math.round(Number(q.used))), limit };
  }
  const pct = Number(q.utilization);
  if (!Number.isFinite(pct)) return null;
  const used = Math.max(0, Math.min(limit, Math.round((pct * limit) / 100)));
  return { used, limit };
}

/**
 * Formats a quota's display figures for cards, chips, detail sheets and tooltips:
 * - `main`: main figure — always the percentage for percentage and request-counted quotas,
 *   using the same format; decimal for amounts; '—' when unreadable.
 *   `style`: 'tight' ("12%" / "4,5%" for header cards & chips), 'compact' ("12 %" / "4,5 %"
 *   for detail sheet rows), or 'full' ("12,4 %" for Subscriptions tiles & tooltips).
 * - `count`: raw `"used / limit"` string when counted in requests, else null.
 * - `detail`: localized discreet detail (`"124 / 1 000 requêtes"` / `"124 / 1,000 requests"`)
 *   when counted in requests, else null.
 * - `pct`: numeric percentage [0, 100] or null.
 */
export function quotaDisplay(q, { style = 'compact', defaultLimit = DEFAULT_DAILY_REQUEST_LIMIT } = {}) {
  if (!q) return { main: '—', count: null, detail: null, pct: null };
  if (q.unit === 'amount') {
    const v = Number(q.utilization);
    return { main: Number.isFinite(v) ? formatDecimal(v, 1) : '—', count: null, detail: null, pct: null };
  }
  const pct = quotaPercent(q);
  const req = quotaRequestCount(q, defaultLimit);
  const count = req ? `${formatInteger(req.used)} / ${formatInteger(req.limit)}` : null;
  const detail = count ? tp('forfaits.requests_count_detail', { count }) : null;
  if (pct == null) return { main: '—', count, detail, pct: null };
  let main;
  if (style === 'full') {
    main = formatPercent(pct, 1);
  } else {
    const rounded = pct >= 10 || Math.abs(pct - Math.round(pct)) < 0.05
      ? Math.round(pct) : Math.round(pct * 10) / 10;
    main = style === 'tight' ? `${formatDecimal(rounded, 1)}%` : formatPercent(rounded, 1);
  }
  return { main, count, detail, pct };
}

/**
 * Heading and aria label for a daily request progression curve: the percentage is the
 * main figure, with the raw request count kept as a discreet detail.
 */
export function dayCurveHeading(series) {
  if (!series || !Array.isArray(series.points) || !series.points.length || !(series.limit > 0)) return null;
  const last = series.points[series.points.length - 1];
  const pct = Math.round(Math.max(0, Math.min(100, (last.used / series.limit) * 100)) * 10) / 10;
  const pctText = formatPercent(pct, 1);
  const count = `${formatInteger(last.used)} / ${formatInteger(series.limit)}`;
  return {
    title: tp('forfaits.activity_today'),
    right: `${pctText} · ${count}`,
    pct,
    pctText,
    count,
    aria: tp('forfaits.day_curve_aria', {
      pct: pctText,
      used: formatInteger(last.used),
      limit: formatInteger(series.limit),
    }),
  };
}

/**
 * Daily request usage derived from a quota reading against a daily allowance.
 * Returns `{ used, limit }` or null.
 */
export function openRouterRequests(q, limit = OPENROUTER_DAILY_LIMIT) {
  if (!q || q.unit === 'amount') return null;
  const direct = quotaRequestCount(q, limit);
  if (direct) return direct;
  const pct = Number(q.utilization);
  if (!Number.isFinite(pct) || !(limit > 0)) return null;
  const used = Math.max(0, Math.min(limit, Math.round((pct * limit) / 100)));
  return { used, limit };
}

/**
 * Today's used requests for a daily request-counted quota, from the quota history: the
 * readings of the UTC day in progress, oldest to newest, simultaneous ones merged by
 * keeping the highest use. Matches both `jour` (legacy) and `day` window names.
 * Returns `{ points: [{ t, used }], limit, start }`, or null when no reading falls today:
 * nothing draws a counter that was never measured.
 */
export function dailyRequestSeries(accountIds, hist, nowMs, limit = DEFAULT_DAILY_REQUEST_LIMIT) {
  if (!hist || nowMs == null || !(limit > 0)) return null;
  const ids = new Set(accountIds || []);
  const day = new Date(nowMs);
  const start = Date.UTC(day.getUTCFullYear(), day.getUTCMonth(), day.getUTCDate());
  const byTime = new Map();
  for (const m of hist.measurements || []) {
    if (!ids.has(m.tool_account_id) || (m.window !== 'jour' && m.window !== 'day')) continue;
    const req = quotaRequestCount(m, limit);
    if (!req) continue;
    const t = time(m.measured_at);
    if (t == null || t < start || t > nowMs) continue;
    const prev = byTime.get(t);
    if (prev == null || req.used > prev) byTime.set(t, req.used);
  }
  if (!byTime.size) return null;
  const points = [...byTime.entries()]
    .sort((a, b) => a[0] - b[0])
    .map(([t, used]) => ({ t, used }));
  return { points, limit, start };
}

/** Alias of `dailyRequestSeries` kept for existing callers and tests. */
export function openRouterDaySeries(accountIds, hist, nowMs, limit = OPENROUTER_DAILY_LIMIT) {
  return dailyRequestSeries(accountIds, hist, nowMs, limit);
}

/**
 * Picks the most constrained quota window of a provider for at-a-glance triage: highest
 * percentage utilization first, tie-broken by the earliest upcoming reset deadline.
 */
export function bindingQuota(shown) {
  if (!Array.isArray(shown) || !shown.length) return null;
  const pctQuotas = shown.filter((q) => q && q.unit !== 'amount');
  const pool = pctQuotas.length ? pctQuotas : shown;
  return pool.reduce((best, q) => {
    if (!best) return q;
    const bu = quotaOrderValue(best);
    const qu = quotaOrderValue(q);
    if (qu !== bu) return qu > bu ? q : best;
    const bt = best.resets_at ? Date.parse(best.resets_at) : Infinity;
    const qt = q.resets_at ? Date.parse(q.resets_at) : Infinity;
    const bms = Number.isFinite(bt) ? bt : Infinity;
    const qms = Number.isFinite(qt) ? qt : Infinity;
    return qms < bms ? q : best;
  }, null);
}

// Color follows the consumed level alone, the user judges their own pace: green below 70 %,
// orange from 70 %, dark orange from 85 %, red only when blocked at 100 %.
export const LEVEL_THRESHOLDS = Object.freeze({ orange: 70, darkOrange: 85 });

/** Visual tier of a percentage reading: stale, blocked (100 %), warn (85 %), warm (70 %), open. */
export function quotaTier(pct, stale = false, threshold = LEVEL_THRESHOLDS) {
  if (stale) return 'stale';
  if (pct == null || !Number.isFinite(pct)) return 'open';
  if (pct >= 100) return 'blocked';
  if (pct >= threshold.darkOrange) return 'warn';
  if (pct >= threshold.orange) return 'warm';
  return 'open';
}

/** Visual tier of a quota window from its consumed level only (an amount has no level). */
export function levelTier(q, stale = false) {
  if (stale) return 'stale';
  if (!q || q.unit === 'amount') return 'open';
  return quotaTier(quotaPercent(q), false);
}

/**
 * Whether a primary short window (`5h`) is in tension (`>= 85%`, i.e. `warn`, `crit`, or
 * `blocked`) and should trigger its independent rail/footer/chip alert without tinting
 * the primary long window.
 */
export function isShortWindowTension(shortWin, stale = false) {
  if (!shortWin || stale) return false;
  const tier = levelTier(shortWin, false);
  return tier === 'warn' || tier === 'crit' || tier === 'blocked';
}

/** Numeric rank of a quota window's duration (`5h` < `day` < `week` < `cycle`/`month`). */
export function windowLengthRank(win) {
  return WINDOW_LENGTH_RANK[String(win || '').trim().toLowerCase()] || 0;
}

/**
 * Partitions a provider's scope-grouped quotas into:
 * - `primaryScope`: resolved normalized primary scope (`""` first, then canonical `SCOPE_ORDER`,
 *   or an explicit `primaryScope` when present in `groups`),
 * - `primaryGroup`: the primary `{ scope, quotas }` group (or null),
 * - `longWindow`: the longest window of the primary scope (`week`, `cycle`, `month`, `day`, or
 *   `5h` when it is the only window) — drives the main percentage, primary 6 px bar, tile tint,
 *   and detail popover global status badge,
 * - `shortWindow`: the `5h` window of the primary scope when distinct from `longWindow` (else
 *   null) — drives only the slim 3.5 px rail underneath and its independent alert at >= 85%,
 * - `secondaryPools`: all other scope groups in canonical order — never merged into the primary
 *   bar or tile tint, signaled on the tile by a neutral `+N` pill.
 */
export function partitionProviderQuotas(groups, primaryScope = null) {
  if (!Array.isArray(groups) || !groups.length) {
    return {
      primaryScope: '',
      primaryGroup: null,
      longWindow: null,
      shortWindow: null,
      secondaryPools: [],
    };
  }
  const normalized = groups
    .filter((g) => g && Array.isArray(g.quotas) && g.quotas.length > 0)
    .map((g) => ({ scope: normalizeScope(g.scope), quotas: g.quotas }));
  if (!normalized.length) {
    return {
      primaryScope: '',
      primaryGroup: null,
      longWindow: null,
      shortWindow: null,
      secondaryPools: [],
    };
  }
  const ordered = [...normalized].sort((a, b) => {
    const r = scopeRank(a.scope) - scopeRank(b.scope);
    return r !== 0 ? r : a.scope.localeCompare(b.scope);
  });

  let primaryGroup = null;
  if (primaryScope != null) {
    const wanted = normalizeScope(primaryScope);
    primaryGroup = ordered.find((g) => g.scope === wanted) || null;
  }
  if (!primaryGroup) {
    primaryGroup = ordered[0];
  }

  const primaryQuotas = primaryGroup.quotas;
  const longWin = longestQuota(primaryQuotas) || primaryQuotas[0] || null;
  const fiveHour = primaryQuotas.find((q) => q && String(q.window || '').trim().toLowerCase() === '5h') || null;
  const shortWin = fiveHour && longWin && fiveHour !== longWin
    && String(longWin.window || '').trim().toLowerCase() !== '5h'
    ? fiveHour
    : null;
  const secondaryPools = ordered.filter((g) => g !== primaryGroup);

  return {
    primaryScope: primaryGroup.scope,
    primaryGroup,
    longWindow: longWin,
    shortWindow: shortWin,
    secondaryPools,
  };
}

/**
 * Picks the longest quota window of a provider for the collapsed ribbon (week or cycle,
 * never 5 h when a longer window exists). When multiple scopes share the longest window,
 * picks the most loaded scope (highest utilization first, tie-broken by earliest reset).
 */
export function longestQuota(shown) {
  if (!Array.isArray(shown) || !shown.length) return null;
  const pctQuotas = shown.filter((q) => q && q.unit !== 'amount');
  const pool = pctQuotas.length ? pctQuotas : shown;
  const maxRank = Math.max(...pool.map((q) => WINDOW_LENGTH_RANK[String(q.window || '')] || 0));
  const longest = pool.filter((q) => (WINDOW_LENGTH_RANK[String(q.window || '')] || 0) === maxRank);
  return longest.reduce((best, q) => {
    if (!best) return q;
    const bu = quotaOrderValue(best);
    const qu = quotaOrderValue(q);
    if (qu !== bu) return qu > bu ? q : best;
    const bt = time(best.resets_at) ?? Infinity;
    const qt = time(q.resets_at) ?? Infinity;
    return qt < bt ? q : best;
  }, null);
}

/**
 * Picks the most critical quota window of a provider for the expanded card: highest level
 * tier first, then utilization, then earliest reset.
 */
export function mostCriticalQuota(shown, nowMs = null, stale = false) {
  if (!Array.isArray(shown) || !shown.length) return null;
  if (nowMs == null) return bindingQuota(shown);
  const pctQuotas = shown.filter((q) => q && q.unit !== 'amount');
  const pool = pctQuotas.length ? pctQuotas : shown;
  return pool.reduce((best, q) => {
    if (!best) return q;
    const bs = TIER_SEVERITY[levelTier(best, stale)] ?? 0;
    const qs = TIER_SEVERITY[levelTier(q, stale)] ?? 0;
    if (qs !== bs) return qs > bs ? q : best;
    const bu = quotaOrderValue(best);
    const qu = quotaOrderValue(q);
    if (qu !== bu) return qu > bu ? q : best;
    const bt = time(best.resets_at) ?? Infinity;
    const qt = time(q.resets_at) ?? Infinity;
    return qt < bt ? q : best;
  }, null);
}

function importanceGroup(entry) {
  if (entry && entry.suspended) return 5;
  if (entry && entry.manualOnly) return 4;
  if (entry && entry.backup) return 3;
  const tier = String((entry && entry.billingTier) || 'paid').trim().toLowerCase();
  return Object.hasOwn(BILLING_TIER_GROUP, tier) ? BILLING_TIER_GROUP[tier] : BILLING_TIER_GROUP.paid;
}

/**
 * Orders providers by importance rather than urgency:
 * 1. Primary accounts (measured and unmeasured) following the `Local -> Free -> Paid`
 *    billing hierarchy, then explicitly flagged backup accounts, then manual-only accounts,
 *    then suspended accounts last;
 * 2. Within each group, measured accounts precede unmeasured ones, then highest 7-day token
 *    usage first (the plans carrying the work);
 * 3. Tie-breakers: highest utilization when no usage is tracked, then alphabetical name.
 * Returns a new sorted array without mutating `entries`.
 */
export function orderProvidersByImportance(entries) {
  return [...(entries || [])].sort((a, b) => {
    const ga = importanceGroup(a);
    const gb = importanceGroup(b);
    if (ga !== gb) return ga - gb;
    const ua = a.unmeasured ? 1 : 0;
    const ub = b.unmeasured ? 1 : 0;
    if (ua !== ub) return ua - ub;
    const ta = Number(a.tokens7d || 0);
    const tb = Number(b.tokens7d || 0);
    if (ta !== tb) return tb - ta;
    const pa = Number(a.bindingPct ?? -1);
    const pb = Number(b.bindingPct ?? -1);
    if (pa !== pb) return pb - pa;
    return String(a.name || a.provider || '').localeCompare(String(b.name || b.provider || ''));
  });
}
