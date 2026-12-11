/*
 * Agora v2 — the user's interface, machines-view-pure.js:
 * the view logic of the "Machines" screen (GH #3): when the beat
 * tick may skip a rebuild, and the view state kept from one rebuild to the next.
 *
 * Also what awaits a decision, the state of a machine and the project filter. What the board
 * itself says is in machines-board-pure.js.
 *
 * Pure logic (neither DOM nor network; imports only `foldCard` of machines-pure.js): unit
 * tests in tests/front/machines-view.test.mjs.
 */

import { foldCard } from './machines-pure.js';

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

// -- what awaits a decision (GH #3)
// -------------------------------------------------------------------------------
//
// What awaits a decision on the user's own machines, in one flat list: enrollments (platform
// administrator only, the one line across owners), projects to approve, tools and accounts
// to confirm, roots to confirm. One source for the rows at the top of the board and the
// bead of each machine on a phone. A machine of someone else (`mine: false`, which only the platform
// administrator sees) never enters it: inventory choices are accepted from the owner only.
// A server that does not say `mine` lists only the caller's machines: absent counts as mine.

/** The order of the kinds: the many projects of a new machine do not push the rest down. */
export const PENDING_KINDS = ['enrollment', 'tool', 'tool_account', 'root', 'repository'];

/** How many rows stand at the top before "See the N others". */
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

/**
 * Whether a project of a machine waits for a choice: declared, and neither approved, nor
 * unticked by its owner (that is a choice), nor ignored.
 */
export const repoWaits = (d) => !!d && d.declared !== false && !d.checked && d.state !== 'excluded' && !d.ignored;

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
    const base = { machineId: p.id, machine: p.machine, enabled: g.enabled, reason: g.reason };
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

/** The rows at the top: the first `n` shown, the count of the others. */
export function capPending(list, n = PENDING_VISIBLE) {
  const l = list || [];
  return { visible: l.slice(0, n), rest: Math.max(0, l.length - n) };
}

/** How many decisions await on one machine (its bead on a phone), from the same list. */
export function pendingFor(list, machineId) {
  return (list || []).filter((x) => x.kind !== 'enrollment' && x.machineId === machineId).length;
}

/**
 * Where the focus goes once the line `id` is decided and the view reread: the line that
 * follows it in the list read before the action, else the one before, else null (the
 * title). `list`: the list before the action.
 */
export function focusAfter(list, id) {
  const l = list || [];
  const i = l.findIndex((x) => x.id === id);
  if (i < 0) return null;
  if (i + 1 < l.length) return l[i + 1].id;
  return i > 0 ? l[i - 1].id : null;
}

// -- one machine
// ---------------------------------------------------------------------------------

/** From how many items (unfiltered) a list gets its filter. */
export const FILTER_FROM = 8;

/**
 * The state of a machine's connector: 'cut' (no token left: it can no longer call Agora),
 * 'live', 'away' (it no longer answers: switched off, most often), 'no_service' (sessions
 * but no connector), 'declared_only' (neither).
 */
export function machineHealth(p) {
  const c = p && p.connector;
  if (p && p.access_cut) return 'cut';
  if (c) return c.alive ? 'live' : 'away';
  return p && (p.sessions || []).length ? 'no_service' : 'declared_only';
}

/**
 * Whether the agents of machine `p` may launch sessions on its owner's other machines, as
 * a box to check: true or false; null when there is nothing to decide (another owner's
 * machine, or no other machine among `machines` to launch on).
 */
export function launchesElsewhere(p, machines) {
  if (!p || typeof p.launches_elsewhere !== 'boolean') return null;
  return (machines || []).some((m) => m.id !== p.id && isMine(m)) ? p.launches_elsewhere : null;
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

/** The panels a machine can open under the heads of the board. */
export const PANELS = ['folders', 'details'];

/**
 * The view state kept across rereads and for the browser session: the machine selected on a
 * phone (`sel`), the tool whose know-how is unfolded (`tool`), the open panel (`panel`: `{id,
 * kind}`), the project filter (`query`, `shown`). What names a machine that left is dropped.
 * `ids`: the machines on screen; null keeps them all (a state read back from storage).
 */
export function mergeViewState(prev, ids) {
  const p = prev && typeof prev === 'object' ? prev : {};
  const here = (id) => id != null && (ids == null || ids.some((x) => String(x) === String(id)));
  const panel = p.panel && PANELS.includes(p.panel.kind) && here(p.panel.id) ? { id: p.panel.id, kind: p.panel.kind } : null;
  return { sel: here(p.sel) ? p.sel : null, tool: typeof p.tool === 'string' ? p.tool : null, panel,
    query: typeof p.query === 'string' ? p.query : '', shown: p.shown === true };
}
