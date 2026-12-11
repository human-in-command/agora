/*
 * Agora v2 — the user's interface, machines-board-pure.js:
 * what the board of the Machines screen says (GH #3): one column per machine, one row per
 * tool, right or project, and in each cell what the machine answers. Also what a tool can do
 * ("know-how"), in plain answers: yes, no, not seen yet.
 *
 * Pure logic (neither DOM nor network): unit tests in tests/front/machines-board.test.mjs.
 */

import { isMine, launchesElsewhere, machineHealth, repoWaits } from './machines-view-pure.js';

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
 * fixed}` (`fixed`: nothing to choose). `toolsOf(host)`: the tools of a machine. The most
 * widespread first, then by name, the deprecated ones last; a tool that is nowhere anymore
 * has no row.
 */
export function toolRows(columns, toolsOf, nameOf = (t) => t) {
  const rows = new Map();
  for (const c of columns || []) {
    for (const o of c.host ? toolsOf(c.host) : []) {
      const state = toolState(o);
      if (state === 'none') continue;
      if (!rows.has(o.outil)) rows.set(o.outil, { tool: o.outil, deprecated: false, cells: new Map() });
      const row = rows.get(o.outil);
      row.deprecated = row.deprecated || !!o.deprecie;
      row.cells.set(c.id, { state: state === 'new' && !c.mine ? 'off' : state, version: o.version || null, fixed: !o.etat });
    }
  }
  return [...rows.values()].sort((a, b) => (a.deprecated - b.deprecated)
    || (places(b.cells) - places(a.cells)) || byText(nameOf(a.tool), nameOf(b.tool)));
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
  const rows = [];
  for (const x of list || []) {
    if (x.kind === 'enrollment') {
      rows.push({ id: x.id, kind: x.kind, key: x.key, label: x.label, items: new Map(), enrollment: x });
      continue;
    }
    const key = x.kind === 'tool' ? x.key : String(x.label).toLowerCase();
    let row = rows.find((r) => r.kind === x.kind && r.key === key && !r.items.has(x.machineId));
    if (!row) {
      row = { id: x.id, kind: x.kind, key, label: x.label, items: new Map(), enrollment: null };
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

// -- what a tool can do
// ---------------------------------------------------------------------------------

/** The plain phrases of the know-how, in order, and the capabilities each one reads. */
export const KNOW_HOW = [
  ['wake', ['agora/session.wake.push']],
  ['state', ['agora/session.busy.read', 'agora/session.activity.read']],
  ['memory', ['agora/session.context.read']],
  ['usage', ['agora/session.tokens.read']],
  ['model', ['agora/session.model.read']],
  ['permission', ['agora/session.permission.answer']],
  ['launch', ['agora/host.session.spawn']],
  ['close', ['agora/session.terminate']],
  ['compact', ['agora/session.compact.trigger']],
  ['effort', ['agora/session.effort.set']],
  ['find', ['agora/host.sessions.list']],
  ['quota', ['agora/account.quota.read']],
  ['models', ['agora/account.models.list']],
];

// "not declared" is what the server says when nothing spoke yet: it is not a refusal.
function answerOf(e) {
  if (!e) return 'unseen';
  if (e.state === 'yes') return 'yes';
  return /^not declared\b/.test(String(e.reason || '')) ? 'unseen' : 'no';
}

/** The strongest of several answers: one yes is a yes, a no beats what was never seen. */
const strongest = (l) => (l.includes('yes') ? 'yes' : l.includes('no') ? 'no' : 'unseen');

/** The tool of a session: what it declared, else the type of its agent. */
export const sessionTool = (s) => (s.declaration && s.declaration.tool) || s.agent_type;

// -- what unticking takes away
// ---------------------------------------------------------------------------------

// The connector reads the approval of a project again at each turn of these tools: unticked,
// their open sessions stop answering.
const APPROVED_EACH_TURN = new Set(['cursor-agent', 'gemini', 'grok', 'opencode', 'vibe']);
// Their launch does not read it.
const LAUNCHED_ANYWAY = new Set(['codex', 'zcode']);
// The name of a project as the server compares it ("my-app" is "my_app").
const sameName = (name) => String(name || '').trim().toLowerCase().replaceAll('-', '_');

/** The open sessions that unticking a tool on a machine cuts off: how many. */
export function toolSessions(p, tool) {
  return ((p && p.sessions) || []).filter((s) => sessionTool(s) === tool).length;
}

/**
 * The open sessions that unticking a project on a machine touches: `{n, stopped, launched}`.
 * `stopped`: how many stop answering until it is ticked again; `launched`: the tools among
 * them that Agora still launches there.
 */
export function projectSessions(p, name) {
  const key = sameName(name);
  const tools = ((p && p.sessions) || []).filter((s) => sameName(s.repo) === key).map(sessionTool);
  return { n: tools.length, stopped: tools.filter((t) => APPROVED_EACH_TURN.has(t)).length,
    launched: [...new Set(tools.filter((t) => LAUNCHED_ANYWAY.has(t)))].sort(byText) };
}

/**
 * What a tool can do, all machines together: one `{id, answer, except}` per phrase of
 * KNOW_HOW, the yes first, then the no, then what was not seen yet. A machine answers by its
 * reachable sessions of that tool (`reachable(session)`) and by what its installation
 * declares. `except`: the machines that answer otherwise ("except laptop").
 */
export function knowHow(tool, machines, reachable = () => true) {
  const heard = (machines || []).map((p) => {
    const voices = [
      ...(p.sessions || []).filter((s) => sessionTool(s) === tool && reachable(s)).map((s) => s.capabilities || {}),
      ...(p.installations || []).filter((i) => i.tool === tool && i.state !== 'absent').map((i) => i.capabilities || {}),
    ];
    return { machine: p.machine, voices };
  }).filter((x) => x.voices.length);
  const rank = { yes: 0, no: 1, unseen: 2 };
  return KNOW_HOW.map(([id, caps]) => {
    const said = heard.map((x) => ({ machine: x.machine,
      answer: strongest(x.voices.flatMap((v) => caps.map((c) => answerOf(v[c])))) }))
      .filter((x) => x.answer !== 'unseen');
    if (!said.length) return { id, answer: 'unseen', except: [] };
    const yes = said.filter((x) => x.answer === 'yes').length;
    const answer = yes * 2 >= said.length ? 'yes' : 'no';
    return { id, answer, except: said.filter((x) => x.answer !== answer).map((x) => x.machine) };
  }).sort((a, b) => rank[a.answer] - rank[b.answer]);
}
