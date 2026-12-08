/*
 * Agora v2 — the user's interface, machines-view-pure.js:
 * the view logic of the "Machines" screen (GH #3, progressive disclosure): when the beat
 * tick may skip a rebuild, and the view state kept from one rebuild to the next.
 *
 * Also the "To decide" banner (level 0) and each machine's compact line, accordion, tabs and
 * filter (levels 1 and 2).
 *
 * Pure logic (neither DOM nor network; imports only `foldCard` of machines-pure.js): unit
 * tests in tests/front/machines-view.test.mjs.
 */

import { foldCard } from './machines-pure.js';
import { tn, tp } from './i18n-pure.js';
import { contextLabels, contextMode, isFiltering, matchesContextFilter, sessionNeedsHuman } from './context-filter-pure.js';

// -- the view's beat
// ---------------------------------------------------------------------------------
//
// `loadMachineScreen` rebuilt the whole view on every beat: open folds closed again, the
// keyboard focus fell back to the page, and a field being typed in was wiped. Two rules: a
// beat whose answer is identical does not rebuild, and a beat that comes while the user types
// in a filter of the view waits. Both waits are bounded in time, not in beats: the beat is
// 20 s (POLL_MS) without the event stream and 120 s with it (six times slower).

/** How long a beat waits for the user typing in a filter: 60 s (3 beats of 20 s, 1 of 120 s). */
export const MAX_TYPING_WAIT_MS = 60000;

/** How long an unchanged view stays as drawn before a rebuild anyway (relative times). */
export const MAX_SAME_AGE_MS = 5 * 60000;

/**
 * The comparable form of what a tick read: `parts` serialized, without the server clock
 * (`now`, top level of the directory) that changes on every answer.
 */
export function snapshotOf(directory, ...rest) {
  const d = directory && typeof directory === 'object' ? { ...directory, now: undefined } : directory;
  return JSON.stringify([d, ...rest]);
}

/** Whether two snapshots are the same (an absent one is never the same). */
export function sameSnapshot(prev, next) {
  return typeof prev === 'string' && typeof next === 'string' && prev === next;
}

/**
 * Before reading: whether a beat waits because the user types in a filter of the view.
 * `tick`: the call comes from the beat (not from the user nor an action); `typing`: a
 * non-empty filter has the focus; `waitingSince`: when the first beat of this wait was
 * skipped (null: none yet); `now`: the clock (ms).
 */
export function typingSkip({ tick, typing, waitingSince = null, now = 0 } = {}) {
  if (!tick || !typing) return false;
  return waitingSince == null || now - waitingSince < MAX_TYPING_WAIT_MS;
}

/**
 * After reading: whether a beat leaves the view as it is. `rendered`: the view is drawn;
 * `same`: the snapshot did not change; `renderedAt`: when it was last drawn (ms).
 */
export function sameSkip({ tick, rendered, same, renderedAt = 0, now = 0 } = {}) {
  return !!tick && !!rendered && !!same && now - renderedAt < MAX_SAME_AGE_MS;
}

// -- the view state across a rebuild
// ---------------------------------------------------------------
//
// Before a rebuild the view records, per stable key, what the user changed: the value and
// caret of a field, the `open` of a fold, the `hidden` of a confirmation box; and which key
// had the focus. After it, the same keys get them back. Elements without a key are not kept.

/**
 * The state to put back on a rebuilt element, from what was recorded under its key.
 * `saved`: `{value, start, end, open, hidden}` (any of them); `kind`: 'field', 'fold' or
 * 'box'. Returns only what applies to that kind; null when there is nothing to restore.
 */
export function restorable(saved, kind) {
  if (!saved) return null;
  if (kind === 'field' && typeof saved.value === 'string') {
    const n = saved.value.length;
    const clamp = (x) => (Number.isInteger(x) ? Math.max(0, Math.min(n, x)) : n);
    return { value: saved.value, start: clamp(saved.start), end: clamp(saved.end) };
  }
  if (kind === 'fold' && typeof saved.open === 'boolean') return { open: saved.open };
  if (kind === 'box' && typeof saved.hidden === 'boolean') return { hidden: saved.hidden };
  return null;
}

// -- the "To decide" banner (GH #3, level 0)
// -------------------------------------------------------------------------------
//
// What awaits a decision on the user's own machines, in one flat list: enrollments (platform
// administrator only, the one line across owners), projects to approve, tools and accounts
// to confirm, roots to confirm. One source for the banner, the badge of each machine and the
// line under the title. A machine of someone else (`mine: false`, which only the platform
// administrator sees) never enters it: inventory choices are accepted from the owner only.
// A server that does not say `mine` lists only the caller's machines: absent counts as mine.

/** The order of the kinds in the banner. */
export const PENDING_KINDS = ['enrollment', 'repository', 'tool', 'tool_account', 'root'];

/** How many lines the banner shows before "See the N others". */
export const PENDING_VISIBLE = 5;

/** Whether the machine is the caller's (absent `mine`: yes). */
export const isMine = (p) => !!p && p.mine !== false;

/**
 * Whether the gestures of a machine are possible: not without a connector (nothing then
 * declares the inventory); a connector that no longer answers keeps them, since a choice is
 * recorded by the server and applies at once (it is never sent to the connector).
 * `{enabled, reason}`: `reason` is a translation key, null when enabled.
 */
export function gestureState(p) {
  return p && p.connector ? { enabled: true, reason: null } : { enabled: false, reason: 'machines.no_service_tip' };
}

/**
 * The state of each tool of a machine: an installation declared by the connector, overridden
 * by the owner's choice in the inventory unless the installation is gone (`absent`); the same
 * rule as the Tools column.
 */
export function toolStates(p) {
  const out = new Map();
  for (const i of (p && p.installations) || []) out.set(i.tool, { tool: i.tool, version: i.version || null, state: i.state });
  for (const o of (p && p.inventory && p.inventory.tools) || []) {
    const cur = out.get(o.tool);
    if (!cur) out.set(o.tool, { tool: o.tool, version: o.version || null, state: o.state });
    else {
      if (cur.state !== 'absent') cur.state = o.state;
      if (!cur.version) cur.version = o.version || null;
    }
  }
  return [...out.values()];
}

/** Whether a project of a machine waits for approval (declared, unticked, not ignored). */
export const repoWaits = (d) => !!d && d.declared !== false && !d.checked && !d.ignored;

const byText = (a, b) => String(a).localeCompare(String(b), 'fr', { sensitivity: 'base' });

/**
 * The flat list of what awaits a decision. `machines`: `GET /api/v3/machines` `machines`;
 * `accountsById`: Map id -> tool account; `enrollments`: the enrollment desk (`pending.items`)
 * or null. Each item: `{id, kind, machine, key, label, detail, body, enabled, reason}` plus,
 * for a project, `zdr` (required) and `root` (the confirmed root it sits under, or null);
 * `body`: what `POST /api/v3/ui/machines/choices` receives to confirm it (null for an
 * enrollment, which is examined, never decided in one click).
 */
export function pendingActions(machines, accountsById, enrollments) {
  const out = [];
  for (const e of (enrollments && enrollments.pending && enrollments.pending.items) || []) {
    out.push({ id: `enrollment||${e.user_code}`, kind: 'enrollment', machine: e.machine || '', key: e.user_code,
      label: e.machine || e.user_code, detail: e.user_code, at: e.requested_at || null, body: null, enabled: true, reason: null });
  }
  for (const p of machines || []) {
    if (!isMine(p)) continue;
    const g = gestureState(p);
    const base = { machine: p.machine, enabled: g.enabled, reason: g.reason };
    const roots = ((p.inventory && p.inventory.roots) || []).filter((r) => r && r.state === 'confirmed').map((r) => r.path);
    for (const d of p.repositories || []) {
      if (!repoWaits(d)) continue;
      out.push({ ...base, id: `repository|${p.machine}|${d.key}`, kind: 'repository', key: d.key, label: d.name || d.key,
        detail: d.path || d.key, tools: d.tools || [], zdr: d.zdr_required !== false,
        root: deepestRoot(d.key || d.path, roots), body: { kind: 'repository', key: d.key } });
    }
    for (const o of toolStates(p)) {
      if (o.state !== 'detected') continue;
      out.push({ ...base, id: `tool|${p.machine}|${o.tool}`, kind: 'tool', key: o.tool, label: o.tool,
        detail: o.version, body: { kind: 'tool', key: o.tool } });
    }
    for (const id of p.tool_accounts || []) {
      const c = accountsById && accountsById.get(id);
      if (!c) continue;
      const view = (c.machines || []).find((x) => x.machine === p.machine) || {};
      if ((view.state || 'detected') !== 'detected') continue;
      out.push({ ...base, id: `tool_account|${p.machine}|${c.id}`, kind: 'tool_account', key: String(c.id),
        label: [c.provider_label, c.label].filter(Boolean).join(' · '), detail: null,
        body: { kind: 'tool_account', tool_account_id: c.id } });
    }
    for (const r of (p.inventory && p.inventory.roots) || []) {
      if (!r || r.state !== 'detected') continue;
      out.push({ ...base, id: `root|${p.machine}|${r.path}`, kind: 'root', key: r.path, label: r.path, detail: null,
        body: { kind: 'root', key: r.path } });
    }
  }
  const rank = (k) => PENDING_KINDS.indexOf(k);
  return out.sort((a, b) => (rank(a.kind) - rank(b.kind)) || byText(a.machine, b.machine) || byText(a.label, b.label));
}

/** The deepest of `roots` that contains `path` (the separators of both systems), or null. */
function deepestRoot(path, roots) {
  const norm = (x) => String(x || '').replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase();
  const p = norm(path);
  let best = null;
  for (const r of roots || []) {
    const n = norm(r);
    if (n && (p === n || p.startsWith(n + '/')) && (!best || n.length > norm(best).length)) best = r;
  }
  return best;
}

/** The banner's lines: the first `n` shown, the count of the others. */
export function capPending(list, n = PENDING_VISIBLE) {
  const l = list || [];
  return { visible: l.slice(0, n), rest: Math.max(0, l.length - n) };
}

/** What awaits a decision on one machine (its badge), from the same list. */
export function pendingFor(list, machine) {
  return (list || []).filter((x) => x.kind !== 'enrollment' && x.machine === machine).length;
}

/**
 * The counts of the line under the title, from the same list: `toConfirm` (tools,
 * accounts, roots), `repos` (projects to approve), `enrollments`.
 */
export function pendingCounts(list) {
  const l = list || [];
  const n = (kinds) => l.filter((x) => kinds.includes(x.kind)).length;
  return { toConfirm: n(['tool', 'tool_account', 'root']), repos: n(['repository']), enrollments: n(['enrollment']) };
}

/**
 * Where the focus goes once the line `id` is decided and the view reread: the line that
 * follows it in the list read before the action, else the one before, else null (the
 * banner's title). `list`: the list before the action.
 */
export function focusAfter(list, id) {
  const l = list || [];
  const i = l.findIndex((x) => x.id === id);
  if (i < 0) return null;
  if (i + 1 < l.length) return l[i + 1].id;
  return i > 0 ? l[i - 1].id : null;
}

// -- one machine: compact line, accordion, tabs (GH #3, levels 1 and 2)
// -------------------------------------------------------------------------------
//
// Each machine is one compact line (state, version, counts, "N to decide") that unfolds
// into four tabs: Sessions, Projects, Tools, Settings (roots and trust, technical
// capabilities, team, administration). One list at a time, full width: the page is the only
// scroll. A filter stands right above a list of 8 items or more.

/** The tabs of a machine, in order. */
export const TABS = ['sessions', 'repos', 'tools', 'settings'];

/** From how many items (unfiltered) a list gets its filter. */
export const FILTER_FROM = 8;

/** Machines from which only those with something to decide unfold by default. */
export const MANY_MACHINES = 3;

/**
 * The state of a machine's connector: 'live', 'unresponsive' (it no longer answers),
 * 'no_service' (sessions but no connector), 'declared_only' (neither).
 */
export function machineHealth(p) {
  const c = p && p.connector;
  if (c) return c.alive ? 'live' : 'unresponsive';
  return p && (p.sessions || []).length ? 'no_service' : 'declared_only';
}

/**
 * The counts of the compact line. `states`: the state of each session (`sessionState`,
 * same order). `repos.n`: the projects not ignored.
 */
export function machineCounters(p, states = []) {
  const repos = (p && p.repositories) || [];
  const ignored = repos.filter((d) => d.ignored && !d.checked).length;
  const byState = {};
  for (const st of states) byState[st] = (byState[st] || 0) + 1;
  return {
    repos: { n: repos.length - ignored, toApprove: repos.filter(repoWaits).length,
      missing: repos.filter((d) => d.missing).length, ignored },
    sessions: { n: ((p && p.sessions) || []).length, byState },
  };
}

/**
 * The projects of a machine in four sections: `toApprove` (declared, unticked, not ignored),
 * `active` (the others that carry a live session: `nSessions`), `others`, `ignored` (ignored
 * and unticked). A session belongs to the project of its name (`repo`). Each section by name,
 * accents ignored.
 */
export function repoSections(repos, sessions) {
  const nBy = new Map();
  for (const s of sessions || []) if (s && s.repo) nBy.set(s.repo, (nBy.get(s.repo) || 0) + 1);
  const named = (d) => ({ ...d, nSessions: nBy.get(d.name) || 0 });
  const sortBy = (a, b) => byText(a.name || a.key, b.name || b.key);
  const all = (repos || []).map(named);
  const ignored = all.filter((d) => d.ignored && !d.checked).sort(sortBy);
  const toApprove = all.filter(repoWaits).sort(sortBy);
  const rest = all.filter((d) => !(d.ignored && !d.checked) && !repoWaits(d));
  return {
    toApprove,
    active: rest.filter((d) => d.nSessions > 0).sort((a, b) => (b.nSessions - a.nSessions) || sortBy(a, b)),
    others: rest.filter((d) => d.nSessions === 0).sort(sortBy),
    ignored,
  };
}

/**
 * The sessions grouped by project: the fullest group first (then by name), the sessions
 * without a project last; within a group by state (`order`: state -> rank), then in the
 * server's order. `items`: `[{s, state}]`. Returns `[{repo, items}]`.
 */
export function sessionGroups(items, order = {}) {
  const groups = new Map();
  (items || []).forEach((x, i) => {
    const k = (x.s && x.s.repo) || null;
    if (!groups.has(k)) groups.set(k, []);
    groups.get(k).push({ ...x, i });
  });
  const rank = (st) => (st in order ? order[st] : 99);
  return [...groups.entries()]
    .map(([repo, l]) => ({ repo, items: l.sort((a, b) => (rank(a.state) - rank(b.state)) || (a.i - b.i)).map(({ i, ...x }) => x) }))
    .sort((a, b) => ((a.repo === null) - (b.repo === null)) || (b.items.length - a.items.length) || byText(a.repo, b.repo));
}

/** The legend of the bar on one line: the first `max` projects, how many others. */
export function legendHead(segs, max = 5) {
  const l = segs || [];
  return { shown: l.slice(0, max), more: Math.max(0, l.length - max) };
}

/**
 * The items whose texts (`fields(item)`: strings) contain the query, accents and case
 * ignored; an empty query keeps them all.
 */
export function filterItems(items, query, fields) {
  const q = foldCard(query).trim();
  if (!q) return items || [];
  return (items || []).filter((x) => fields(x).filter(Boolean).some((v) => foldCard(v).includes(q)));
}

/**
 * Whether a list shows its filter: from FILTER_FROM items (unfiltered); once shown, it stays
 * while it holds a query or the focus, so that it does not vanish under the user's hands when
 * the list goes from 8 to 7 between two refreshes.
 */
export function filterVisible({ n = 0, query = '', focused = false, wasShown = false } = {}) {
  return n >= FILTER_FROM || (wasShown && (String(query).trim() !== '' || focused));
}

/**
 * Which machines are unfolded. `cards`: `machinesSheet().cards` (`{host, token, lively}`);
 * `pendingBy`: machine -> what awaits a decision there; `saved`: machine -> open, the user's
 * own choice, which always wins. One card: open. Up to MANY_MACHINES active machines: those
 * with something to decide or with sessions. Beyond: only those with something to decide.
 * Returns machine -> boolean.
 */
export function defaultExpanded(cards, pendingBy = {}, saved = {}) {
  const l = cards || [];
  const name = (c) => (c.host ? c.host.machine : c.token && c.token.name);
  const many = l.filter((c) => c.lively).length > MANY_MACHINES;
  const out = {};
  for (const c of l) {
    const m = name(c);
    if (typeof saved[m] === 'boolean') { out[m] = saved[m]; continue; }
    const decide = (pendingBy[m] || 0) > 0;
    const busy = !!(c.host && (c.host.sessions || []).length);
    out[m] = l.length === 1 || decide || (!many && busy);
  }
  return out;
}

/** The tab shown on a machine: the user's last one, else Sessions if it has any, else Projects. */
export function defaultTab(p, saved) {
  if (TABS.includes(saved)) return saved;
  return p && (p.sessions || []).length ? 'sessions' : 'repos';
}

/**
 * The view state kept across rereads, without the machines that left: `{open: {machine:
 * bool}, tab: {machine: tab}, query: {'machine|tab': text}, shown: {'machine|tab': true}}`.
 * `names`: the machines on screen; null keeps them all (a state read back from storage).
 */
export function mergeViewState(prev, names) {
  const keep = names == null ? null : new Set(names);
  const pick = (o, byMachine) => Object.fromEntries(Object.entries(o && typeof o === 'object' ? o : {})
    .filter(([k]) => !keep || keep.has(byMachine ? k : k.slice(0, k.lastIndexOf('|')))));
  const p = prev || {};
  return { open: pick(p.open, true), tab: pick(p.tab, true), query: pick(p.query, false), shown: pick(p.shown, false) };
}

/**
 * Applies the Work / Personal context filter to the machines list: hides each machine's
 * sessions and declared repositories whose context tags exclude the active mode, while
 * keeping the machine cards themselves (hosts may carry both contexts or tools/settings),
 * untagged/sheetless items, repositories awaiting approval (`repoWaits`), and sessions
 * needing human attention (`sessionNeedsHuman`: waiting, blocked, or unreachable) visible.
 */
export function filterMachinesByContext(machines, claimed, filter, waitingIds = null) {
  const list = Array.isArray(machines) ? machines : [];
  if (!isFiltering(filter)) {
    return { machines: list, hiddenSessions: 0, hiddenRepos: 0 };
  }
  const map = claimed instanceof Map ? claimed : new Map();
  const waits = (s) => !!(s && (
    (waitingIds && waitingIds.has && (waitingIds.has(s.session_id) || waitingIds.has(s.id)))
    || Boolean(s.waiting)
  ));
  let hiddenSessions = 0;
  let hiddenRepos = 0;
  const filtered = list.map((p) => {
    if (!p) return p;
    const rawSessions = Array.isArray(p.sessions) ? p.sessions : [];
    const sessions = rawSessions.filter((s) => s && (
      sessionNeedsHuman(s, waits(s))
      || matchesContextFilter(s.context_tags, filter)
    ));
    hiddenSessions += rawSessions.length - sessions.length;
    const rawRepos = Array.isArray(p.repositories) ? p.repositories : [];
    const repositories = rawRepos.filter((d) => {
      if (!d) return false;
      if (repoWaits(d)) return true;
      const project = map.get(`${p.machine}|${d.key}`);
      return matchesContextFilter(project && project.context_tags, filter);
    });
    hiddenRepos += rawRepos.length - repositories.length;
    return { ...p, sessions, repositories };
  });
  return { machines: filtered, hiddenSessions, hiddenRepos };
}

/**
 * Formats the discreet Machines header suffix announcing hidden sessions and/or projects
 * under the active Work / Personal filter; returns '' when nothing is hidden.
 */
export function formatHiddenMachinesNote(hiddenSessions, hiddenRepos, filter, lang) {
  if (!isFiltering(filter)) return '';
  const parts = [];
  if (hiddenSessions > 0) parts.push(tn('machines.context_hidden_sessions', hiddenSessions));
  if (hiddenRepos > 0) parts.push(tn('machines.context_hidden_repos', hiddenRepos));
  if (!parts.length) return '';
  const modeLabel = contextLabels(lang)[contextMode(filter)];
  return ` · ${parts.join(', ')} (${tp('machines.context_hidden_filter', { mode: modeLabel })})`;
}
