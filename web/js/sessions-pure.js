/*
 * Agora v2 — the user's interface, sessions-pure.js:
 * the logic of the enriched "Sessions" screen and of the "For You" alert line (the owner
 * chose: alert beyond 85% of context). Session context leaves "For You" for a column of
 * Sessions; "For You" only keeps a line when a session passes the threshold.
 *
 * A row is that of GET /api/v3/ui/sessions (`etat`, `ended_at`, `machine`,
 * `mesures`…); a "For You" row is that of `context_sessions` (`session_id`, `metrics`,
 * `compaction_requested`).
 *
 * The displayed name of a session without a role (`displayName`).
 * The dimensions of the filter bar (`sessionDims`).
 * Sessions v2, arranged by what there is to do (To clean up, At work per thread, On standby
 * per repository), search, real effect of the selection. Known activity
 * arranges At work / On standby, one card per session.
 *
 * Pure logic, neither DOM nor network (the "working" rule comes from activity-pure.js, itself
 * pure): unit tests in tests/front/sessions.test.mjs, sessions-539.test.mjs,
 * nom-provisoire-535.test.mjs, sessions-v2-612.test.mjs.
 */

import { tn, tp } from './i18n-pure.js';
import { decimalMark } from './formats-pure.js';
import { working } from './activity-pure.js';
import { isHibernatedSession } from './warm-hibernate-pure.js';

/**
 * THE rule of context thresholds, a single source: neutral under `moyen` (50%), orange from
 * `moyen`, red from `haut` (85%). Read by the Sessions view (`ringLevel`, gauges), the
 * gauge of Network and thread (participants.js, which re-exports it) and the plans.
 */
export const GAUGE_THRESHOLD = Object.freeze({ haut: 85, moyen: 50 });

/**
 * Beyond this context percentage, "For You" flags it (85 exactly does not ring: "beyond")
 * and the Sessions view puts a red mark.
 */
export const ALERT_THRESHOLD = GAUGE_THRESHOLD.haut;

/**
 * THE displayed name of a session: its role if set, otherwise "repository · code"
 * ("nomad-control · janeh"): a randomly drawn code does not tell the human whom they are
 * talking to, the repository does; the code alone without a known repository (absent, empty
 * or "none"), null without role or code (the caller has its fallback). A single function,
 * reused everywhere (`nomSession` of core.js, "For You" cards).
 */
export function displayName(roleName, code, repo) {
  if (roleName) return roleName;
  if (!code) return null;
  return repo && repo !== 'aucun' ? `${repo} · ${code}` : code;
}

const NO_MACHINE = 'sans poste';
const NO_REPO = 'aucun';

const pct = (x) => (x && x.metrics && x.metrics.percent != null ? x.metrics.percent : null);

/**
 * The sessions of `context_sessions` to flag in "For You": beyond the threshold, without a
 * compaction already requested (those are under "To compact"), the fullest first.
 */
export function contextAlerts(list, threshold = ALERT_THRESHOLD) {
  return (list || []).filter((x) => pct(x) != null && pct(x) > threshold && x.compaction_requested == null)
    .sort((a, b) => pct(b) - pct(a));
}

/**
 * The state of a row, among the three of the interface (the same computation as `etatSession`
 * of core.js, on the Sessions view fields).
 */
export function lineState(s) {
  if (!s || s.ended_at || isHibernatedSession(s)) return 'injoignable';
  if (s.state === 'listening') return 'ecoute';
  if (s.state === 'busy') return 'occupee';
  return 'injoignable';
}

/**
 * Sorts a copy: `activite` keeps the server order (most recently active first); `contexte`
 * puts the fullest first, sessions without a measure last, ties in the order received.
 */
export function sortSessions(lines, key) {
  const l = [...(lines || [])];
  if (key !== 'contexte') return l;
  return l.map((s, i) => [s, i]).sort(([a, i], [b, j]) => {
    const paAt = pct(a); const pb = pct(b);
    if (paAt == null && pb == null) return i - j;
    if (paAt == null) return 1;
    if (pb == null) return -1;
    return pb - paAt || i - j;
  }).map(([s]) => s);
}

/** The unreachable ones apart (grouped at the bottom of the screen), order kept. */
export function groupOpen(lines) {
  const reachable = []; const unreachableOnes = [];
  for (const s of lines || []) (lineState(s) === 'injoignable' ? unreachableOnes : reachable).push(s);
  return { joignables: reachable, injoignables: unreachableOnes };
}

/**
 * The summary line of open sessions: how many, listening, mid-turn (according to the
 * measure), unreachable, and the highest context among the reachable ones (`{nom,
 * pourcentage}` or null).
 */
export function openSummary(lines) {
  const openOnes = (lines || []).filter((s) => !s.ended_at && !isHibernatedSession(s));
  let highest = null;
  for (const s of openOnes) {
    if (lineState(s) === 'injoignable' || pct(s) == null) continue;
    if (!highest || pct(s) > highest.pourcentage) {
      highest = { nom: displayName(s.role, s.code, s.repo) || s.display_name || tp('ss.session_n', { id: s.id }), pourcentage: pct(s) };
    }
  }
  return {
    ouvertes: openOnes.length,
    ecoute: openOnes.filter((s) => lineState(s) === 'ecoute').length,
    enTour: openOnes.filter((s) => s.metrics && s.metrics.in_turn).length,
    injoignables: openOnes.filter((s) => lineState(s) === 'injoignable').length,
    plusHaut: highest,
  };
}

/** The first `max` threads, and how many remain ("+2" on phones). */
export function shortenedThreads(threads, max) {
  const l = threads || [];
  return { visibles: l.slice(0, max), reste: Math.max(0, l.length - max) };
}

const MACHINE_PREFIX = '/sessions/machine/';

/**
 * The link from Machines to Sessions, filtered on a machine (a real path, no longer a
 * fragment).
 */
export function machineSessionsPath(machineName) {
  return MACHINE_PREFIX + encodeURIComponent(machineName);
}

/** The machine of the filter, read from the path (`/sessions/machine/<name>`), or null. */
export function machineFromPath(filePath) {
  const h = String(filePath || '');
  if (!h.startsWith(MACHINE_PREFIX)) return null;
  const raw = h.slice(MACHINE_PREFIX.length);
  if (!raw) return null;
  try { return decodeURIComponent(raw); } catch (e) { return raw; }
}

/**
 * The "End" column is gone: only the exception remains, as a tag: a session that "end" would
 * close in Agora without stopping a process.
 */
export function endException(mode) {
  return mode === 'agora_only' ? tp('ss.end_agora_only') : null;
}

// -- grouping per machine, "Select all", folds ---------------------------------------------


/**
 * The sessions filed by machine (`machine`), machines in alphabetical order, "no machine"
 * last, order received kept within each group: `[{cle, titre, lignes}]`. The key
 * (`poste:<name>`) is that of the memory of folded groups.
 */
export function groupByMachine(lines) {
  const byHost = new Map();
  for (const s of lines || []) {
    const machineEntry = s.machine || '';
    if (!byHost.has(machineEntry)) byHost.set(machineEntry, []);
    byHost.get(machineEntry).push(s);
  }
  return [...byHost.entries()]
    .sort(([a], [b]) => (a === '') - (b === '') || a.localeCompare(b, 'fr'))
    .map(([machineEntry, l]) => ({ cle: `poste:${machineEntry}`, titre: machineEntry || tp('ss.no_host'), lignes: l }));
}

/**
 * Files by machine only from two machines on: with one (or one machine's filter), the list
 * stays flat.
 */
export function regroup(lines) {
  return new Set((lines || []).map((s) => s.machine || '')).size > 1;
}

/**
 * The state of a "select all" box on `lignes`: among the checkable sessions (`cochable(s)`),
 * how many already are; `etat`: aucune, partielle (indeterminate box) or toutes.
 */
export function selectionState(lines, selected, checkable) {
  const checkables = (lines || []).filter(checkable);
  const checkedOnes = checkables.filter((s) => selected.has(s.id)).length;
  return { cochables: checkables.length, cochees: checkedOnes,
    etat: !checkedOnes ? 'aucune' : checkedOnes === checkables.length ? 'toutes' : 'partielle' };
}

/**
 * The selection after a click on the box of `lignes`: everything checked → uncheck these
 * sessions; otherwise check all checkable ones. The rest of the selection (other groups,
 * other tab) is untouched; a copy.
 */
export function toggleSelection(lines, selected, checkable) {
  const after = new Set(selected);
  const checkables = (lines || []).filter(checkable);
  const allOnes = checkables.length > 0 && checkables.every((s) => selected.has(s.id));
  for (const s of checkables) { if (allOnes) after.delete(s.id); else after.add(s.id); }
  return after;
}

/**
 * The folded groups, read from the browser (a JSON array of keys); anything that is not one
 * gives an empty set.
 */
export function readFolds(text) {
  try {
    const v = JSON.parse(text);
    return new Set(Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []);
  } catch (e) { return new Set(); }
}

/** The folded groups, ready to be stored (stable order). */
export function writtenFolds(folded) { return JSON.stringify([...folded].sort()); }

/** The folds after a group is opened or folded; a copy. */
export function withFold(folded, key, opened) {
  const after = new Set(folded);
  if (opened) after.delete(key); else after.add(key);
  return after;
}

/** A group is open while it has not been folded. */
export function isOpen(folded, key) { return !folded.has(key); }

// -- filter by context size --------------------------------------------

/** The thresholds one can filter on, in percent of the context window. */
export const CONTEXT_THRESHOLDS = [50, 75];

/**
 * The dimensions of the filter bar (filter-bar-pure.js), for the open sessions or the ended
 * ones. `names`: `{ tool, model, baseModel, end }`, the words of the interface. The context is
 * a set of thresholds: a session at 80 % holds both, so the lowest one chosen wins.
 */
export function sessionDims(ended, names) {
  return [
    { key: 'machine', label: tp('ss.machine'), of: (s) => s.machine || NO_MACHINE,
      name: (m) => (m === NO_MACHINE ? tp('ss.no_host') : m) },
    { key: 'project', label: tp('usage.repo'), of: (s) => s.repo || NO_REPO,
      name: (r) => (r === NO_REPO ? tp('ss.no_repo') : r) },
    { key: 'tool', label: tp('ss.tool'), of: (s) => s.tool || s.agent_type, name: names.tool },
    { key: 'model', label: tp('usage.model'), of: (s) => names.baseModel(s.model), name: names.model },
    ended
      ? { key: 'end', label: tp('ss.col_end_reason'), of: (s) => s.end_reason, name: names.end }
      : { key: 'context', label: tp('ss.gauge_ctx'), name: (n) => `≥ ${n} %`,
        of: (s) => CONTEXT_THRESHOLDS.filter((n) => pct(s) != null && pct(s) >= n).map(String) },
  ];
}

/**
 * The machine filter, as the address moves from machine `before` to `now` (names or null):
 * arriving on a machine chooses it alone; leaving its address lifts the choice it had set,
 * and no other.
 */
export function machineFilter(held, before, now) {
  if (before === now) return held || [];
  if (now) return [now];
  return held && held.length === 1 && held[0] === before ? [] : held || [];
}

// -- Sessions v2, arranged by what there is to do -----------------------------
//
// Three columns for the open ones (the user's rule):
// - Working: the single "working" rule (`travaille` of activity-pure.js: a turn in progress,
//   or a message less than 3 min old); never to clean up;
// - To clean up: nobody needs it any more: unreachable (nothing wakes it), otherwise without
//   an open thread;
// - On standby: the rest, filed by repository. A session that is silent in an open thread is
//   on standby: the rule of silent ones stays with "For You", to follow up.
// "Working" is filed by the thread where the session writes: `recent` of GET
// /api/v3/ui/overview (messages of the last `recent_min` minutes, per thread and per thread ×
// session pair).

const inTurn = (s) => !!(s && s.metrics && s.metrics.in_turn);

/**
 * Why an open session, which is not working, is to be cleaned up: `injoignable`, `sans_fil`,
 * or null.
 */
export function cleanCause(s) {
  if (lineState(s) === 'injoignable') return 'injoignable';
  if (s.no_open_thread) return 'sans_fil';
  return null;
}

/**
 * The single rule (`travaille`) read on a Sessions row, when the response of GET
 * activity is missing: mid-turn or busy, or last message (`last_activity` of source
 * `message`) less than 3 min old.
 */
export function workingLine(s, now) {
  const da = (s && s.last_activity) || {};
  return working({ in_turn: inTurn(s) || lineState(s) === 'occupee',
    last_message_at: da.source === 'message' ? da.at : null }, now);
}

const REASON_ORDER = { injoignable: 0, sans_fil: 1 };

/**
 * The open ones filed in three columns, order received kept in each (To clean up: by reason,
 * unreachable first): `{nettoyer: [{s, raison}], travail: [s], veille: [s]}`. `travaillent`
 * (ids, `travaillent()` of activity.js) decides the Working column; without it,
 * `workingLine`. `etats` (id → state known from the connector): a session that waits (for
 * a permission, an answer) without working stays on standby, never to clean up. Working
 * first: a session that works is never to clean up, even without a thread (spawned, not yet
 * entered; terminal).
 */
export function arrangeSessions(lines, now, workingOnes = null, states = null) {
  const clean = []; const deck = []; const eve = [];
  for (const s of lines || []) {
    if (s.ended_at || isHibernatedSession(s)) continue;
    const atWork = workingOnes ? workingOnes.has(s.id) : workingLine(s, now);
    const waits = !!states && states.get(s.id) === 'waiting';
    const cause = atWork || waits ? null : cleanCause(s);
    if (atWork) deck.push(s);
    else if (cause) clean.push({ s, raison: cause });
    else eve.push(s);
  }
  clean.sort((a, b) => REASON_ORDER[a.raison] - REASON_ORDER[b.raison]);
  return { nettoyer: clean, travail: deck, veille: eve };
}

/**
 * The displayed state of an open one: `tour` (mid-turn according to the measure) before the
 * three of `lineState`.
 */
export function shownState(s) {
  const e = lineState(s);
  return e !== 'injoignable' && inTurn(s) ? 'tour' : e;
}

const threadsOf = (s) => ((s && s.threads && s.threads.open) || []).filter((f) => f.participating);

/**
 * "At work", filed by the thread where each session writes: among its open threads, the one
 * where it has written most in the last minutes (`recent` of the pair), then the hottest,
 * then the most recently active; without a thread known from the overview, its first open
 * thread. Groups: the hottest (`recent` of the thread) on top, then the most recent.
 * `threads`: `window.threads` of GET /api/v3/ui/overview (absent: no heat). Returns `[{fil: {id,
 * subject} | null, recents, sessions}]`.
 */
export function groupByThread(sessions, threadList) {
  const byId = new Map((threadList || []).map((t) => [t.id, t]));
  const groups = new Map();
  for (const s of sessions || []) {
    const threads = threadsOf(s);
    let chosen = null; let key = null;
    for (const f of threads) {
      const t = byId.get(f.id);
      if (!t) continue;
      const pair = (t.sessions || []).find((x) => x.code === s.code);
      const k = [pair ? pair.recent || 0 : 0, t.recent || 0, Date.parse(t.last_activity_at) || 0];
      if (!key || k[0] > key[0] || (k[0] === key[0] && (k[1] > key[1] || (k[1] === key[1] && k[2] > key[2])))) {
        key = k; chosen = f;
      }
    }
    if (!chosen) chosen = threads[0] || null;
    const id = chosen ? chosen.id : null;
    if (!groups.has(id)) {
      const t = id != null ? byId.get(id) : null;
      groups.set(id, { fil: chosen ? { id: chosen.id, subject: chosen.subject } : null,
        recents: t ? t.recent || 0 : 0, dernier: t ? Date.parse(t.last_activity_at) || 0 : 0, sessions: [] });
    }
    groups.get(id).sessions.push(s);
  }
  return [...groups.values()]
    .sort((a, b) => (a.fil === null) - (b.fil === null) || b.recents - a.recents || b.dernier - a.dernier)
    .map(({ fil: thread, recents: recentOnes, sessions: l }) => ({ fil: thread, recents: recentOnes, sessions: l }));
}

/**
 * "At work" as one card per session, without grouping, in the order of `groupByThread`:
 * `[{s, fil}]`.
 */
export function flattenByThread(groups) {
  return (groups || []).flatMap((g) => g.sessions.map((s) => ({ s, fil: g.fil })));
}

/**
 * "On standby", filed by repository: the most populated first, then alphabetical order, "no
 * repository" last; order received in each group. `[{depot | null, sessions}]`.
 */
export function groupByRepo(sessions) {
  const g = new Map();
  for (const s of sessions || []) {
    const d = s.repo && s.repo !== 'aucun' ? s.repo : null;
    if (!g.has(d)) g.set(d, []);
    g.get(d).push(s);
  }
  return [...g.entries()]
    .sort(([a, la], [b, lb]) => (a === null) - (b === null) || lb.length - la.length
      || String(a).localeCompare(String(b), 'fr'))
    .map(([repo, l]) => ({ depot: repo, sessions: l }));
}

/** How many sessions are in each column, and in all. */
export function filedCounts(filing) {
  const n = { nettoyer: filing.nettoyer.length, travail: filing.travail.length, veille: filing.veille.length };
  return { '': n.nettoyer + n.travail + n.veille, ...n };
}

/** How many sessions per machine: `[{machine, n}]`, the most populated first. */
export function countMachines(lines) {
  const g = new Map();
  for (const s of lines || []) {
    const m = s.machine || '';
    g.set(m, (g.get(m) || 0) + 1);
  }
  return [...g.entries()].sort(([a, x], [b, y]) => y - x || a.localeCompare(b, 'fr'))
    .map(([machineName, n]) => ({ machine: machineName, n }));
}

const flat = (t) => String(t || '').normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase();

/**
 * Search, in the browser: each word must be found in the name, code, repository, machine,
 * model or subject of an open thread (case and accents ignored). A copy, order kept.
 */
export function searchSessions(lines, q) {
  const words = flat(q).split(/\s+/).filter(Boolean);
  const l = [...(lines || [])];
  if (!words.length) return l;
  return l.filter((s) => {
    const text = flat([displayName(s.role, s.code, s.repo), s.display_name, s.code, s.repo, s.machine, s.model,
      ...threadsOf(s).map((f) => f.subject)].filter(Boolean).join(' '));
    return words.every((m) => text.includes(m));
  });
}

/**
 * The level of the context ring: `bas`, `moyen` (from GAUGE_THRESHOLD.moyen), `haut` (beyond
 * `ALERT_THRESHOLD`), `inconnu` without a measure.
 */
export function ringLevel(p) {
  if (p == null || !Number.isFinite(Number(p))) return 'inconnu';
  return p > ALERT_THRESHOLD ? 'haut' : p >= GAUGE_THRESHOLD.moyen ? 'moyen' : 'bas';
}

/** The size of the context window, short: "1 M", "200 k". */
export function maxText(n) {
  const v = Number(n);
  if (!Number.isFinite(v) || v <= 0) return null;
  if (v >= 1e6) return decimalMark(`${Math.round(v / 1e5) / 10} M`);
  return `${Math.round(v / 1e3)} k`;
}

/**
 * The state of a session's context measure: states are never mute: `echec` (reading failed
 * in the tool, the reason is there), `cumul` (a sum that never goes down: never a
 * percentage), `sans_fenetre` (the value is there, not the window), `perimee` (the value is
 * over an hour old), `mesuree`, `non_mesuree`; null without any measures object at all.
 */
export function measureState(m) {
  if (!m) return null;
  if (m.state === 'failed') return 'echec';
  if (m.context_used == null) return 'non_mesuree';
  if (m.nature === 'cumulative') return 'cumul';
  if (m.value_stale) return 'perimee';
  if (m.percent == null) return m.context_max == null ? 'sans_fenetre' : 'depasse';
  return 'mesuree';
}

/**
 * What the context column displays, honest in each state: the percentage; "not measurable"
 * when the tool does not say the current fill (Cursor: a counter does not answer "is it
 * full?", the user's decision); the value alone without a window; a short "failed" (the
 * reason is on hover); the dash of absence.
 */
export function contextText(m) {
  const e = measureState(m);
  if (e == null || e === 'non_mesuree') return '—';
  if (e === 'echec') return tp('ss.ctx_fail');
  if (e === 'cumul') return tp('ss.ctx_unmeasurable');
  if (e === 'sans_fenetre' || e === 'depasse') return maxText(m.context_used) ?? String(m.context_used);
  return `${m.percent} %`;
}

/**
 * The hover of the column: the reason of the failure, the nature of the value, the age and
 * source of the window; `null` with nothing to say.
 */
export function contextTitle(m) {
  if (!m) return '';
  const l = [];
  if (m.state === 'failed') l.push(tp('ss.ctx_fail_reason', { raison: m.reason || tp('ss.ctx_unknown_reason') }));
  if (m.nature === 'cumulative') {
    l.push(tp('ss.ctx_cumul_tip'));
  }
  if (m.context_used != null && m.context_max != null && m.nature !== 'cumulative') {
    l.push(tp('ss.ctx_pct_of', { p: m.percent, max: maxText(m.context_max) }));
  }
  if (m.context_used != null && m.context_max == null) l.push(tp('ss.ctx_unknown_win'));
  if (m.context_used != null && m.context_max != null && m.percent == null
    && m.nature !== 'cumulative') l.push(tp('ss.ctx_over_win'));
  if (m.value_stale) l.push(tp('ss.ctx_stale'));
  return l.join(' · ');
}

/**
 * The palette slots of repositories (`repo → color_slot`), read in the sessions of GET
 * /api/v3/ui/overview: the Network color, never invented.
 */
export function repoSlots(ovSessions) {
  const m = new Map();
  for (const s of ovSessions || []) {
    if (s.repo && Number.isInteger(s.color_slot) && !m.has(s.repo)) m.set(s.repo, s.color_slot);
  }
  return m;
}

/**
 * The free colors of repositories (`repo → color_hex`, which wins over the slot), read
 * likewise; a repository without a free color is not there.
 */
export function repoColors(ovSessions) {
  const m = new Map();
  for (const s of ovSessions || []) {
    const c = typeof s.color_hex === 'string' && /^#[0-9a-f]{6}$/i.test(s.color_hex) ? s.color_hex.toLowerCase() : null;
    if (s.repo && c && !m.has(s.repo)) m.set(s.repo, c);
  }
  return m;
}

/**
 * The real effect of "End the selection", said before acting: `modes`, the end mode of each
 * chosen session (`endEffect(s).mode`).
 */
export function selectionEffect(modes) {
  const n = { process: 0, agora_only: 0, requested: 0, none: 0 };
  for (const m of modes || []) n[m in n ? m : 'none'] += 1;
  return [
    n.process ? tn('ss.eff_proc', n.process) : null,
    n.agora_only ? tn('ss.eff_agora', n.agora_only) : null,
    n.requested ? tn('ss.eff_req', n.requested) : null,
    n.none ? tn('ss.eff_cant', n.none) : null,
  ].filter(Boolean).join(' · ');
}

/**
 * The "End the N" button of the To clean up group (phones): N counts those whose end can
 * leave (`modes`: the `endEffect(s).mode` of the group); with none, the button is disabled
 * and says so.
 */
export function cleanButton(modes) {
  const n = (modes || []).filter((m) => m === 'process' || m === 'agora_only').length;
  if (!n) return { n, libelle: tp('ss.none_endable'), desactive: true };
  return { n, libelle: n === 1 ? tp('ss.end_one') : tp('ss.end_many', { n }), desactive: false };
}

/** The first `max` of a column, unless unfolded: `{visibles, reste}`. */
export function limitTo(lines, max, expanded) {
  const l = lines || [];
  return expanded || l.length <= max + 1 ? { visibles: l, reste: 0 }
    : { visibles: l.slice(0, max), reste: l.length - max };
}

/**
 * The "Work" gauge of a card or row: `part` is the share of the last hour worked (0 to 1,
 * `timePart`), null without a measure: the dash says so, never a false 0. `niveau`:
 * `travail` (blue), `zero` (greyed: nothing worked), `inconnu`.
 */
export function workGauge(part) {
  if (part == null || !Number.isFinite(part)) {
    return { nom: tp('ss.gauge_work'), texte: '—', niveau: 'inconnu', part: 0,
      titre: tp('ss.gauge_work_unknown') };
  }
  const min = Math.round(part * 60);
  return { nom: tp('ss.gauge_work'), texte: `${min} min/h`, niveau: min > 0 ? 'travail' : 'zero',
    part: Math.max(0, Math.min(1, part)),
    titre: tp('ss.gauge_work_tip', { min }) };
}

/**
 * The "Context" gauge: figure written, level (low / medium / high), or the state spelled
 * out: "not measured", "failed", "not measurable" (Cursor cumulative), "N k · no window".
 * `part`: the fill from 0 to 1 (0 if no percentage). `injoignable`: the measure of a lost
 * session is not shown.
 */
export function contextGauge(m, unreachable = false) {
  const name = tp('ss.gauge_ctx');
  const e = measureState(m);
  if (e === 'echec') return { nom: name, texte: tp('ss.ctx_fail'), niveau: 'echec', part: 0, titre: contextTitle(m) };
  if (unreachable || e == null || e === 'non_mesuree') {
    return { nom: name, texte: tp('ss.ctx_unmeasured'), niveau: 'inconnu', part: 0, titre: tp('ss.ctx_unmeasured_tip') };
  }
  if (e === 'cumul') return { nom: name, texte: tp('ss.ctx_unmeasurable'), niveau: 'cumul', part: 0, titre: contextTitle(m) };
  if (e === 'sans_fenetre' || e === 'depasse') {
    return { nom: name, texte: tp('ss.ctx_no_win', { val: contextText(m) }), niveau: 'inconnu', part: 0, titre: contextTitle(m) };
  }
  const p = m.percent;
  return { nom: name, texte: `${p} %`, niveau: e === 'perimee' ? 'perimee' : ringLevel(p),
    part: Math.max(0, Math.min(1, p / 100)), titre: contextTitle(m) || tp('ss.ctx_pct', { p }) };
}

/** The red mark next to the name: context beyond `ALERT_THRESHOLD`. */
export function contextTooLarge(s) {
  const p = pct(s);
  return !s.ended_at && p != null && p > ALERT_THRESHOLD;
}
