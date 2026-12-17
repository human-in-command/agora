/*
 * Odea v2 — the user's interface, machines-board-pure.js:
 * what the board of the Machines screen says (GH #3): one column per machine, one row per
 * tool, right or project, and in each cell what the machine answers. What a tool can do:
 * tool-sheet-pure.js.
 *
 * Pure logic (neither DOM nor network): unit tests in tests/front/machines-board.test.mjs.
 */

// @ts-check

import { isMine, launchesElsewhere, machineHealth, repoWaits } from './machines-view-pure.js';

/**
 * Type contracts for the board of the Machines screen.
 */
/**
 * @typedef {object} BoardRepo
 * @property {boolean} [ignored]
 * @property {boolean} [checked]
 * @property {string} [name]
 * @property {string} [key]
 *
 * @typedef {object} BoardHost
 * @property {(string|number)} [id]
 * @property {string} [machine]
 * @property {string} [owner]
 * @property {BoardRepo[]} [repositories]
 *
 * @typedef {object} BoardToken
 * @property {(string|number)} [id]
 * @property {string} [name]
 * @property {boolean} [mine]
 *
 * @typedef {object} BoardCardIn
 * @property {(BoardHost|null)} [host]
 * @property {BoardToken} [token]
 *
 * @typedef {object} BoardColumn
 * @property {(string|number)} id
 * @property {string} [name]
 * @property {(BoardHost|null)} host
 * @property {(BoardToken|null)} token
 * @property {boolean} mine
 * @property {(string|null)} owner
 * @property {string} health
 *
 * @typedef {object} MachineTrustRoot
 * @property {string} [state]
 * @property {boolean} [trust_new]
 * @property {string} [path]
 *
 * @typedef {object} MachineTrust
 * @property {string} state
 * @property {MachineTrustRoot[]} roots
 * @property {string[]} trusted
 *
 * @typedef {object} BoardToolEntry
 * @property {string} [etat]
 * @property {string} [outil]
 * @property {string} [version]
 * @property {boolean} [deprecie]
 * @property {(string|number)} [account]
 *
 * @typedef {object} BoardToolCell
 * @property {string} state
 * @property {(string|null)} version
 * @property {boolean} fixed
 * @property {(string|number|null)} account
 *
 * @typedef {object} BoardToolRow
 * @property {string} tool
 * @property {boolean} deprecated
 * @property {Map<(string|number), BoardToolCell>} cells
 *
 * @typedef {object} BoardProjectCell
 * @property {string} state
 * @property {BoardRepo[]} repos
 *
 * @typedef {object} BoardProjectRow
 * @property {string} key
 * @property {string} [name]
 * @property {Map<(string|number), BoardProjectCell>} cells
 *
 * @typedef {object} PendingItemIn
 * @property {string} [id]
 * @property {string} [kind]
 * @property {string} [key]
 * @property {string} [label]
 * @property {(string|number)} [machineId]
 *
 * @typedef {object} PendingRow
 * @property {string} [id]
 * @property {string} [kind]
 * @property {string} [key]
 * @property {string} [label]
 * @property {(string|number)} [machineId]
 * @property {Map<(string|number), PendingItemIn>} items
 * @property {(PendingItemIn|null)} enrollment
 *
 * @typedef {object} BoardSession
 * @property {({tool?: string}|null)} [declaration]
 * @property {string} [agent_type]
 * @property {string} [repo]
 */

const byText = (a, b) => String(a).localeCompare(String(b), 'fr', { sensitivity: 'base' });

// -- the columns
// ---------------------------------------------------------------------------------

/**
 * The columns, from `machinesSheet().cards`: the caller's machines first, in the order
 * served, then each other owner's, by owner. `{id, name, host, token, mine, owner, health}`;
 * `host` is null for a machine only the administration knows.
 */
export function boardColumns(cards) {
  const all = (cards || []).map(({ host, token }) => {
    const mine = host ? isMine(host) : token.mine !== false;
    return { id: host ? host.id : token.id, name: host ? host.machine : token.name, host, token: token || null,
      mine, owner: mine ? null : (host && host.owner) || null, health: machineHealth(host) };
  });
  return [...all.filter((c) => c.mine),
    ...all.filter((c) => !c.mine).sort((a, b) => byText(a.owner || '', b.owner || ''))];
}

// -- the rights of a machine
// ---------------------------------------------------------------------------------

/**
 * "Accept new projects": one answer for the confirmed roots of a machine, each of which
 * carries its own option. `{state: 'on'|'off'|'partial', roots, trusted}` (`trusted`: the
 * paths that accept them); null without a confirmed root.
 */
export function trustOf(p) {
  const roots = ((p && p.inventory && p.inventory.roots) || []).filter((r) => r && r.state === 'confirmed');
  if (!roots.length) return null;
  const trusted = roots.filter((r) => r.trust_new).map((r) => r.path);
  return { state: !trusted.length ? 'off' : trusted.length === roots.length ? 'on' : 'partial', roots, trusted };
}

/** The last folder of a path ("/home/a/src" gives "src"; both separators). */
export function folderName(path) {
  const parts = String(path || '').split(/[\\/]/).filter(Boolean);
  return parts.length ? parts[parts.length - 1] : String(path || '');
}

/** Whether the row "Launch on the other machines" has an answer on one machine at least. */
export function anyLaunchRight(columns, machines) {
  return (columns || []).some((c) => c.host && launchesElsewhere(c.host, machines) !== null);
}

// -- the tools
// ---------------------------------------------------------------------------------

/**
 * What a machine says of a tool, from its entry (`etat`: the installation's state, the
 * owner's choice over it): 'on' (used), 'off' (ignored), 'new' (awaits a choice), 'none' (not
 * there). A tool only its sessions say (no state) is in use, with nothing to choose.
 */
export function toolState(entry) {
  if (!entry || entry.etat === 'absent') return 'none';
  if (entry.etat === 'excluded') return 'off';
  if (entry.etat === 'detected') return 'new';
  return 'on';
}

const places = (cells) => [...cells.values()].filter((x) => x.state !== 'none').length;

/**
 * One row per tool: `{tool, deprecated, cells}`, `cells`: column id -> `{state, version,
 * fixed, account}` (`fixed`: nothing to choose; `account`: the linked subscription
 * account's id, null when the machine declares none). `toolsOf(host)`: the tools of a
 * machine. The most widespread first, then by name, the deprecated ones last; a tool that is
 * nowhere anymore has no row.
 */
export function toolRows(columns, toolsOf, nameOf = (t) => t) {
  /** @type {Map<string, BoardToolRow>} */
  const rows = new Map();
  for (const c of columns || []) {
    for (const o of c.host ? toolsOf(c.host) : []) {
      const state = toolState(o);
      if (state === 'none') continue;
      if (!rows.has(o.outil)) rows.set(o.outil, { tool: o.outil, deprecated: false, cells: new Map() });
      const row = rows.get(o.outil);
      row.deprecated = row.deprecated || !!o.deprecie;
      row.cells.set(c.id, { state: state === 'new' && !c.mine ? 'off' : state, version: o.version || null,
        fixed: !o.etat, account: o.account ?? null });
    }
  }
  return [...rows.values()].sort((a, b) => ((/** @type {number} */ (/** @type {unknown} */ (a.deprecated))) - (/** @type {number} */ (/** @type {unknown} */ (b.deprecated))))
    || (places(b.cells) - places(a.cells)) || byText(nameOf(a.tool), nameOf(b.tool)));
}

/**
 * The provider to show beside a tool when its linked account is not the tool's
 * native provider: the provider itself, or null when the account is the native
 * one, unlinked, or the tool declares no native provider to compare with
 * (then any linked provider is shown). `nativeOf(tool)`: the tool's native
 * provider key, or null.
 */
export function nonNativeProvider(tool, provider, nativeOf) {
  if (!provider) return null;
  const native = nativeOf ? nativeOf(tool) : null;
  return native && provider === native ? null : provider;
}

// -- the projects
// ---------------------------------------------------------------------------------

/**
 * One row per project name: `{name, key, cells}`, `cells`: column id -> `{state, repos}`.
 * 'on': approved; 'off': not; 'new': awaits the caller's choice. Two folders of one name on
 * a machine share its cell (`repos`). An ignored project is not in the board
 * (`ignoredRepos`). The most widespread first, then by name.
 */
export function projectRows(columns) {
  /** @type {Map<string, BoardProjectRow>} */
  const rows = new Map();
  for (const c of columns || []) {
    for (const d of (c.host && c.host.repositories) || []) {
      if (d.ignored && !d.checked) continue;
      const name = d.name || d.key;
      const key = String(name).toLowerCase();
      if (!rows.has(key)) rows.set(key, { key, name, cells: new Map() });
      const cells = rows.get(key).cells;
      if (!cells.has(c.id)) cells.set(c.id, { state: 'off', repos: [] });
      const cell = cells.get(c.id);
      cell.repos.push(d);
      if (d.checked) cell.state = 'on';
      else if (cell.state !== 'on' && c.mine && repoWaits(d)) cell.state = 'new';
    }
  }
  return [...rows.values()].sort((a, b) => (b.cells.size - a.cells.size) || byText(a.name, b.name));
}

/** The projects set aside on a machine (ignored and unticked), by name. */
export function ignoredRepos(p) {
  return ((p && p.repositories) || []).filter((d) => d.ignored && !d.checked)
    .sort((a, b) => byText(a.name || a.key, b.name || b.key));
}

// -- what awaits a decision
// ---------------------------------------------------------------------------------

/**
 * The pending decisions as rows of the board: the same tool, project, account or folder
 * awaiting on several machines is one row. `list`: `pendingActions()`. Each row: `{id, kind,
 * key, label, items}`, `items`: machine id -> its decision (none for an enrollment, which
 * carries it in `enrollment`).
 */
export function pendingRows(list) {
  /** @type {PendingRow[]} */
  const rows = [];
  for (const x of list || []) {
    if (x.kind === 'enrollment') {
      rows.push({ id: x.id, kind: x.kind, key: x.key, label: x.label, items: /** @type {Map<string | number, PendingItemIn>} */ (new Map()), enrollment: x });
      continue;
    }
    const key = x.kind === 'tool' ? x.key : String(x.label).toLowerCase();
    let row = rows.find((r) => r.kind === x.kind && r.key === key && !r.items.has(x.machineId));
    if (!row) {
      row = { id: x.id, kind: x.kind, key, label: x.label, items: /** @type {Map<string | number, PendingItemIn>} */ (new Map()), enrollment: null };
      rows.push(row);
    }
    row.items.set(x.machineId, x);
  }
  return rows;
}

/** The rows that no pending decision already shows above. `kind`: 'tool' or 'repository'. */
export function withoutPending(rows, pending, kind) {
  const shown = new Set((pending || []).filter((r) => r.kind === kind).map((r) => r.key));
  return (rows || []).filter((r) => !shown.has(kind === 'tool' ? r.tool : r.key));
}

// -- the sessions of a tool
// ---------------------------------------------------------------------------------

/** The tool of a session: what it declared, else the type of its agent. */
export const sessionTool = (s) => (s.declaration && s.declaration.tool) || s.agent_type;

// -- what unticking takes away
// ---------------------------------------------------------------------------------

// The tools whose open sessions stop answering in a project that is unticked.
const STOPPED_WITH_PROJECT = new Set(['cursor-agent', 'gemini', 'grok', 'opencode', 'pi', 'dsh', 'vibe']);
// The name of a project as the server compares it ("my-app" is "my_app").
const sameName = (name) => String(name || '').trim().toLowerCase().replaceAll('-', '_');

/** The open sessions that unticking a tool on a machine cuts off: how many. */
export function toolSessions(p, tool) {
  return ((p && p.sessions) || []).filter((s) => sessionTool(s) === tool).length;
}

/**
 * The open sessions that unticking a project on a machine touches: `{n, stopped}`.
 * `stopped`: how many stop answering until it is ticked again.
 */
export function projectSessions(p, name) {
  const key = sameName(name);
  const tools = ((p && p.sessions) || []).filter((s) => sameName(s.repo) === key).map(sessionTool);
  return { n: tools.length, stopped: tools.filter((t) => STOPPED_WITH_PROJECT.has(t)).length };
}
