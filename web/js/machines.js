/*
 * Agora v2 — the user's interface, machines.js:
 * the "Machines" screen, as one board (GH #3): a column per machine, and in rows what the
 * user decides. At the top, each machine: its sphere (a dot per session, machine-sphere.js),
 * its name, its state, "···"; below, what awaits a decision; then the rights of the machine (launch on the others, accept new projects), its
 * tools (a click on the name opens its sheet) and its projects, under their
 * filter. On a phone, one machine at a time: a rail of the machines, and the sheet of the
 * one in the middle. What is rare stands behind "···": its sessions (the Sessions screen),
 * its folders, its details (connector, accounts, administration drawn by admin.js), and
 * "Reconnect" on one that is off. "Connect a machine" stands in the corner of the board
 * (machine-connect.js); at the foot, the ignored projects, the machines at rest and the
 * removed ones. Two more views, drawn by tool-sheet.js: /machines/tools/<tool>, the sheet of
 * a tool, and /machines/tools, all of them side by side.
 *
 * What a cell says is computed in machines-board-pure.js. The lines of a project on a
 * machine (`repoLine`, `sectionIgnores`) are also drawn by the Projects screen, with the
 * same action. The accounts and their quotas have their own screen (subscriptions.js).
 * Code, API routes and internal names keep "poste".
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, ago, api, clear, errorBox, h, navigate, sessionState, svgIcon, tag, toolName,
  when } from './core.js';
import { isPlatformAdmin, setBadge } from './state.js';
import { enrollCard, enrollDesk, freshAnnouncement, machineAdmin, readAdminMachines,
  readEnrollments, removedBlock } from './admin.js';
import { connectButton, connecting, connectPanel, reconnectButton, reconnectPanel,
  toggleReconnect } from './machine-connect.js';
import { canReconnect } from './machine-connect-pure.js';
import { connectableTools, OUTILS, providerName } from './outils.js';
import { toolIcon } from './tool-icons.js';
import { machineSphere } from './machine-sphere.js';
import { doOpenMenu } from './session-actions.js';
import { localizeServerText, tn, tp } from './i18n-pure.js';
import { contextLabels, contextMode, projectSpaceLabel } from './context-filter-pure.js';
import { currentContextFilter, currentSpaces } from './context-filter.js';
import { machineLentSummaryLine, readDispositions } from './layouts.js';
import { deprecatedMark, machinesSheet, mergeCandidates, repoSlot, repoZdrToggle, rootOption, toolsInOrder,
  trustedRoots } from './machines-pure.js';
import { machineSessionsPath } from './sessions-pure.js';
import { placeRepositories, projectPath, sheetlessPath } from './repositories-pure.js';
import { missedTick } from './core-pure.js';
import { capPending, filterItems, filterVisible, focusAfter, isMine, launchesElsewhere, machineHealth,
  mergeViewState, pendingActions, pendingFor, restorable, sameSkip, sameSnapshot, snapshotOf,
  typingSkip } from './machines-view-pure.js';
import { anyLaunchRight, boardColumns, folderName, ignoredRepos, nonNativeProvider, pendingRows, projectRows, projectSessions,
  toolRows, toolSessions, trustOf, withoutPending } from './machines-board-pure.js';
import { compareLink, placeToolStrip, toolComparison, toolSheet } from './tool-sheet.js';
import { toolPath, toolsTarget } from './tool-sheet-pure.js';

// -- machines (the directory)
// ------------------------------------------------------------
//
// GET /api/v3/machines: each machine, its inventory (tools, roots, accounts: to confirm,
// confirmed, excluded, the owner's choices), its live sessions (state, presence,
// capabilities) and the accounts it consumes (the accounts themselves, with their quotas,
// are on the Subscriptions screen).

// The tables below carry keys, translated at use (`tp`): the interface language can change
// after module load.
// The state of an inventory item (the owner's choice): [label key, class, help key].
const INV_STATE = {
  detected: ['machines.inv_to_confirm', 'nonoff', 'machines.inv_to_confirm_tip'],
  confirmed: ['machines.inv_confirmed', 'op', 'machines.inv_confirmed_tip'],
  excluded: ['machines.inv_excluded', 'faint', 'machines.inv_excluded_tip'],
  absent: ['machines.inv_gone', 'faint', 'machines.inv_gone_tip'],
};

/** A line icon (viewBox 24), text color. */
const STROKES = {
  chevron: ['m9 6 6 6-6 6'],
  check: ['m5 12.5 4.5 4.5L19 7.5'],
  dash: ['M6 12h12'],
};
function icon(kind) {
  return svgIcon(STROKES[kind], { viewBox: '0 0 24 24', className: `mc-ic mc-ic-${kind}`, strokeWidth: kind === 'chevron' ? 1.8 : 2.8 });
}

/**
 * An interface action: buttons blocked during the call, the view reread after; the error
 * shows in `msg`. `reload` reads the view that shows the line: the Machines screen by
 * default, the Projects screen for the line of a project on its machine.
 */
export async function action(buttons, msg, call, reload = loadMachineScreen) {
  buttons.forEach((b) => { b.disabled = true; });
  clear(msg);
  try {
    await call();
    await reload();
  } catch (e) {
    buttons.forEach((b) => { b.disabled = false; });
    if (e.status !== 401) msg.appendChild(errorBox(e));
  }
}

/**
 * An account in a machine's inventory: its name only, since its quotas are in "Accounts",
 * once.
 */
function summaryAccount(c) {
  return h('span', { class: 'account-summary' },
    h('b', { text: `${c.provider_label} · ${c.label}` }),
    c.stable_identifier ? null : h('span', { class: 'faint', text: c.local_to ? tp('machines.resume_local_to', { machine: c.local_to }) : ' · local' }),
    h('span', { class: 'faint', text: tp('machines.resume_account') }));
}

/**
 * The system of a machine in one short line ("Ubuntu 24.04", "macOS 15.1", "Windows 11",
 * "WSL · Ubuntu 24.04"), and its detail in a tooltip. null if the machine did not say.
 */
function lineSystem(sys) {
  if (!sys || !sys.os) return null;
  const v = sys.version || '';
  let brief;
  if (sys.os === 'linux') brief = (sys.wsl ? 'WSL · ' : '') + (v || 'Linux');
  // "Windows 11 (build 26200)": the connector already says "Windows".
  else if (sys.os === 'windows') brief = /^windows\b/i.test(v) ? v : 'Windows' + (v ? ' ' + v : '');
  else if (sys.os === 'darwin') brief = 'macOS' + (v ? ' ' + v : '');
  else brief = sys.os + (v ? ' ' + v : '');
  const detail = [sys.arch, sys.kernel ? tp('machines.kernel', { noyau: sys.kernel }) : null,
    sys.measured_at ? tp('machines.said_by', { qui: tp(sys.source === 'connector' ? 'machines.the_connector' : 'machines.the_hook'), ago: ago(sys.measured_at) }) : null]
    .filter(Boolean).join(' · ');
  return h('span', { class: 'mc-sys', title: detail, text: brief });
}

/**
 * The machine's connector, in one tag (version and last wait in a tooltip); "no Agora
 * service on this machine" if the machine has sessions but no connector (their capabilities
 * remain undeclared). The word "connector" stays the technical precision of the tooltip, the
 * visible text speaks plain words.
 */
export function tagConnector(p) {
  const c = p.connector;
  const health = machineHealth(p);
  if (health === 'declared_only') return null;
  if (health === 'cut') return tag(tp('machines.access_cut'), 'warn mc-conn', tp('machines.access_cut_tip'));
  if (health === 'no_service') return tag(tp('machines.no_service'), 'faint mc-conn', tp('machines.no_service_tip'));
  const detail = [c.version ? tp('machines.connector_version', { version: c.version }) : tp('machines.connector'),
    c.fingerprint ? tp('machines.connector_package', { empreinte: c.fingerprint }) : null,
    c.declared_at ? tp('machines.connector_declared', { ago: ago(c.declared_at) }) : null,
    c.seen_at ? tp('machines.connector_last_seen', { ago: ago(c.seen_at) }) : null]
    .filter(Boolean).join(' · ');
  if (health === 'live') return tag(tp('machines.connected'), 'op mc-conn vivant', detail);
  return tag(c.seen_at ? tp('machines.away_since', { when: when(c.seen_at) }) : tp('machines.away'), 'faint mc-conn', detail);
}

/**
 * Whether the folder browser walks the roots ("folders browsable from Agora"); the roots
 * themselves are at the head of their repository groups. null: nothing to say.
 */
function machineFlow(p) {
  const capabilities = Object.entries(p.capabilities || {});
  if (!p.connector || !capabilities.length) return null;
  return h('div', { class: 'mc-flow' }, capabilities.map(([, e]) => (e.state === 'yes'
    ? h('span', { title: e.via || null, text: tp('machines.folders_browsable') })
    : h('span', { class: 'faint', title: localizeServerText(e.reason) || null, text: tp('machines.folders_not_browsable') }))));
}

/**
 * The tools of a machine: installations declared by its connector (with their state), those
 * of its inventory (detected, excluded), then those its sessions say (without a connector:
 * nothing to confirm).
 */
function machineTools(p) {
  const out = new Map();
  for (const i of p.installations || []) {
    out.set(i.tool, { outil: i.tool, version: i.version, etat: i.state, deprecie: !!i.deprecated,
      account: i.tool_account_id ?? null });
  }
  for (const o of (p.inventory && p.inventory.tools) || []) {
    const cur = out.get(o.tool);
    if (!cur) out.set(o.tool, { outil: o.tool, version: o.version, etat: o.state, deprecie: !!o.deprecated });
    else {
      if (cur.etat !== 'absent') cur.etat = o.state;
      if (!cur.version) cur.version = o.version;
      if (o.deprecated) cur.deprecie = true;
    }
  }
  const sessions = [];
  for (const s of p.sessions || []) {
    const o = s.declaration && s.declaration.tool ? s.declaration.tool : s.agent_type;
    const v = s.declaration && s.declaration.version;
    sessions.push({ tool: o });
    const cur = out.get(o);
    if (!cur) out.set(o, { outil: o, version: v || null, deprecie: false });
    else if (!cur.version && v) cur.version = v;
  }
  // The server's order (installations and inventory), not insertion order, which let a
  // deprecated one stand before a merely inventoried tool.
  return toolsInOrder(p.installations, p.inventory && p.inventory.tools, sessions)
    .map((id) => out.get(id)).filter(Boolean);
}

/** The two choices on a line: a tool is used or ignored, the rest confirmed or excluded. */
function choiceWords(kind) {
  return kind === 'tool' ? [tp('machines.use'), tp('machines.ignore')] : [tp('machines.confirm'), tp('machines.exclude')];
}

/**
 * A line of the inventory: what it shows, its state (the user's choice), and the actions
 * "Confirm" / "Exclude" when the machine has a connector (`corps`: what the route receives,
 * without the state). A confirmed line is discreet (no tag, "Exclude" on hover, always
 * visible on touch); what awaits an action keeps its own.
 */
function lineInv(p, content, state, body, title) {
  const and = INV_STATE[state];
  const msg = h('div', { class: 'inv-msg', role: 'status' });
  const buttons = [];
  if (p.connector && isMine(p) && body && state !== 'absent') {
    const [yes, no] = choiceWords(body.kind);
    if (state !== 'confirmed') buttons.push(h('button', { class: 'btn small primary', type: 'button', text: state === 'excluded' ? tp('machines.restore') : yes, dataset: { etat: 'confirmed' } }));
    if (state !== 'excluded') buttons.push(h('button', { class: 'btn small', type: 'button', text: no, dataset: { etat: 'excluded' } }));
    buttons.forEach((b) => b.addEventListener('click', () => action(buttons, msg, () =>
      api('POST', '/api/v3/ui/machines/choices', { machine_id: p.id, state: b.dataset.etat, ...body }))));
  }
  return h('div', { class: 'inv-line' + (state === 'detected' ? ' a-confirmer' : '') + (state === 'excluded' || state === 'absent' ? ' exclu' : '')
    + (state === 'confirmed' ? ' discret' : ''), title: title || null },
    h('div', { class: 'inv-what' }, content),
    and && state !== 'confirmed' ? tag(tp(and[0]), and[1], tp(and[2])) : null,
    buttons.length ? h('div', { class: 'inv-actions' }, buttons) : null,
    msg);
}

/** A group of the inventory, under its title; null if empty. */
function groupInv(title, lines) {
  return lines.length ? h('div', { class: 'inv-group' }, title ? h('div', { class: 'inv-title', text: title }) : null, lines) : null;
}

/** The accounts of a machine as inventory lines. */
function accountsLines(p, accounts) {
  return accounts.map((c) => {
    const view = (c.machines || []).find((x) => x.machine === p.machine) || {};
    return lineInv(p, summaryAccount(c), view.state || 'detected', { kind: 'tool_account', tool_account_id: c.id },
      view.state === 'excluded' ? tp('machines.account_excluded_tip') : null);
  });
}

// -- projects and roots
// ---------------------------------------------------------------------------
//
// A project is approved on a machine from the Projects screen, on its sheet
// under its machine: the same lines as here (`repoLine`, `sectionIgnores`),
// the same action (POST /v3/ui/machines/choices, then the view reread). The
// board holds one disc per project and machine; the panel "Folders" of a machine, its
// roots, each with its option "Trust new projects" (its security).

/**
 * A choice box (repository, or root option): checked = `confirmed`, unchecked = `excluded`; the
 * view rereads, or the box goes back and the error shows in `msg`.
 */
function choiceSlot(p, checked, body, label, msg, reload) {
  const input = h('input', { type: 'checkbox', checked: checked, disabled: !p.connector || !isMine(p),
    'aria-label': label });
  input.addEventListener('change', () => action([input], msg, async () => {
    try {
      await api('POST', '/api/v3/ui/machines/choices', { machine_id: p.id, state: input.checked ? 'confirmed' : 'excluded', ...body });
    } catch (e) { input.checked = !input.checked; throw e; }
  }, reload));
  return input;
}

/**
 * The read-only context label of the project a repository belongs to (Pro, Perso, Tous / Work, Personal, All),
 * shown next to ZDR; null when the repository has no project or the project no tag.
 */
function contextBadge(project) {
  const text = projectSpaceLabel(project && project.spaces, project && project.all_spaces, currentSpaces());
  return text ? h('span', { class: 'dp-ctx', title: contextLabels().tag_group, text }) : null;
}

/** Toggle ZDR requirement for a repository ("ZDR required" / "ZDR not required"). */
function zdrButton(p, d, msg, reload) {
  const z = repoZdrToggle(d);
  const b = h('button', {
    class: z.cssClass,
    type: 'button',
    disabled: !p.connector || !isMine(p),
    'aria-pressed': String(z.required),
    'aria-label': z.ariaLabel,
    title: z.tip,
    text: z.label,
  });
  b.addEventListener('click', () => action([b], msg, () =>
    api('POST', '/api/v3/ui/machines/choices', {
      machine_id: p.id,
      kind: 'repository_zdr',
      key: d.key,
      state: z.to,
    }), reload));
  return b;
}

/**
 * The line of a project on a machine: its box, name and path, ZDR toggle, what approves
 * it (its root) or what awaits it, its tools. `p`: the machine (`machine`, `connector`,
 * its inventory); `reload`: what rereads the view that shows the line. Also shown on the
 * sheet of the project, under its machine. `project`: the project the repository belongs to,
 * when known, for its context label (its own sheet needs none).
 */
export function repoLine(p, d, trust, reload, project = null) {
  const c = repoSlot(d, trust);
  const msg = h('div', { class: 'inv-msg', role: 'status' });
  const input = choiceSlot(p, c.coche, { kind: 'repository', key: d.key },
    tp(c.coche ? 'machines.uncheck_repo' : 'machines.approve_repo', { depot: d.name }), msg, reload);
  return h('div', { class: `inv-line dp-line ${c.classe}`.trim(),
    title: [d.path, d.tools.length ? d.tools.map(toolName).join(', ') : null, c.aide].filter(Boolean).join('\n') },
    h('label', { class: 'dp-slot' }, input,
      h('span', { class: 'inv-what' }, h('b', { text: d.name }), ' ',
        h('span', { class: 'mono dp-path', text: d.path }),
        d.tools.length ? h('span', { class: 'faint', text: ` · ${d.tools.map(toolName).join(', ')}` }) : null)),
    zdrButton(p, d, msg, reload),
    contextBadge(project),
    c.etiquette ? tag(c.etiquette[0], c.etiquette[1], c.aide) : null,
    // A proposed project one wants neither to approve nor to see.
    !c.coche && d.declared !== false ? dismissButton(p, d, true, msg, reload) : null,
    c.note ? h('div', { class: 'dp-note', text: c.note }) : null,
    msg);
}

/** "Ignore" (or "Stop ignoring") a proposed project. */
function dismissButton(p, d, ignored, msg, reload) {
  const b = h('button', { class: 'btn small', type: 'button', disabled: !p.connector || !isMine(p),
    text: ignored ? tp('machines.ignore') : tp('machines.unignore'),
    title: ignored ? tp('machines.ignore_tip') : tp('machines.unignore_tip') });
  b.addEventListener('click', () => action([b], msg, () =>
    api('POST', '/api/v3/ui/machines/projects/dismiss', { machine_id: p.id, key: d.key, ignored }), reload));
  return b;
}

/** The ignored projects of a machine, one line each, "Stop ignoring". */
function ignoredLines(p, ignoredOnes, reload, claimed) {
  return ignoredOnes.map((d) => {
    const msg = h('div', { class: 'inv-msg', role: 'status' });
    const tools = d.tools || [];
    return h('div', { class: 'inv-line dp-line', title: d.path },
      h('span', { class: 'inv-what' }, h('b', { text: d.name }), ' ',
        h('span', { class: 'mono dp-path', text: d.path }),
        tools.length ? h('span', { class: 'faint', text: ` · ${tools.map(toolName).join(', ')}` }) : null),
      claimed ? contextBadge(claimed.get(`${p.machine}|${d.key}`)) : null,
      dismissButton(p, d, false, msg, reload), msg);
  });
}

/** The folded section "Ignored (N)" of a machine. */
export function sectionIgnores(p, ignoredOnes, reload, claimed = null) {
  if (!ignoredOnes.length) return null;
  return h('details', { class: 'dp-ignores', dataset: { key: `ignored|${p.machine}` } },
    h('summary', { class: 'dp-under-title', text: tp('machines.ignored_n', { n: ignoredOnes.length }) }),
    ignoredLines(p, ignoredOnes, reload, claimed));
}

/** The option "Trust new projects" of a confirmed root of the machine. */
function trustOption(p, r, o) {
  const msg = h('div', { class: 'inv-msg', role: 'status' });
  return h('div', { class: 'mc-trust' },
    h('label', { class: 'dp-option', title: o.aide },
      choiceSlot(p, o.coche, { kind: 'trusted_root', key: r.path },
        tp('machines.trust_new_under', { libelle: o.libelle, racine: r.path }), msg),
      h('span', { text: o.libelle })),
    o.note ? h('div', { class: 'dp-note', text: o.note }) : null,
    msg);
}

/**
 * The roots of the machine: each one as an inventory line (confirm, exclude),
 * followed by its option "Trust new projects" when it is confirmed.
 */
function rootBlocks(p, roots) {
  const out = [];
  for (const r of roots) {
    out.push(lineInv(p, h('span', { class: 'mono inv-path', text: r.path }), r.state,
      { kind: 'root', key: r.path }, tp('machines.root_tip')));
    const option = rootOption(r);
    if (option) out.push(trustOption(p, r, option));
  }
  return out;
}

// -- the view state
// ---------------------------------------------------------------------------------
//
// What is unfolded (a machine's panel), the machine chosen on a phone and
// the project filter are the user's: kept across rereads and for the browser session.

const VIEW_KEY = 'agora.machines.view';
const PHONE = globalThis.matchMedia ? globalThis.matchMedia('(max-width: 760px)') : { matches: false };
let view = readView();
let focusedKey = null;      // the key that had the focus before the rebuild under way
let pendingDrawn = [];      // the decisions last drawn (where the focus goes after an action)
let asking = null;          // the key of the disc whose unticking awaits a confirmation
let focusTarget = null;     // the key to focus once the view is reread ('title': the screen's)
let pendingMore = false;    // "See the N others" unfolded
const examined = new Set(); // the enrollment codes unfolded in place

function readView() {
  try { return mergeViewState(JSON.parse(sessionStorage.getItem(VIEW_KEY)), null); } catch (e) { return mergeViewState(null, null); }
}
function saveView() {
  try { sessionStorage.setItem(VIEW_KEY, JSON.stringify(view)); } catch (e) { /* private mode: kept in memory */ }
}
let target = null;          // the view the address asks: a tool, the comparison; null: the board
let lit = null;             // the tool whose sheet leads to the comparison
let boardScroll = 0;        // where the board was when a tool was opened

/**
 * The address asks the Machines screen for a tool or the comparison (`segments`: after
 * `machines`); the screen is drawn at once from what was read, if it was. `shown`: the
 * Machines screen was already the one displayed.
 */
export function askMachines(segments, shown) {
  const next = toolsTarget(segments);
  const from = target;
  if (JSON.stringify(next) === JSON.stringify(from)) return;
  const page = $('main');
  if (!from && shown) boardScroll = page.scrollTop;
  if (!next) lit = null;
  else if (next.compare) lit = (shown && from && from.tool) || null;
  target = next;
  asking = null;
  if (!lastLoaded || !$('#view-postes .machines-page')) return;
  redraw();
  if (!shown) return;
  page.scrollTop = next ? 0 : boardScroll;
  if (next) $('#view-postes h1').focus({ preventScroll: true });
  else if (from && from.tool) focusOn(`sheet|${from.tool}`);
}

const safeId = (s) => String(s).replace(/[^A-Za-z0-9_-]/g, '_');

/** Draws the screen again as last read. */
function redraw() {
  if (lastLoaded) renderMachineScreen($('#view-postes'), lastLoaded, true);
}

/** Puts the focus on the control of that key. */
function focusOn(key) {
  const el = $(`#view-postes [data-key="${CSS.escape(key)}"]`);
  if (el) el.focus({ preventScroll: true });
}

/** Changes what is unfolded, then draws it. */
function show(change) {
  Object.assign(view, change);
  saveView();
  redraw();
}

// What connecting a machine needs of the screen: drawing it again as read, rereading it, and
// the machines it read.
const CONNECT_VIEW = {
  redraw,
  reload: () => loadMachineScreen(),
  machines: () => (lastLoaded && lastLoaded.data.machines) || [],
};

if (PHONE.addEventListener) {
  PHONE.addEventListener('change', () => {
    const el = $('#view-postes');
    if (el && el.classList.contains('on')) redraw();
  });
}

// -- the cells
// ---------------------------------------------------------------------------------

const CHOICES = '/api/v3/ui/machines/choices';
const message = () => h('div', { class: 'inv-msg mb-msg', role: 'status' });
const SAID = { on: 'machines.used', off: 'machines.ignored', none: 'machines.not_there' };

/** Saves what a control of the board says; it gets the focus back once the view is reread. */
function save(b, msg, call) {
  return action([b], msg, async () => { await call(); focusTarget = b.dataset.key; });
}

/** A disc that only says its state. */
function stillDisc(state, title) {
  return h('span', { class: `mb-disc ${state}`, role: 'img', 'aria-label': title, title },
    state === 'on' ? icon('check') : null);
}

/**
 * A disc to click: filled (`on`) or a ring. `what`: what it is about ("Codex on laptop");
 * `call(on)`: what the click saves. `cost`: what unticking it does to the sessions open
 * there; it is then asked, under the row.
 */
function disc(state, what, key, msg, call, { title = null, gone = false, cost = null } = {}) {
  const on = state === 'on';
  const b = h('button', { class: `mb-disc ${state}${gone ? ' gone' : ''}`, type: 'button', 'aria-pressed': String(on),
    'aria-label': what, title: title || `${what} · ${tp(SAID[state])}`, dataset: { key } }, on ? icon('check') : null);
  return wired(b, on, what, msg, call, cost);
}

/** Wires a disc or a switch: a click saves; with a `cost`, turning it off is asked first. */
function wired(b, on, what, msg, call, cost) {
  const key = b.dataset.key;
  if (!on || !cost) {
    b.addEventListener('click', () => save(b, msg, () => call(!on)));
    return b;
  }
  b.addEventListener('click', () => { asking = key; redraw(); focusOn('ask|no'); });
  if (asking === key) unuseQuestion(what, cost, msg, b, () => call(false));
  return b;
}

/** Under a row: what unticking does to the sessions open there, then "Untick" or "Cancel". */
function unuseQuestion(what, cost, msg, b, call) {
  const back = () => { asking = null; redraw(); focusOn(b.dataset.key); };
  const no = h('button', { class: 'btn small', type: 'button', text: tp('common.cancel'), dataset: { key: 'ask|no' }, onclick: back });
  const yes = h('button', { class: 'btn small danger', type: 'button', text: tp('machines.unuse_do'), dataset: { key: 'ask|yes' } });
  yes.addEventListener('click', () => {
    asking = null;
    action([yes, no, b], msg, async () => { await call(); focusTarget = b.dataset.key; });
  });
  const box = h('div', { class: 'mb-sure', role: 'group', 'aria-label': tp('machines.unuse_ask', { quoi: what }) },
    h('p', null, h('b', { text: tp('machines.unuse_ask', { quoi: what }) }), ' ', cost), yes, no);
  box.addEventListener('keydown', (ev) => { if (ev.key === 'Escape') { ev.stopPropagation(); back(); } });
  msg.replaceChildren(box);
}

/** What unticking a tool on a machine does to its open sessions; null without one. */
function toolCost(c, tool) {
  const n = toolSessions(c.host, tool);
  return n ? tn('machines.unuse_tool', n) : null;
}

/** The same for a project. */
function projectCost(c, name) {
  const { n, stopped } = projectSessions(c.host, name);
  if (!n) return null;
  if (!stopped) return tn('machines.unuse_goes_on', n);
  return stopped === n ? tn('machines.unuse_stops', n) : tn('machines.unuse_some', stopped, { total: n });
}

/** A switch; inert without `call`. */
function toggle(on, what, key, msg, call, { title = null, partial = false } = {}) {
  const b = h('button', { class: `mb-switch${on ? ' on' : ''}${partial ? ' partial' : ''}`, type: 'button', role: 'switch',
    'aria-checked': String(on), 'aria-label': what, title, disabled: !call, dataset: { key } });
  if (call) b.addEventListener('click', () => call(b, msg));
  return b;
}

const onMachine = (what, c) => tp('machines.on_machine', { quoi: what, machine: c.name });
// What the owner can change: their own machine, once its connector has declared it.
const changeable = (c) => !!(c.host && c.mine && c.host.connector);

/** The right "Launch on the other machines" of a machine; null without another one. */
function launchCell(c, msg, machines) {
  const on = c.host ? launchesElsewhere(c.host, machines) : null;
  if (on === null) return null;
  return toggle(on, onMachine(tp('machines.right_launch'), c), `launch|${c.id}`, msg, c.mine ? (b) => save(b, msg,
    () => api('PUT', `/api/v3/ui/machines/${c.id}/launches-elsewhere`, { launches_elsewhere: !on })) : null,
  { title: tp('machines.launches_elsewhere') });
}

/**
 * The right "Accept new projects" of a machine: it holds per folder. One folder: the switch
 * sets it; several: it opens them, each with its own.
 */
function trustCell(c, msg) {
  const t = trustOf(c.host);
  if (!t) return null;
  const one = t.roots.length === 1;
  const on = t.state !== 'off';
  const where = t.state === 'partial' ? tp('machines.trust_in', { dossiers: t.trusted.map(folderName).join(', ') }) : null;
  return [toggle(on, onMachine(tp('machines.right_trust'), c), `trust|${c.id}`, msg, !changeable(c) ? null
    : one ? (b) => save(b, msg, () => api('POST', CHOICES, { machine_id: c.id, kind: 'trusted_root', key: t.roots[0].path,
      state: on ? 'excluded' : 'confirmed' }))
      : () => openPanel(c, 'folders'),
  { title: (t.trusted.length ? t.trusted : t.roots.map((r) => r.path)).join('\n'), partial: t.state === 'partial' }),
  where ? h('small', { text: where }) : null];
}

/** The native provider of a tool (outils.js metadata), or null when it declares none. */
const nativeProviderOf = (t) => (OUTILS[t] || {}).fournisseur || null;

/** " · <provider>" when the cell's linked account is not the tool's native provider. */
function pairSuffix(row, cell, accountsById) {
  const provider = cell && cell.account != null && accountsById ? (accountsById.get(cell.account) || {}).provider : null;
  const p = nonNativeProvider(row.tool, provider, nativeProviderOf);
  return p ? ` · ${providerName(p)}` : '';
}

/** A tool on a machine. */
function toolCell(c, row, msg, accountsById) {
  const cell = row.cells.get(c.id);
  const what = onMachine(toolName(row.tool), c) + pairSuffix(row, cell, accountsById);
  if (!cell) return stillDisc('none', `${what} · ${tp('machines.not_there')}`);
  const state = cell.state === 'new' ? 'off' : cell.state;
  if (cell.fixed || !changeable(c)) return stillDisc(state, `${what} · ${tp(SAID[state])}`);
  return disc(state, what, `tool|${c.id}|${row.tool}`, msg, useTool(c, row.tool), { cost: toolCost(c, row.tool) });
}

const useTool = (c, tool) => (on) => api('POST', CHOICES,
  { machine_id: c.id, kind: 'tool', key: tool, state: on ? 'confirmed' : 'excluded' });

/** The same as a switch, on the sheet of the tool; null where there is nothing to choose. */
function toolSwitch(c, row, msg) {
  const cell = row.cells.get(c.id);
  if (!cell || cell.fixed || !changeable(c)) return null;
  const on = cell.state === 'on';
  const what = onMachine(toolName(row.tool), c);
  const b = toggle(on, what, `tool|${c.id}|${row.tool}`, msg, () => {}, { title: `${what} · ${tp(SAID[on ? 'on' : 'off'])}` });
  return wired(b, on, what, msg, useTool(c, row.tool), toolCost(c, row.tool));
}

/** A project on a machine; several folders of one name there: the disc leads to the project. */
function projectCell(c, row, msg, claimed) {
  const cell = row.cells.get(c.id);
  const what = onMachine(row.name, c);
  if (!cell) return stillDisc('none', `${what} · ${tp('machines.not_there')}`);
  const state = cell.state === 'on' ? 'on' : 'off';
  const d = cell.repos[0];
  const slot = repoSlot(d, trustedRoots((c.host.inventory && c.host.inventory.roots) || []));
  const title = [what, d.path, slot.aide].filter(Boolean).join('\n');
  if (!changeable(c)) return stillDisc(state, title);
  if (cell.repos.length > 1) {
    return h('a', { class: `mb-disc ${state}`, href: projectHref(c.name, d, claimed), 'aria-label': what,
      title: [what, ...cell.repos.map((x) => x.path)].join('\n') }, state === 'on' ? icon('check') : null);
  }
  return disc(state, what, `repo|${c.id}|${d.key}`, msg, (on) => api('POST', CHOICES,
    { machine_id: c.id, kind: 'repository', key: d.key, state: on ? 'confirmed' : 'excluded' }),
  { title, gone: !!d.missing, cost: projectCost(c, d.name || d.key) });
}

/** Where a project of a machine is on the Projects screen: its sheet, or its entry without. */
function projectHref(machine, d, claimed) {
  const project = claimed.get(`${machine}|${d.key}`);
  return project ? projectPath(project.id) : sheetlessPath(machine, d.key);
}

/** The name of a project row, a link to the project. */
function projectName(row, columns, claimed) {
  const first = columns.find((c) => row.cells.has(c.id));
  return h('a', { class: 'mb-name', href: projectHref(first.name, row.cells.get(first.id).repos[0], claimed), text: row.name });
}

/** The name of a tool, with its mark: a click opens its sheet. */
function toolTitle(tool, deprecated) {
  return h('a', { class: 'mb-tool', href: toolPath(tool), dataset: { key: `sheet|${tool}` } },
    h('span', { class: 'mb-tool-ic', 'aria-hidden': 'true' }, toolIcon(tool)),
    h('span', null, toolName(tool), deprecated ? h('small', { text: ` ${deprecatedMark()}` }) : null), icon('chevron'));
}

// -- what awaits a decision
// ---------------------------------------------------------------------------------
//
// First rows of the board, each decision in one click in the cell of its machine; a machine's
// enrollment is examined in place (its editable name, its required refusal reason), never
// decided in one click. Five rows, then "See the N others".

/** One gesture of a pending decision; inert (but focusable and explained) when disabled. */
function pendingButton(x, text, primary, call, buttons, msg) {
  const b = h('button', { class: `btn small${primary ? ' primary' : ''}`, type: 'button', text,
    'aria-label': `${text} · ${x.kind === 'tool' ? toolName(x.label) : x.label} · ${x.machine}`,
    'aria-disabled': x.enabled ? null : 'true', title: x.enabled ? null : tp(x.reason) });
  b.addEventListener('click', () => {
    if (!x.enabled) return;
    const next = focusAfter(pendingDrawn, x.id);
    action(buttons, msg, async () => { await call(); focusTarget = next ? `pending|${next}` : 'title'; });
  });
  buttons.push(b);
  return b;
}

/** The two choices of a decision. */
function pendingChoice(x, msg) {
  const buttons = [];
  const choose = (state) => () => api('POST', CHOICES, { machine_id: x.machineId, state, ...x.body });
  const repository = x.kind === 'repository';
  const [yes, no] = repository ? [tp('machines.approve'), tp('machines.ignore')] : choiceWords(x.kind);
  const title = repository ? [x.detail, (x.tools || []).map(toolName).join(', '),
    tp(x.zdr ? 'machines.zdr_required' : 'machines.zdr_not_required')].filter(Boolean).join('\n') : x.detail;
  return h('div', { class: 'mb-act', title: title || null, dataset: { key: `pending|${x.id}` } },
    pendingButton(x, yes, true, choose('confirmed'), buttons, msg),
    pendingButton(x, no, false, repository
      ? () => api('POST', '/api/v3/ui/machines/projects/dismiss', { machine_id: x.machineId, key: x.key, ignored: true })
      : choose('excluded'), buttons, msg));
}

/** What a pending row is about. `m`: what is drawn. */
function pendingLabel(row, m) {
  const kind = h('small', { text: tp(`machines.pending_kind_${row.kind}`) });
  if (row.kind === 'tool') return [toolTitle(row.key, false), kind];
  if (row.kind !== 'repository') return [h('span', { class: row.kind === 'root' ? 'mono' : null, text: row.label }), kind];
  const x = [...row.items.values()][0];
  return [h('a', { class: 'mb-name', href: projectHref(x.machine, { key: x.key }, m.claimed), text: row.label }),
    kind, contextBadge(m.claimed.get(`${x.machine}|${x.key}`))];
}

/** A machine that asks to enter. */
function enrollmentRow(row, m) {
  const x = row.enrollment;
  const e = m.codes.get(x.key);
  const id = `mb-enroll-${safeId(x.key)}`;
  const open = examined.has(x.key);
  return h('div', { class: 'mb-ask', dataset: { key: `pending|${x.id}` } },
    h('div', null, h('b', { text: x.label }),
      h('small', { text: `${tp('machines.enroll_asks', { code: x.key })}${x.at ? ` · ${ago(x.at)}` : ''}` }),
      h('button', { class: 'btn small primary', type: 'button', text: tp('machines.examine'), 'aria-expanded': String(open), 'aria-controls': id,
        onclick: () => { if (open) examined.delete(x.key); else examined.add(x.key); redraw(); } })),
    e && open ? h('div', { id }, enrollCard(e, loadMachineScreen)) : null);
}

/** "See the N others", or "Reduce"; null when every row shows. */
function pendingMoreButton(rest) {
  return rest ? h('button', { class: 'btn small mb-more-rows', type: 'button', 'aria-expanded': String(pendingMore),
    text: pendingMore ? tp('machines.pending_less') : tn('machines.pending_more', rest), dataset: { key: 'pending-more' },
    onclick: () => { pendingMore = !pendingMore; redraw(); } }) : null;
}

/** After an action: the focus on its control, or on the next decision, else on the title. */
function placeFocusAfterAction(el) {
  if (!focusTarget) return;
  const target = focusTarget;
  focusTarget = null;
  const at = [...el.querySelectorAll('[data-key]')].find((x) => x.dataset.key === target);
  const b = at && (at.matches('button') ? at : at.querySelector('button:not([aria-disabled="true"])'));
  (b || el.querySelector('h1')).focus({ preventScroll: true });
}

// -- a machine: its head, its menu, its panels
// ---------------------------------------------------------------------------------

const working = (s) => sessionState(s) === 'occupee';

/** The sphere of a machine: one dot per open session, lit while its agent works. */
const sphere = (c) => machineSphere(c.id, c.health, c.host ? c.host.sessions : [], working);

/** The sphere at the head of a column; a click opens the machine's sessions. */
function sphereHead(c) {
  const n = c.host ? c.host.sessions.length : 0;
  if (!n) return h('div', { class: 'mb-sphere' }, sphere(c));
  const label = `${c.name} · ${tn('machines.menu_sessions', n)}`;
  return h('div', { class: 'mb-sphere' }, h('a', { href: machineSessionsPath(c.name), 'aria-label': label, title: tn('machines.menu_sessions', n) }, sphere(c)));
}

/** The state of a machine in a few words. */
function machineState(c) {
  if (c.health === 'cut') return h('span', { class: 'mb-state cut', title: tp('machines.access_cut_tip'), text: tp('machines.access_cut') });
  if (c.health === 'live') {
    const n = c.host.sessions.filter(working).length;
    return h('span', { class: 'mb-state', text: n ? tn('machines.working', n) : tp('machines.resting') });
  }
  if (c.health === 'away') {
    const seen = c.host.connector.seen_at;
    return h('span', { class: 'mb-state away', text: seen ? tp('machines.off_since', { quand: when(seen) }) : tp('machines.off') });
  }
  if (c.health === 'no_service') return h('span', { class: 'mb-state away', title: tp('machines.no_service_tip'), text: tp('machines.no_service_short') });
  return h('span', { class: 'mb-state away', title: tp('machines.nothing_declared'), text: tp('machines.nothing_yet') });
}

/** "···": what is rare on a machine. */
function machineMenu(c, m) {
  const b = h('button', { class: 'mb-menu', type: 'button', text: '···', 'aria-haspopup': 'menu', 'aria-expanded': 'false',
    'aria-label': tp('machines.menu_of', { machine: c.name }), dataset: { key: `menu|${c.id}` } });
  const items = () => {
    const out = [];
    const n = c.host ? c.host.sessions.length : 0;
    if (n) out.push({ label: tn('machines.menu_sessions', n), action: () => navigate(machineSessionsPath(c.name)) });
    if (c.host) out.push({ label: tp('machines.folders'), action: () => openPanel(c, 'folders') });
    out.push({ label: tp('machines.details'), action: () => openPanel(c, 'details') });
    if (c.host && c.health !== 'cut' && canReconnect(c.host)) {
      out.push({ label: tp('reconnect.button'), action: () => toggleReconnect(c.host, CONNECT_VIEW) });
    }
    if (c.token && !c.token.is_operator && c.mine) {
      out.push('-');
      if (mergeCandidates(c.token, m.tokensList).length) {
        out.push({ label: tp('admin.merge_dots'), action: () => openPanel(c, 'details', '.mmerge-btn') });
      }
      out.push({ label: tp('admin.retire_dots'), action: () => openPanel(c, 'details', '.mwithdrawal-btn') });
      if (c.token.active_token) {
        out.push({ label: tp('machines.menu_cut'), danger: true, action: () => openPanel(c, 'details', '.mrevoke-btn') });
      }
    }
    return { titre: c.name, items: out };
  };
  b.addEventListener('click', (ev) => { ev.stopPropagation(); doOpenMenu(b, items); });
  return b;
}

/** Opens a panel of a machine; `then`: the button of that panel to press. */
function openPanel(c, kind, then = null) {
  show({ panel: { id: c.id, kind }, sel: c.id });
  const box = document.getElementById('mb-panel');
  if (!box) return;
  box.focus({ preventScroll: true });
  const b = then && box.querySelector(then);
  if (b) {
    const fold = b.closest('details');
    if (fold) fold.open = true;
    b.click();
  }
  (b || box).scrollIntoView({ block: 'nearest' });
}

/** The connector and the system, said in plain lines (they were tooltips of the head). */
function connectorFacts(p) {
  const c = p.connector;
  const sys = p.system;
  const facts = [
    sys && sys.arch ? sys.arch : null,
    sys && sys.kernel ? tp('machines.kernel', { noyau: sys.kernel }) : null,
    c && c.version ? tp('machines.connector_version', { version: c.version }) : null,
    c && c.fingerprint ? tp('machines.connector_package', { empreinte: c.fingerprint }) : null,
    c && c.declared_at ? tp('machines.connector_declared', { ago: ago(c.declared_at) }) : null,
  ].filter(Boolean);
  return facts.length ? h('div', { class: 'mc-facts', text: facts.join(' · ') }) : null;
}

/** The panel "Folders" or "Details" of a machine. */
function machinePanel(c, m) {
  const p = c.host;
  const folders = view.panel.kind === 'folders';
  const roots = (p && p.inventory && p.inventory.roots) || [];
  const accounts = p ? (p.tool_accounts || []).map((id) => m.accountsById.get(id)).filter(Boolean) : [];
  const body = folders
    ? (roots.length ? rootBlocks(p, roots) : h('div', { class: 'faint mb-empty', text: tp('machines.no_root') }))
    : [p ? h('div', { class: 'mb-facts' }, tagConnector(p), lineSystem(p.system)) : null,
      p ? connectorFacts(p) : null, p ? machineFlow(p) : null,
      accounts.length ? groupInv(tp('machines.accounts'), accountsLines(p, accounts)) : null,
      // Shown when agents of this machine are shared with a team; managed on the Teams screen.
      p ? machineLentSummaryLine(p.machine, m.availabilities && m.availabilities.items) : null,
      // Its token, its identities, "Merge…", "Remove…": for the one who administers it.
      c.token ? machineAdmin(c.token, m.tokensList, loadMachineScreen) : null];
  return h('section', { class: 'mb-panel', id: 'mb-panel', tabindex: '-1', 'aria-labelledby': 'mb-panel-title' },
    h('div', { class: 'mb-panel-h' }, h('h2', { id: 'mb-panel-title', text: `${c.name} · ${tp(folders ? 'machines.folders' : 'machines.details')}` }),
      h('button', { class: 'btn small', type: 'button', text: tp('common.close'), onclick: () => show({ panel: null }) })),
    body);
}

/** The panels open under the heads: connecting, reconnecting, a machine's own. */
function openPanels(columns, m) {
  const own = view.panel && columns.find((c) => String(c.id) === String(view.panel.id));
  const out = [connectPanel(CONNECT_VIEW, (p) => machineTools(p).filter((o) => o.etat !== 'excluded' && o.etat !== 'absent').length),
    // The pending codes are examined in the board; the desk keeps its guide and the last
    // decisions.
    connecting() && m.enrollments ? enrollDesk({ pending: { items: [] }, recent: m.enrollments.recent }, loadMachineScreen) : null,
    ...columns.map((c) => (c.host ? reconnectPanel(c.host, CONNECT_VIEW) : null)),
    own ? machinePanel(own, m) : null].filter(Boolean);
  return out.length ? h('div', { class: 'mb-panels' }, out) : null;
}

// -- the board
// ---------------------------------------------------------------------------------

function pageTitle() {
  return h('div', { class: 'machines-title mb-title' }, h('h1', { tabindex: '-1', text: tp('nav.postes') }), connectButton(CONNECT_VIEW));
}

/** A row: its label, then a cell per machine (`cell(column, msg)`), then its message. */
function boardRow(label, columns, cell, cssClass = '') {
  const msg = message();
  return h('div', { class: `mb-row ${cssClass}`.trim() }, h('div', { class: 'mb-label' }, label),
    columns.map((c) => h('div', { class: 'mb-cell' }, cell(c, msg))), msg);
}

function boardSection(title, aside = null) {
  return h('div', { class: 'mb-section' }, h('h2', { text: title }), aside);
}

/** The field that filters the projects; null under FILTER_FROM of them. `draw(query)`. */
function projectFilter(n, draw) {
  if (!filterVisible({ n, query: view.query, focused: focusedKey === 'field|filter|projects', wasShown: view.shown })) {
    view.query = '';
    view.shown = false;
    return null;
  }
  view.shown = true;
  const input = h('input', { type: 'search', class: 'mb-filter', value: view.query, placeholder: tp('machines.search_project'),
    'aria-label': tp('machines.search_project'), autocomplete: 'off', spellcheck: 'false', dataset: { key: 'filter|projects', pollFree: '' } });
  input.addEventListener('input', () => { view.query = input.value; saveView(); draw(input.value); });
  return input;
}

/**
 * The projects, under their filter; nothing when all of them await a decision above.
 * `line(row)`: the row of a project; `total`: how many there are, waiting included.
 */
function projectList(rows, line, title, total) {
  if (!rows.length && total) return null;
  const box = h('div', { class: 'mb-list' });
  const draw = (q) => {
    const found = filterItems(rows, q, (r) => [r.name, ...[...r.cells.values()].flatMap((x) => x.repos.map((d) => d.path))]);
    box.replaceChildren(...(found.length ? found.map(line)
      : [h('div', { class: 'faint mb-empty', text: tp(rows.length ? 'machines.filter_none' : 'machines.no_depot_declared') })]));
  };
  const filter = projectFilter(rows.length, draw);
  draw(view.query);
  return [boardSection(title, filter), box];
}

/** What to do on a machine without any tool. */
const noTool = () => h('p', { class: 'mb-empty', text: tp('machines.no_tool', { tools: connectableTools().join(', ') }) });

function pendingRow(row, columns, m) {
  if (row.kind === 'enrollment') return enrollmentRow(row, m);
  const tool = row.kind === 'tool' ? m.tools.find((r) => r.tool === row.key) : null;
  const project = row.kind === 'repository' ? m.projects.find((r) => r.key === row.key) : null;
  return boardRow(pendingLabel(row, m), columns, (c, msg) => {
    const x = row.items.get(c.id);
    if (x) return pendingChoice(x, msg);
    return tool ? toolCell(c, tool, msg, m.accountsById) : project ? projectCell(c, project, msg, m.claimed) : null;
  }, 'mb-go');
}

/** The board: a column per machine. */
function boardView(columns, m) {
  const toolLine = (r) => boardRow(toolTitle(r.tool, r.deprecated), columns, (c, msg) => toolCell(c, r, msg, m.accountsById));
  const { visible, rest } = capPending(m.pending);
  const tools = withoutPending(m.tools, m.pending, 'tool');
  const rights = [
    anyLaunchRight(columns, m.machines) ? boardRow(tp('machines.right_launch'), columns, (c, msg) => launchCell(c, msg, m.machines), 'mb-right') : null,
    columns.some((c) => trustOf(c.host)) ? boardRow(tp('machines.right_trust'), columns, trustCell, 'mb-right') : null].filter(Boolean);
  return h('div', { class: 'mb-scroll' }, h('div', { class: `mb-board n${Math.min(columns.length, 5)}`, style: `--n:${columns.length}` },
    h('div', { class: 'mb-bands', 'aria-hidden': 'true' }, h('i'), columns.map((c) => h('b', { class: c.health }))),
    h('div', { class: 'mb-row mb-spheres' }, pageTitle(), columns.map(sphereHead)),
    h('div', { class: 'mb-row mb-heads' }, h('div'), columns.map((c, i) => h('div', { class: `mb-head ${c.health}` },
      h('div', { class: 'mb-owner', text: c.owner && c.owner !== (columns[i - 1] || {}).owner ? tp('machines.owned_by', { owner: c.owner }) : '' }),
      h('span', { class: 'mb-machine', text: c.name }), machineState(c),
      c.health === 'cut' && c.host ? reconnectButton(c.host, CONNECT_VIEW) : null, machineMenu(c, m)))),
    openPanels(columns, m),
    (pendingMore ? m.pending : visible).map((r) => pendingRow(r, columns, m)), pendingMoreButton(rest),
    rights.length ? [boardSection(tp('machines.rights')), rights] : null,
    tools.length || !m.tools.length ? [boardSection(tp('machines.tools'), m.tools.length ? compareLink() : null), tools.length ? tools.map(toolLine) : noTool()] : null,
    projectList(withoutPending(m.projects, m.pending, 'repository'), (r) => boardRow(projectName(r, columns, m.claimed), columns,
      (c, msg) => projectCell(c, r, msg, m.claimed)), tp('machines.repos'), m.projects.length)));
}

// -- the phone
// ---------------------------------------------------------------------------------

/** A line of the sheet: its label, then what it holds. */
function sheetLine(label, content, msg, cssClass = '') {
  return h('div', { class: `mb-line ${cssClass}`.trim() }, h('div', { class: 'mb-label' }, label), h('div', { class: 'mb-cell' }, content), msg);
}

/** The sheet of one machine: what awaits, its rights, its tools, its projects. */
function machineSheet(c, m) {
  const line = (label, cell, cssClass) => { const msg = message(); const x = cell(msg); return x ? sheetLine(label, x, msg, cssClass) : null; };
  const here = (r) => r.cells.has(c.id);
  const pending = m.pending.filter((r) => r.kind === 'enrollment' || r.items.has(c.id));
  const { visible, rest } = capPending(pending);
  const rights = [line(tp('machines.right_launch'), (msg) => launchCell(c, msg, m.machines), 'mb-right'),
    line(tp('machines.right_trust'), (msg) => trustCell(c, msg), 'mb-right')].filter(Boolean);
  const tools = withoutPending(m.tools, pending, 'tool').filter(here);
  return h('div', { class: 'mb-sheet' },
    openPanels(m.columns, m),
    c.health === 'cut' && c.host ? reconnectButton(c.host, CONNECT_VIEW) : null,
    (pendingMore ? pending : visible).map((r) => (r.kind === 'enrollment' ? enrollmentRow(r, m)
      : line(pendingLabel(r, m), (msg) => pendingChoice(r.items.get(c.id), msg), 'mb-go'))),
    pendingMoreButton(rest),
    rights.length ? [boardSection(tp('machines.its_rights')), rights] : null,
    tools.length || !m.tools.some(here) ? [boardSection(tp('machines.its_tools'), m.tools.length ? compareLink() : null), tools.length
      ? tools.map((r) => line(toolTitle(r.tool, r.deprecated), (msg) => toolCell(c, r, msg, m.accountsById))) : noTool()] : null,
    projectList(withoutPending(m.projects, pending, 'repository').filter(here),
      (r) => line(projectName(r, [c], m.claimed), (msg) => projectCell(c, r, msg, m.claimed)), tp('machines.its_projects'), m.projects.filter(here).length));
}

/** One machine at a time: the rail of the machines, then the sheet of the one chosen. */
function phoneView(columns, m) {
  const chosen = columns.find((c) => String(c.id) === String(view.sel))
    || columns.find((c) => m.pending.some((r) => r.items.has(c.id))) || columns[0];
  const rail = h('div', { class: 'mb-rail' }, columns.map((c) => {
    const n = pendingFor(pendingDrawn, c.id);
    const on = c === chosen;
    return h('div', { class: `mb-pick ${c.health}${on ? ' on' : ''}`, dataset: { id: String(c.id) } },
      h('button', { class: 'mb-pick-b', type: 'button', 'aria-pressed': String(on), dataset: { key: `pick|${c.id}` }, onclick: () => show({ sel: c.id }) },
        sphere(c), h('span', { class: 'mb-machine' }, c.name, n ? h('i', { class: 'mb-bead', title: tn('machines.to_decide', n), text: String(n) }) : null), machineState(c),
        c.owner ? h('span', { class: 'mb-owner', text: tp('machines.owned_by', { owner: c.owner }) }) : null),
      on ? machineMenu(c, m) : null);
  }));
  // A swipe chooses the machine that stops in the middle.
  let settle = null;
  rail.addEventListener('scroll', () => {
    clearTimeout(settle);
    settle = setTimeout(() => {
      if (!rail.isConnected || rail.dataset.placing) return;
      const middle = rail.scrollLeft + rail.clientWidth / 2;
      const gap = (x) => Math.abs(x.offsetLeft + x.offsetWidth / 2 - middle);
      const nearest = [...rail.children].reduce((a, b) => (gap(b) < gap(a) ? b : a));
      const id = nearest.dataset.id;
      if (id !== String(chosen.id)) show({ sel: columns.find((c) => String(c.id) === id).id });
    }, 140);
  }, { passive: true });
  return h('div', { class: 'mb-phone' }, pageTitle(), rail, machineSheet(chosen, m));
}

/** Centers the machine chosen on the rail, without taking it for a swipe. */
function placeRail(el) {
  const rail = el.querySelector('.mb-rail');
  const on = rail && rail.querySelector('.mb-pick.on');
  if (!on) return;
  rail.dataset.placing = '1';
  rail.scrollLeft = on.offsetLeft + on.offsetWidth / 2 - rail.clientWidth / 2;
  setTimeout(() => { delete rail.dataset.placing; }, 250);
}

/** The ignored projects of the caller's machines, folded; null without any. */
function ignoredSection(columns, claimed) {
  const groups = columns.filter((c) => c.host && c.mine).map((c) => [c, ignoredRepos(c.host)]).filter(([, l]) => l.length);
  if (!groups.length) return null;
  return h('details', { class: 'dp-ignores', dataset: { key: 'ignored|all' } },
    h('summary', { class: 'dp-under-title', text: tp('machines.ignored_n', { n: groups.reduce((n, [, l]) => n + l.length, 0) }) }),
    groups.map(([c, l]) => groupInv(c.name, ignoredLines(c.host, l, loadMachineScreen, claimed))));
}

// -- the view state across the beat's rebuild (GH #3, F4)
// ---------------------------------------------------------------
//
// A field keeps its key from its `data-key`, else its `id`; a fold (`details`) or a
// confirmation box (`[data-keep-hidden]`) from its `data-key`. Checkboxes are not kept:
// their state is the server's.
const FIELDS = 'input:not([type=checkbox]):not([type=radio]), select, textarea';
const keyOf = (n) => n.dataset.key || n.id || null;
let lastSnapshot = null;
let lastLoaded = null;
let renderedAt = 0;          // when the view was last drawn (ms)
let typingSince = null;      // when a beat first waited for the user typing in a filter

/**
 * Whether the user is typing in a non-empty filter of the view. The other fields of the
 * view (an enrollment's name or reason, a removal's cause) keep stopping the beat entirely
 * (`busy`, state.js); a filter is `data-poll-free` and waits a bounded time here.
 */
function typingIn(el) {
  const a = document.activeElement;
  return !!a && el.contains(a) && a.hasAttribute('data-poll-free') && a.value !== '';
}

/** What the user changed in the view, per key, and the key that has the focus. */
function captureView(el) {
  const saved = new Map();
  el.querySelectorAll(FIELDS).forEach((n) => {
    const k = keyOf(n);
    if (!k) return;
    let start = null;
    let end = null;
    try { start = n.selectionStart; end = n.selectionEnd; } catch (e) { /* select, number: no caret */ }
    saved.set(`field|${k}`, { value: n.value, start, end });
  });
  el.querySelectorAll('details[data-key]').forEach((n) => saved.set(`fold|${n.dataset.key}`, { open: n.open }));
  el.querySelectorAll('[data-keep-hidden][data-key]').forEach((n) => saved.set(`box|${n.dataset.key}`, { hidden: n.hidden }));
  const a = document.activeElement;
  const focus = a && el.contains(a) && a !== el ? (a.matches(FIELDS) ? `field|${keyOf(a)}` : keyOf(a)) : null;
  return { saved, focus };
}

/** Puts back on the rebuilt view what `captureView` recorded. */
function restoreView(el, { saved, focus }) {
  el.querySelectorAll(FIELDS).forEach((n) => {
    const r = restorable(saved.get(`field|${keyOf(n)}`), 'field');
    if (!r) return;
    n.value = r.value;
    if (focus === `field|${keyOf(n)}`) {
      n.focus({ preventScroll: true });
      try { n.setSelectionRange(r.start, r.end); } catch (e) { /* no caret */ }
    }
  });
  el.querySelectorAll('details[data-key]').forEach((n) => {
    const r = restorable(saved.get(`fold|${n.dataset.key}`), 'fold');
    if (r) n.open = r.open;
  });
  el.querySelectorAll('[data-keep-hidden][data-key]').forEach((n) => {
    const r = restorable(saved.get(`box|${n.dataset.key}`), 'box');
    if (r) n.hidden = r.hidden;
  });
  if (focus && !focus.startsWith('field|')) {
    const n = [...el.querySelectorAll('[data-key], [id]')].find((x) => keyOf(x) === focus);
    if (n) n.focus({ preventScroll: true });
  }
}

function renderMachineScreen(el, loaded, rendered) {
  const { data, availabilities, directory, tokens, enrollments, announcement } = loaded;
  lastSnapshot = snapshotOf(data, availabilities, directory, tokens, enrollments, announcement, contextMode(currentContextFilter()));
  renderedAt = Date.now();
  typingSince = null;
  const kept = rendered ? captureView(el) : null;
  focusedKey = kept ? kept.focus : null;
  const sheet = machinesSheet(data.machines, tokens && tokens.actives, tokens && tokens.withRetired);
  const columns = boardColumns(sheet.cards);
  view = mergeViewState(view, columns.map((c) => c.id));
  const accountsById = new Map((data.tool_accounts || []).map((c) => [c.id, c]));
  pendingDrawn = pendingActions(data.machines, accountsById, enrollments);
  // What the board draws (the Work / Personal filter applies on the server: sessions and
  // repositories come filtered).
  const m = {
    columns, machines: data.machines, accountsById, availabilities, enrollments,
    claimed: placeRepositories((directory && directory.items) || [], data.machines).claimed,
    tokensList: tokens ? tokens.actives : [],
    codes: new Map(((enrollments && enrollments.pending && enrollments.pending.items) || []).map((e) => [e.user_code, e])),
    pending: pendingRows(pendingDrawn), tools: toolRows(columns, machineTools, toolName), projects: projectRows(columns),
  };
  if (target && columns.length) {
    const options = { phone: PHONE.matches, toolSwitch, toolCell: (c, r, msg) => toolCell(c, r, msg, m.accountsById), message, redraw, lit, msg: message() };
    el.replaceChildren(h('div', { class: 'machines-page mb-page tool-page' },
      target.tool ? toolSheet(target.tool, m, options) : toolComparison(m, options)));
    if (kept) restoreView(el, kept);
    placeToolStrip(el);
    placeFocusAfterAction(el);
    return;
  }
  const body = !columns.length
    ? [pageTitle(), openPanels(columns, m), m.pending.map((r) => pendingRow(r, columns, m)), h('div', { class: 'empty', text: tp('machines.none_yet') })]
    : PHONE.matches ? phoneView(columns, m) : boardView(columns, m);
  el.replaceChildren(h('div', { class: `machines-page mb-page n${Math.min(columns.length, 5)}`, style: `--n:${columns.length}` },
    announcement ? h('div', { class: 'ok-line mannouncement', role: 'status', text: announcement }) : null,
    body,
    ignoredSection(columns, m.claimed),
    sheet.quiet.length ? h('div', { class: 'machines-quiet' }, icon('chevron'),
      tn('machines.idle', sheet.quiet.length),
      h('span', { class: 'mono', text: sheet.quiet.join(' · ') })) : null,
    tokens ? removedBlock(sheet.removed, m.tokensList, loadMachineScreen, CONNECT_VIEW) : null));
  if (kept) restoreView(el, kept);
  placeRail(el);
  placeFocusAfterAction(el);
}

globalThis.addEventListener('agora:context-filter', () => {
  lastSnapshot = null;
  const el = $('#view-postes');
  // A filter change rereads: the server filters sessions and repositories.
  if (el && lastLoaded && el.classList.contains('on')) loadMachineScreen();
});

export async function loadMachineScreen(opts) {
  const el = $('#view-postes');
  // The beat (POLL_MS, slower with the event stream) carries the poll timeout; the user's first load and the reread after an
  // action carry none.
  const tick = !!(opts && opts.delaiMs);
  const now = Date.now();
  if (typingSkip({ tick, typing: typingIn(el), waitingSince: typingSince, now })) {
    if (typingSince == null) typingSince = now;
    return;
  }
  let data;
  let availabilities;
  let directory;
  let tokens = null;        // the administration pages; null when unreadable
  let enrollments = null;   // the enrollment desk; null for anyone but the platform admin
  // A missed tick of an optional read counts like one of the others: the view stays.
  const optional = (read) => read.catch((e) => { if (missedTick(e)) throw e; return null; });
  try {
    const reads = [api('GET', '/api/v3/machines', undefined, opts),
      readDispositions(opts),
      // The directory tells which project each declared repository belongs to; without it,
      // every project leads to its entry without a sheet.
      optional(api('GET', '/api/v3/ui/projects', undefined, opts)),
      // Without the administration, a machine shows neither token nor action.
      optional(readAdminMachines(opts))];
    if (isPlatformAdmin()) reads.push(optional(readEnrollments(opts)));
    [data, availabilities, directory, tokens, enrollments] = await Promise.all(reads);
  } catch (e) {
    if (missedTick(e)) return; // a missed tick: the view stays, the next one starts again
    lastSnapshot = null;
    if (e.status !== 401) clear(el).appendChild(errorBox(e));
    return;
  }
  if (enrollments) setBadge(enrollments.pending.items.length);
  const announcement = freshAnnouncement();
  const loaded = { data, availabilities, directory, tokens, enrollments, announcement };
  lastLoaded = loaded;
  const snap = snapshotOf(data, availabilities, directory, tokens, enrollments, announcement, contextMode(currentContextFilter()));
  const rendered = !!el.querySelector('.machines-page');
  if (sameSkip({ tick, rendered, same: sameSnapshot(lastSnapshot, snap), renderedAt, now: Date.now() })) {
    typingSince = null;
    return;
  }
  renderMachineScreen(el, loaded, rendered);
}
