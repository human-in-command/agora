/*
 * Agora v2 — the user's interface, machines.js:
 * the "Machines" screen (the glossary withdrew "post"), in progressive disclosure (GH #3).
 * At the top, the "To decide on my machines" banner: what awaits the user's decision on the
 * machines they own, one click per line (an enrollment is examined in place). Then one
 * compact line per machine (system, connector, "N to decide", counts; "Reconnect" on one
 * that no longer answers: machine-connect.js) that unfolds into
 * four tabs: Sessions (grouped per project; a link to Sessions, filtered on the machine),
 * Projects (to approve, active, others, ignored), Tools (and the accounts it consumes), and
 * Settings (roots and "Trust new projects", technical capabilities, team, and the
 * administration drawn by admin.js: token, identities, "Revoke…", "Remove…", "Merge…"). At
 * the top of the screen, "Connect a machine", and for the platform admin the enrollment
 * guide and last decisions; at the foot, the machines at rest and the removed ones.
 *
 * The user confirms or excludes in one click each detected tool, root and account. A
 * project is approved on the Projects screen, from its sheet: the lines of a project on a
 * machine (`repoLine`, `sectionIgnores`) are drawn from there too, with the same action.
 * The accounts and their quotas have their own screen (subscriptions.js); here an account
 * is only named. Code, API routes and internal names keep "poste".
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, ago, api, clear, errorBox, ORDER_STATE, SESSION_STATE, sessionState, h,
  svgIcon, tag, toolName, when } from './core.js';
import { isPlatformAdmin, setBadge, stamp } from './state.js';
import { enrollCard, enrollDesk, freshAnnouncement, machineAdmin, readAdminMachines,
  readEnrollments, removedBlock } from './admin.js';
import { connectButton, connectPanel, reconnectButton, reconnectPanel } from './machine-connect.js';
import { connectableTools } from './outils.js';
import { localizeServerText, tn, tp } from './i18n-pure.js';
import { formatDecimal, formatPercent } from './formats-pure.js';
import { contextLabels, contextMode, contextTagLabel } from './context-filter-pure.js';
import { currentContextFilter } from './context-filter.js';
import { GAUGE_THRESHOLD } from './participants.js';
import { machineLentSummaryLine, readDispositions } from './layouts.js';
import { repoBar, capabilitiesByTool, repoSlot, repoZdrToggle, machineSessionStates, missingTag,
  toolLabel, deprecatedMark, gaugeLevel, reliability, rootOption, toolsInOrder,
  trustedRoots, machineSessionsSummary, machinesSheet, sessionsByRepo,
  machinesSubtitle } from './machines-pure.js';
import { machineSessionsPath } from './sessions-pure.js';
import { placeRepositories, projectPath, sheetlessPath } from './repositories-pure.js';
import { missedTick } from './core-pure.js';
import { repoBase } from './tints-pure.js';
import { capPending, defaultExpanded, defaultTab, filterItems, filterVisible, focusAfter,
  isMine, launchesElsewhere, legendHead, machineCounters, machineHealth, mergeViewState, pendingActions,
  pendingCounts, pendingFor, repoSections, repoWaits, restorable, sameSkip, sameSnapshot, sessionGroups, snapshotOf,
  typingSkip } from './machines-view-pure.js';

// -- machines (the directory)
// ------------------------------------------------------------
//
// GET /api/v3/machines: each machine, its inventory (tools, roots, accounts: to confirm,
// confirmed, excluded, the owner's choices), its live sessions (name = role else code, full
// address, state, presence, context gauge, capabilities) and the accounts it consumes (the
// accounts themselves, with their quotas, are on the Subscriptions screen).

// The tables below carry keys, translated at use (`tp`): the interface language can change
// after module load.
// The state of an inventory item (the owner's choice): [label key, class, help key].
const INV_STATE = {
  detected: ['machines.inv_to_confirm', 'nonoff', 'machines.inv_to_confirm_tip'],
  confirmed: ['machines.inv_confirmed', 'op', 'machines.inv_confirmed_tip'],
  excluded: ['machines.inv_excluded', 'faint', 'machines.inv_excluded_tip'],
  absent: ['machines.inv_gone', 'faint', 'machines.inv_gone_tip'],
};
const ACTIONS = [['agora/host.session.spawn', 'machines.gesture_launch'], ['agora/session.terminate', 'machines.gesture_terminate']];
let capabilitiesLabels = null;   // id -> label, read once (GET /v3/capabilities)

async function loadLabelsCapabilities(opts) {
  if (capabilitiesLabels) return capabilitiesLabels;
  try {
    const cat = await api('GET', '/api/v3/capabilities', undefined, opts);
    capabilitiesLabels = {};
    (cat.capabilities || []).forEach((d) => { capabilitiesLabels[d.id] = d.label || d.id; });
  } catch (e) { return {}; }
  return capabilitiesLabels;
}

/** A line icon (viewBox 24), text color. */
const STROKES = {
  ecran: ['M5 4h14a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2z', 'M8 21h8', 'M12 17v4'],
  terminal: ['M5 4h14a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2z', 'M7 9l3 2-3 2', 'M12 14h4'],
  chevron: ['m9 6 6 6-6 6'],
  fleche: ['M5 12h14', 'M13 6l6 6-6 6'],
  equipe: ['M6 8a3 3 0 1 0 6 0a3 3 0 1 0-6 0', 'M3 20c0-3 3-5 6-5s6 2 6 5', 'M17 8v6', 'M14 11h6'],
  // The titles of the card's three columns.
  outil: ['M14.7 6.3a4 4 0 0 0-5.4 5.4L4 17l3 3 5.3-5.3a4 4 0 0 0 5.4-5.4l-2.5 2.5-2.4-.6-.6-2.4z'],
  depot: ['M4 5a2 2 0 0 1 2-2h9l5 5v11a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2z', 'M14 3v5h5'],
  sessions: ['M7 8a3 3 0 1 0 6 0a3 3 0 1 0-6 0', 'M2 20c0-3 3.5-5 8-5s8 2 8 5', 'M16 4.5a3 3 0 0 1 0 6', 'M19 15c2 .6 3 2 3 4'],
};
const NS = 'http://www.w3.org/2000/svg';
function icon(kind) {
  return svgIcon(STROKES[kind], { viewBox: '0 0 24 24', className: `mc-ic mc-ic-${kind}`, strokeWidth: 1.8 });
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
function machineFlow(p, libs) {
  const capabilities = Object.entries(p.capabilities || {});
  if (!p.connector || !capabilities.length) return null;
  return h('div', { class: 'mc-flow' }, capabilities.map(([id, e]) => (e.state === 'yes'
    ? h('span', { title: [libs[id] || id, e.via].filter(Boolean).join('\n'), text: tp('machines.folders_browsable') })
    : h('span', { class: 'faint', title: `${libs[id] || id} : ${e.reason || tp('machines.no')}`, text: tp('machines.folders_not_browsable') }))));
}

/**
 * The tools of a machine: installations declared by its connector (with their state), those
 * of its inventory (detected, excluded), then those its sessions say (without a connector:
 * nothing to confirm).
 */
function machineTools(p) {
  const out = new Map();
  for (const i of p.installations || []) {
    const capabilities = i.capabilities || {};
    out.set(i.tool, { outil: i.tool, version: i.version, etat: i.state, caps: capabilities, vu: i.measured_at,
      deprecie: !!i.deprecated,
      gestes: ACTIONS.filter(([id]) => capabilities[id] && capabilities[id].state === 'yes').map(([, key]) => tp(key)) });
  }
  for (const o of (p.inventory && p.inventory.tools) || []) {
    const cur = out.get(o.tool);
    if (!cur) out.set(o.tool, { outil: o.tool, version: o.version, etat: o.state, caps: {}, vu: null,
      gestes: [], inventaire: true, deprecie: !!o.deprecated });
    else {
      cur.inventaire = true;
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
    if (!cur) out.set(o, { outil: o, version: v || null, caps: {}, gestes: [], vu: null, deprecie: false });
    else if (!cur.version && v) cur.version = v;
  }
  // The server's order (installations and inventory), not insertion order, which let a
  // deprecated one stand before a merely inventoried tool.
  return toolsInOrder(p.installations, p.inventory && p.inventory.tools, sessions)
    .map((id) => out.get(id)).filter(Boolean);
}

/**
 * The "deprecated" mark, after name and version: it does not slip between the two when the
 * line wraps.
 */
function toolMark(o) {
  return o.deprecie ? h('span', { class: 'tool-start', text: ` — ${deprecatedMark()}` }) : null;
}

/** The two choices on a line: a tool is connected or ignored, the rest confirmed or excluded. */
function choiceWords(kind) {
  return kind === 'tool' ? [tp('machines.connect'), tp('machines.ignore')] : [tp('machines.confirm'), tp('machines.exclude')];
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

/** The tools of a machine as inventory lines (state, actions). */
function toolsLines(p, tools) {
  return tools.map((o) => {
    const no = ACTIONS.filter(([id]) => o.caps[id] && o.caps[id].state !== 'yes')
      .map(([id, key]) => tp('machines.gesture_no', { geste: tp(key), raison: o.caps[id].reason || tp('machines.no') }));
    const seen = o.vu ? tp('machines.connector_seen', { ago: ago(o.vu) })
      : (o.inventaire ? tp('machines.detected_by_connector') : tp('machines.seen_by_sessions'));
    return lineInv(p,
      [h('b', { text: toolName(o.outil) }), o.version ? h('span', { class: 'mc-v', text: ` ${o.version}` }) : '',
        o.gestes.length ? h('span', { class: 'faint', text: ` · ${o.gestes.join(', ')}` }) : null,
        toolMark(o)],
      o.inventaire || o.vu ? (o.etat || 'detected') : null,
      o.inventaire || o.vu ? { kind: 'tool', key: o.outil } : null,
      [seen, ...no].join('\n'));
  });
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
// card of the machine keeps what is the machine's own: its roots, each with its
// option "Trust new projects" (its security), and the projects it declares as
// links to the Projects screen.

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
  const text = contextTagLabel(project && project.context_tags);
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
 * when known, for its context label (the Machines screen; its own sheet needs none).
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

/**
 * The folded section "Ignored (N)": one line per project, "Stop ignoring".
 */
export function sectionIgnores(p, ignoredOnes, reload, claimed = null) {
  if (!ignoredOnes.length) return null;
  return h('details', { class: 'dp-ignores', dataset: { key: `ignored|${p.machine}` } },
    h('summary', { class: 'dp-under-title', text: tp('machines.ignored_n', { n: ignoredOnes.length }) }),
    ignoredOnes.map((d) => {
      const msg = h('div', { class: 'inv-msg', role: 'status' });
      return h('div', { class: 'inv-line dp-line', title: d.path },
        h('span', { class: 'inv-what' }, h('b', { text: d.name }), ' ',
          h('span', { class: 'mono dp-path', text: d.path }),
          d.tools.length ? h('span', { class: 'faint', text: ` · ${d.tools.map(toolName).join(', ')}` }) : null),
        claimed ? contextBadge(claimed.get(`${p.machine}|${d.key}`)) : null,
        dismissButton(p, d, false, msg, reload), msg);
    }));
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

// -- the "To decide" banner (GH #3, level 0)
// ---------------------------------------------------------------------------------
//
// At the top of the screen, what awaits a decision on the user's own machines
// (`pendingActions`): a project to approve or ignore, a tool, account or root to confirm or
// exclude, each in one click on its line; an enrollment is examined in place (its card,
// with its editable name and its required refusal reason), never decided in one click. Five
// lines, then "See the N others". No live region: only the status line of the line acted
// upon speaks.

let pendingDrawn = [];      // the list last drawn (where the focus goes after an action)
let focusTarget = null;     // the pending id to focus once the view is reread
let bannerMore = false;     // "See the N others" unfolded
const examined = new Set(); // the enrollment codes unfolded in place

/** One gesture button of a pending line; inert (but focusable and explained) when disabled. */
function pendingButton(x, text, primary, reasonId, call, buttons, msg) {
  const b = h('button', { class: `btn small${primary ? ' primary' : ''}`, type: 'button', text,
    'aria-disabled': x.enabled ? null : 'true', 'aria-describedby': x.enabled ? null : reasonId });
  b.addEventListener('click', () => {
    if (!x.enabled) return;
    const next = focusAfter(pendingDrawn, x.id);
    action(buttons, msg, async () => { await call(); focusTarget = next || 'title'; });
  });
  buttons.push(b);
  return b;
}

/** A line of the banner. `enrollments`: user code -> enrollment (to examine it). */
function pendingLine(x, enrollments, claimed) {
  const msg = h('div', { class: 'inv-msg', role: 'status' });
  const buttons = [];
  const reasonId = `mc-pending-why-${x.id.replace(/[^A-Za-z0-9_-]/g, '_')}`;
  const what = [h('b', { text: x.kind === 'tool' ? toolName(x.label) : x.label })];
  let actions;
  let unfolded = null;
  if (x.kind === 'enrollment') {
    const e = enrollments.get(x.key);
    what.push(h('span', { class: 'faint', text: ` ${tp('machines.enroll_asks', { code: x.key })}${x.at ? ` · ${ago(x.at)}` : ''}` }));
    const panelId = `mc-enroll-${x.key.replace(/[^A-Za-z0-9_-]/g, '_')}`;
    const open = examined.has(x.key);
    const b = h('button', { class: 'btn small', type: 'button', text: tp('machines.examine'),
      'aria-expanded': String(open), 'aria-controls': panelId });
    unfolded = h('div', { class: 'mc-pending-enroll', id: panelId, hidden: !open }, e && open ? enrollCard(e, loadMachineScreen) : null);
    b.addEventListener('click', () => {
      const o = !examined.has(x.key);
      if (o) examined.add(x.key); else examined.delete(x.key);
      if (o && e && !unfolded.firstChild) unfolded.appendChild(enrollCard(e, loadMachineScreen));
      unfolded.hidden = !o;
      b.setAttribute('aria-expanded', String(o));
    });
    actions = [b];
  } else {
    if (x.kind === 'repository') {
      what.push(' ', h('span', { class: 'mono dp-path', text: x.detail }));
      if (x.tools && x.tools.length) what.push(h('span', { class: 'faint', text: ` · ${x.tools.map(toolName).join(', ')}` }));
      if (x.root) what.push(h('span', { class: 'faint', text: ` · ${tp('machines.under_root', { racine: x.root })}` }));
      what.push(h('span', { class: 'faint', text: ` · ${tp(x.zdr ? 'machines.zdr_required' : 'machines.zdr_not_required')}` }));
      const badge = contextBadge(claimed && claimed.get(`${x.machine}|${x.key}`));
      if (badge) what.push(' ', badge);
    } else if (x.detail) {
      what.push(h('span', { class: 'mc-v', text: ` ${x.detail}` }));
    }
    const choose = (state) => () => api('POST', '/api/v3/ui/machines/choices', { machine_id: x.machineId, state, ...x.body });
    actions = x.kind === 'repository'
      ? [pendingButton(x, tp('machines.approve'), true, reasonId, choose('confirmed'), buttons, msg),
        pendingButton(x, tp('machines.ignore'), false, reasonId,
          () => api('POST', '/api/v3/ui/machines/projects/dismiss', { machine_id: x.machineId, key: x.key, ignored: true }), buttons, msg)]
      : [pendingButton(x, choiceWords(x.kind)[0], true, reasonId, choose('confirmed'), buttons, msg),
        pendingButton(x, choiceWords(x.kind)[1], false, reasonId, choose('excluded'), buttons, msg)];
  }
  return h('div', { class: 'inv-line mc-pending-line', dataset: { key: `pending|${x.id}` } },
    h('span', { class: 'mc-pending-kind', text: tp(`machines.pending_kind_${x.kind}`) }),
    x.machine ? h('span', { class: 'mc-pending-machine', text: x.machine }) : null,
    h('div', { class: 'inv-what' }, what),
    h('div', { class: 'inv-actions' }, actions),
    x.enabled ? null : h('div', { class: 'mc-pending-why faint', id: reasonId, title: tp(x.reason), text: tp('machines.no_service') }),
    unfolded,
    msg);
}

/**
 * The banner, or null when nothing awaits a decision. `claimed`: the project of each declared
 * repository that has one (for its context label).
 */
function pendingBanner(list, enrollments, claimed) {
  if (!list.length) return null;
  const byCode = new Map(((enrollments && enrollments.pending && enrollments.pending.items) || []).map((e) => [e.user_code, e]));
  const { visible, rest } = capPending(list);
  const listId = 'mc-pending-list';
  const box = h('section', { class: 'mc-pending', id: 'mc-pending', 'aria-labelledby': 'mc-pending-title' },
    h('h2', { class: 'mc-pending-title', id: 'mc-pending-title', tabindex: '-1', text: tp('machines.pending_title', { n: list.length }) }),
    h('div', { class: 'mc-pending-list', id: listId }, (bannerMore ? list : visible).map((x) => pendingLine(x, byCode, claimed))));
  if (rest) {
    const more = h('button', { class: 'btn small mc-pending-more', type: 'button', 'aria-expanded': String(bannerMore),
      'aria-controls': listId, text: bannerMore ? tp('machines.pending_less') : tn('machines.pending_more', rest) });
    more.addEventListener('click', () => {
      bannerMore = !bannerMore;
      const again = pendingBanner(list, enrollments, claimed);
      box.replaceWith(again);
      again.querySelector('.mc-pending-more').focus();
    });
    box.appendChild(more);
  }
  return box;
}

/** Brings the banner into view and gives its title the focus. */
function goToBanner() {
  const t = document.getElementById('mc-pending-title');
  if (!t) return;
  t.scrollIntoView({ block: 'start', behavior: 'smooth' });
  t.focus({ preventScroll: true });
}

/** After an action: the focus on the next line of the banner, else on its title. */
function placeFocusAfterAction(el) {
  if (!focusTarget) return;
  const target = focusTarget;
  focusTarget = null;
  const line = target === 'title' ? null : el.querySelector(`[data-key="${CSS.escape(`pending|${target}`)}"]`);
  const b = line && line.querySelector('button:not([aria-disabled="true"])');
  if (b) b.focus({ preventScroll: true });
  else { const t = document.getElementById('mc-pending-title'); if (t) t.focus({ preventScroll: true }); }
}

// -- the card of a machine (GH #3) ---------------------------------------------------------
//
// One compact line per machine: its name and system, its state, "N to decide", and its
// counts (tools, projects, sessions). It unfolds into four tabs: Sessions (per project,
// folded groups), Projects (to approve, active, others, ignored), Tools (and accounts), and
// Settings (roots and their trust, technical capabilities, team, administration). One list
// at a time, full width: the page is the only scroll. A filter stands right above a list of
// 8 items or more. What is unfolded, the tab and the filter are the user's, kept across
// rereads and for the browser session.

const VIEW_KEY = 'agora.machines.view';
let view = readView();
let focusedKey = null;   // the key that had the focus before the rebuild under way

function readView() {
  try { return mergeViewState(JSON.parse(sessionStorage.getItem(VIEW_KEY)) || {}, null); } catch (e) { return mergeViewState({}, []); }
}
function saveView() {
  try { sessionStorage.setItem(VIEW_KEY, JSON.stringify(view)); } catch (e) { /* private mode: kept in memory */ }
}
const safeId = (s) => String(s).replace(/[^A-Za-z0-9_-]/g, '_');

/**
 * A list with its filter right above it, from FILTER_FROM items. `k`: `machine|tab`;
 * `fields(item)`: the texts searched; `render(list, query)`: its nodes.
 */
function filteredList(k, items, fields, render, placeholder) {
  const box = h('div', { class: 'mc-list' });
  const draw = (q) => {
    const l = filterItems(items, q, fields);
    box.replaceChildren(...[].concat(l.length || !String(q).trim() ? render(l, q) : h('div', { class: 'faint mc-empty', text: tp('machines.filter_none') })).filter(Boolean));
  };
  const query = view.query[k] || '';
  const show = filterVisible({ n: items.length, query, focused: focusedKey === `field|filter|${k}`, wasShown: !!view.shown[k] });
  let input = null;
  if (show) {
    view.shown[k] = true;
    input = h('input', { type: 'search', class: 'mc-filter', value: query, placeholder, 'aria-label': placeholder,
      autocomplete: 'off', spellcheck: 'false', dataset: { key: `filter|${k}`, pollFree: '' } });
    input.addEventListener('input', () => {
      if (input.value) view.query[k] = input.value; else delete view.query[k];
      saveView();
      draw(input.value);
    });
  } else {
    delete view.shown[k];
    delete view.query[k];
  }
  draw(show ? query : '');
  return [input, box];
}

/** A session in the list: state, name, project (its color), context. */
function sessionLine(s) {
  const state = sessionState(s);
  const pct = s.metrics ? s.metrics.percent : null;
  const name = s.role || s.name || s.code;
  const base = s.repo && Number.isInteger(s.color_slot) ? repoBase({ slot: s.color_slot, hex: s.color_hex }) : null;
  return h('div', { class: `mc-sl ${state}`,
    title: [`${name} (${s.code}) — ${SESSION_STATE[state] || state}`,
      // What can be expected from the tool (nothing: unknown).
      s.waiting, pct != null ? tp('machines.context', { pct: formatDecimal(pct, 1) }) : null].filter(Boolean).join('\n') },
    h('span', { class: 'mc-sl-pt', 'aria-hidden': 'true' }),
    h('span', { class: 'mc-sl-name', text: name }),
    s.repo ? h('span', { class: 'mc-sl-start', style: base ? `--c:${base}` : null, text: s.repo }) : null,
    h('span', { class: `mc-sl-pct${pct == null ? '' : ` ${gaugeLevel(pct, GAUGE_THRESHOLD)}`}`,
      text: pct == null ? '' : formatPercent(pct, 1) }));
}

/**
 * The distribution of sessions per project: a bar (width = number of sessions; tone = rank,
 * or the palette slot if the server gives it, or its free color if set) and its legend on one
 * line (the first five projects, then "+N").
 */
function barByRepo(sessions) {
  const withSlot = sessions.filter((s) => s.repo && Number.isInteger(s.color_slot));
  const slots = new Map(withSlot.map((s) => [s.repo, s.color_slot]));
  const bases = new Map(withSlot.map((s) => [s.repo, repoBase({ slot: s.color_slot, hex: s.color_hex })]));
  const segs = repoBar(sessionsByRepo(sessions), slots);
  if (!segs.length) return null;
  const cssClass = (x) => (x.teinte !== null ? 'teinte' : x.ton === null ? 'aucun' : `t${x.ton}`);
  const style = (x) => (x.teinte !== null ? `--c:${bases.get(x.depot)}` : null);
  const legend = legendHead(segs);
  return [
    h('div', { class: 'mc-bar', role: 'img', 'aria-label': segs.map((x) => `${x.depot || tp('machines.no_depot')} ${x.n}`).join(', ') },
      segs.map((x) => h('i', { class: cssClass(x), style: `flex:${x.n}${style(x) ? `;${style(x)}` : ''}` }))),
    h('div', { class: 'mc-deps', 'aria-hidden': 'true' }, legend.shown.map((x) => h('span', { class: `mc-start ${cssClass(x)}`, style: style(x) },
      x.depot || tp('machines.no_depot'), ' ', h('b', { text: String(x.n) }))),
      legend.more ? h('span', { class: 'mc-start-more', text: `+${legend.more}` }) : null),
  ];
}

/**
 * What reachable sessions can do, one line per tool; the detail (of one session) unfolds.
 * The line says first what can be expected from the tool (nothing: unknown).
 */
function sessionsCapabilities(machine, sessions, libs, deprecated) {
  const lines = capabilitiesByTool(sessions.map((s) => ({ outil: (s.declaration && s.declaration.tool) || s.agent_type,
    capacites: s.capabilities, etat: sessionState(s), attente: s.waiting })));
  if (!lines.length) return null;
  return lines.map((o) => {
    const capabilities = Object.entries(o.exemple || {});
    return h('details', { class: 'mf-caps', dataset: { key: `caps|${machine}|${o.outil}` } },
      h('summary', null,
        h('span', { class: 'mc-caps-l' }, `${toolLabel(toolName(o.outil), deprecated && deprecated.has(o.outil))} : `,
          o.attente ? h('span', { class: 'mc-caps-att', text: o.attente }) : null,
          h('span', { class: 'oui', text: tp('machines.n_yes', { n: o.oui }) }), ' ', h('span', { class: 'non', text: tp('machines.n_no', { n: o.non }) }),
          icon('chevron')),
        h('span', { class: 'mc-caps-note', text: o.pareil ? tn('machines.caps_same', o.n) : tp('machines.caps_varies') })),
      h('ul', { class: 'caps-list' },
        capabilities.filter(([, e]) => e.state === 'yes').map(([id, e]) => h('li', { class: 'cap oui', title: id },
          h('span', { text: libs[id] || id }),
          e.reliability && e.reliability !== 'official' ? h('span', { class: 'faint', text: ` · ${reliability(e.reliability)}` }) : null)),
        capabilities.filter(([, e]) => e.state !== 'yes').map(([id, e]) => h('li', { class: 'cap non', title: id },
          h('span', { text: libs[id] || id }), h('span', { class: 'faint', text: ` — ${localizeServerText(e.reason) || tp('machines.no')}` })))));
  });
}

/** A titled section of a tab; null without content. */
function tabSection(title, content) {
  const c = [].concat(content).filter(Boolean);
  return c.length ? h('section', { class: 'mc-sec' }, h('h4', { class: 'mc-sec-t', text: title }), c) : null;
}

/** The Sessions tab: states, the bar per project, the sessions grouped by project. */
function sessionsTab(p) {
  if (!p.sessions.length) return [h('div', { class: 'faint mc-empty', text: tp('machines.no_session') })];
  const states = p.sessions.map(sessionState);
  const items = p.sessions.map((s, i) => ({ s, state: states[i] }));
  const k = `${p.machine}|sessions`;
  const render = (l, q) => {
    const groups = sessionGroups(l, ORDER_STATE);
    const allOpen = !!String(q).trim() || groups.length <= 3;
    return groups.map((g, i) => h('details', { class: 'mc-sgroup', open: allOpen || i === 0,
      dataset: { key: `sgroup|${p.machine}|${g.repo || ''}` } },
      h('summary', null, h('b', { text: g.repo || tp('machines.no_depot') }), h('span', { class: 'mc-sgroup-n', text: String(g.items.length) })),
      h('div', { class: 'mc-sls' }, g.items.map((x) => sessionLine(x.s)))));
  };
  return [
    h('div', { class: 'mc-col-states' }, machineSessionStates(states).flatMap((x, i) =>
      [i ? ' · ' : '', h('span', { class: `e-${x.etat}`, text: x.texte })])),
    barByRepo(p.sessions),
    ...filteredList(k, items, (x) => [x.s.role, x.s.name, x.s.code, x.s.repo,
      (x.s.declaration && x.s.declaration.tool) || x.s.agent_type], render, tp('machines.filter_sessions')),
    h('a', { class: 'mc-link', href: machineSessionsPath(p.machine),
      'aria-label': tp('machines.open_sessions_aria', { resume: machineSessionsSummary(states), machine: p.machine }) },
    tp('machines.open_in_sessions'), icon('fleche')),
  ];
}

/**
 * A project of the machine as a link to its place in the Projects screen (its sheet, or its
 * entry when it has none). `claimed`: the project of each declared repository that has one.
 */
function projectLink(p, d, trust, claimed) {
  const c = repoSlot(d, trust);
  const project = claimed.get(`${p.machine}|${d.key}`);
  const tools = d.tools || [];
  return h('a', { class: ['mc-projet', c.classe, c.coche ? 'oui' : ''].filter(Boolean).join(' '),
    href: project ? projectPath(project.id) : sheetlessPath(p.machine, d.key),
    title: [d.path, tools.length ? tools.map(toolName).join(', ') : null, c.aide,
      tp('machines.open_project_tip')].filter(Boolean).join('\n') },
    h('span', { class: `mc-projet-case${c.coche ? ' oui' : ''}`, 'aria-hidden': 'true', text: c.coche ? '✓' : '' }),
    h('b', { text: d.name }),
    h('span', { class: 'mono dp-path', text: d.path }),
    contextBadge(project),
    d.nSessions ? h('span', { class: 'mc-projet-n', text: tn('machines.sessions', d.nSessions) }) : null,
    c.etiquette ? tag(c.etiquette[0], c.etiquette[1]) : null,
    project ? null : tag(tp('repos.badge_no_sheet'), 'faint'));
}

/**
 * The Projects tab: to approve (the same line as on the Projects screen: box, ZDR, Ignore;
 * a link only on someone else's machine), active (with live sessions), others, ignored
 * (folded); then the way to the Projects screen.
 */
function reposTab(p, claimed) {
  const repos = p.repositories || [];
  if (!repos.length) return [h('div', { class: 'faint mc-empty', text: tp('machines.no_depot_declared') })];
  const trust = trustedRoots((p.inventory && p.inventory.roots) || []);
  const mine = isMine(p);
  const link = (d) => projectLink(p, d, trust, claimed);
  const title = (key, n) => h('div', { class: 'dp-under-title', text: tp(key, { n }) });
  const render = (l) => {
    const sec = repoSections(l, p.sessions);
    return [
      sec.toApprove.length ? h('div', { class: 'mc-rsec attente' }, h('div', { class: 'dp-under-title attente', text: tp('machines.to_approve_n', { n: sec.toApprove.length }) }),
        sec.toApprove.map((d) => (mine ? repoLine(p, d, trust, loadMachineScreen, claimed.get(`${p.machine}|${d.key}`)) : link(d)))) : null,
      sec.active.length ? h('div', { class: 'mc-rsec' }, title('machines.active_n', sec.active.length), sec.active.map(link)) : null,
      sec.others.length ? h('div', { class: 'mc-rsec' }, title('machines.others_n', sec.others.length), sec.others.map(link)) : null,
      sec.ignored.length ? (mine ? sectionIgnores(p, sec.ignored, loadMachineScreen, claimed)
        : h('details', { class: 'dp-ignores', dataset: { key: `ignored|${p.machine}` } },
          h('summary', { class: 'dp-under-title', text: tp('machines.ignored_n', { n: sec.ignored.length }) }), sec.ignored.map(link))) : null,
    ];
  };
  const toApprove = repos.filter(repoWaits).length;
  return [
    ...filteredList(`${p.machine}|repos`, repos, (d) => [d.name, d.path, d.key, ...(d.tools || [])], render, tp('machines.filter_repos')),
    h('a', { class: 'mc-link', href: '/projects',
      'aria-label': tp('machines.open_projects_aria', { machine: p.machine,
        resume: toApprove ? tn('machines.to_approve', toApprove) : tp('machines.nothing_to_approve') }) },
    tp('machines.open_projects'), icon('fleche')),
  ];
}

/** The Tools tab: the tools then the accounts, those to confirm first. */
function toolsTab(p, toolsAll, accounts) {
  const accountState = (c) => ((c.machines || []).find((x) => x.machine === p.machine) || {}).state || 'detected';
  const first = (detected) => (a, b) => (detected(b) - detected(a));
  const tools = [...toolsAll].sort(first((o) => (o.inventaire || o.vu) && (o.etat || 'detected') === 'detected'));
  const accs = [...accounts].sort(first((c) => accountState(c) === 'detected'));
  const items = [...tools.map((o) => ({ o })), ...accs.map((c) => ({ c }))];
  const render = (l) => [
    groupInv(null, toolsLines(p, l.filter((x) => x.o).map((x) => x.o))),
    groupInv(tp('machines.accounts'), accountsLines(p, l.filter((x) => x.c).map((x) => x.c))),
  ];
  const none = tools.length ? null : h('p', { class: 'mc-empty',
    text: tp('machines.no_tool', { tools: connectableTools().join(', ') }) });
  if (!items.length) return [none];
  const list = filteredList(`${p.machine}|tools`, items,
    (x) => (x.o ? [x.o.outil, toolName(x.o.outil), x.o.version] : [x.c.provider_label, x.c.label]), render, tp('machines.filter_tools'));
  return none ? [none, ...[].concat(list)] : list;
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

/** The box "its agents may launch on my other machines"; null when there is no other. */
function launchScope(p) {
  const on = launchesElsewhere(p, lastLoaded && lastLoaded.data.machines);
  if (on === null) return null;
  const msg = h('div', { class: 'inv-msg', role: 'status' });
  const input = h('input', { type: 'checkbox', checked: on });
  input.addEventListener('change', () => action([input], msg, async () => {
    try {
      await api('PUT', `/api/v3/ui/machines/${p.id}/launches-elsewhere`, { launches_elsewhere: input.checked });
    } catch (e) { input.checked = !input.checked; throw e; }
  }));
  return [h('label', { class: 'dp-option' }, input, h('span', { text: tp('machines.launches_elsewhere') })), msg];
}

/** The Settings tab: roots and trust, launches, technical capabilities, team, administration. */
function settingsTab(p, libs, deprecated, availabilities, token, tokens) {
  const roots = (p.inventory && p.inventory.roots) || [];
  const know = sessionsCapabilities(p.machine, p.sessions, libs, deprecated);
  // Discreet read-only summary when agents of this machine are shared with a team; full
  // sharing management lives on the Teams screen.
  const lentSummary = machineLentSummaryLine(p.machine, availabilities && availabilities.items);
  return [
    tabSection(tp('machines.roots_trust'), roots.length ? groupInv(null, rootBlocks(p, roots))
      : h('div', { class: 'faint mc-empty', text: tp('machines.no_root') })),
    tabSection(tp('machines.launches'), launchScope(p)),
    tabSection(tp('machines.tech_caps'), [connectorFacts(p), machineFlow(p, libs), know ? groupInv(tp('machines.skills'), know) : null]),
    tabSection(tp('machines.team'), lentSummary),
    // Its token, its identities, "Merge…", "Remove…": for the one who administers it.
    token ? tabSection(tp('machines.administration'), machineAdmin(token, tokens, loadMachineScreen)) : null,
  ];
}

/**
 * The tabs of a machine (role tablist: arrows, Home and End move between them). `tabs`:
 * `[{key, label, n, body}]`.
 */
function machineTabs(machine, tabs) {
  const active = defaultTab({ sessions: tabs[0].n ? [1] : [], noTool: tabs.some((x) => x.key === 'tools' && !x.n) },
    view.tab[machine]);
  const sid = safeId(machine);
  const buttons = [];
  const panels = [];
  const select = (key, focus) => {
    view.tab[machine] = key;
    saveView();
    buttons.forEach((b) => {
      const on = b.dataset.tab === key;
      b.setAttribute('aria-selected', String(on));
      b.tabIndex = on ? 0 : -1;
      if (on && focus) b.focus();
    });
    panels.forEach((x) => { x.hidden = x.dataset.tab !== key; });
  };
  for (const t of tabs) {
    const on = t.key === active;
    const b = h('button', { class: 'mc-tab', type: 'button', role: 'tab', id: `mc-tab-${sid}-${t.key}`,
      'aria-controls': `mc-panel-${sid}-${t.key}`, 'aria-selected': String(on), tabindex: on ? '0' : '-1',
      'aria-label': t.n != null ? `${t.label}, ${t.n}` : null, dataset: { tab: t.key, key: `tab|${machine}|${t.key}` } },
    h('span', { class: 'mc-tab-l', text: t.label }), t.n != null ? h('span', { class: 'mc-tab-n', 'aria-hidden': 'true', text: String(t.n) }) : null);
    b.addEventListener('click', () => select(t.key, false));
    buttons.push(b);
    panels.push(h('div', { class: 'mc-tabpanel', role: 'tabpanel', id: `mc-panel-${sid}-${t.key}`,
      'aria-labelledby': `mc-tab-${sid}-${t.key}`, hidden: !on, dataset: { tab: t.key } }, t.body));
  }
  const list = h('div', { class: 'mc-tabs', role: 'tablist', 'aria-label': tp('machines.tabs_of', { machine }) }, buttons);
  list.addEventListener('keydown', (ev) => {
    const i = buttons.indexOf(document.activeElement);
    if (i < 0) return;
    const to = { ArrowRight: (i + 1) % buttons.length, ArrowLeft: (i - 1 + buttons.length) % buttons.length,
      Home: 0, End: buttons.length - 1 }[ev.key];
    if (to === undefined) return;
    ev.preventDefault();
    select(buttons[to].dataset.tab, true);
  });
  return [list, ...panels];
}

/**
 * The compact line of a machine (its toggle, tags, counts) and its unfolding body.
 * `extra`: what stands after the name (tags, "N to decide", the connector); `counts`: the
 * line of counts or null; `body()`: the content, drawn only when unfolded; `panel`: what
 * shows under the compact line whether unfolded or not, or null.
 */
function machineCard(machine, osIcon, system, extra, counts, open, body, panel = null) {
  const sid = safeId(machine);
  const bodyEl = h('div', { class: 'mc-body', id: `mc-body-${sid}`, hidden: !open }, open ? body() : null);
  // The accordion pattern: the heading holds the button (a heading cannot sit in a button).
  const toggle = h('button', { class: 'mc-toggle', type: 'button', 'aria-expanded': String(open),
    'aria-controls': `mc-body-${sid}`, dataset: { key: `toggle|${machine}` } },
  icon('chevron'), h('span', { class: 'mc-os', 'aria-hidden': 'true' }, icon(osIcon)),
  h('span', { class: 'mc-name' }, h('span', { class: 'mc-name-t', text: machine }), system));
  toggle.addEventListener('click', () => {
    const o = bodyEl.hidden;
    view.open[machine] = o;
    saveView();
    if (o && !bodyEl.firstChild) bodyEl.append(...[].concat(body()).filter(Boolean));
    bodyEl.hidden = !o;
    toggle.setAttribute('aria-expanded', String(o));
  });
  return h('article', { class: `card mc${open ? ' open' : ''}`, dataset: { machine } },
    h('div', { class: 'mc-t' }, h('h3', { class: 'mc-h' }, toggle), extra),
    counts,
    panel,
    bodyEl);
}

// What connecting a machine needs of the screen: drawing it again as read, rereading it, and
// the machines it read.
const CONNECT_VIEW = {
  redraw: () => { if (lastLoaded) renderMachineScreen($('#view-postes'), lastLoaded, true); },
  reload: () => loadMachineScreen(),
  machines: () => (lastLoaded && lastLoaded.data.machines) || [],
};

// The tools a machine has, those set aside or missing left out (`machineTools`).
const toolCount = (tools) => tools.filter((o) => o.etat !== 'excluded' && o.etat !== 'absent').length;

function cardMachine(p, accountsById, libs, availabilities, claimed, token, tokens, pendingN, open) {
  const accounts = (p.tool_accounts || []).map((id) => accountsById.get(id)).filter(Boolean);
  const toolsAll = machineTools(p);
  const deprecated = new Set(toolsAll.filter((o) => o.deprecie).map((o) => o.outil));
  const states = p.sessions.map(sessionState);
  const n = machineCounters(p, states);
  const nTools = toolCount(toolsAll);
  const counts = h('div', { class: 'mc-counts' },
    h('span', null, tp('machines.tools'), ' ', h('b', { text: String(nTools) })),
    h('span', null, tp('machines.repos'), ' ', h('b', { text: String(n.repos.n) })),
    h('span', null, tp('nav.sessions'), ' ', h('b', { text: String(n.sessions.n) }),
      states.length ? h('span', { class: 'mc-col-states' }, ' (', machineSessionStates(states).flatMap((x, i) =>
        [i ? ' · ' : '', h('span', { class: `e-${x.etat}`, text: x.texte })]), ')') : null),
    // The checked projects that the last discovery no longer sees.
    missingTag(p.missing_repositories) ? h('span', { class: 'mc-waiting discrete', title: tp('machines.missing_tip_card'),
      text: missingTag(p.missing_repositories) }) : null);
  const extra = [
    p.kind !== 'machine' ? tag(p.kind) : null,
    p.mine === false && p.owner ? tag(tp('machines.owned_by', { owner: p.owner }), 'faint mc-owner',
      tp('machines.owned_by_tip', { owner: p.owner })) : null,
    pendingN ? h('button', { class: 'mc-decide', type: 'button', text: tp('machines.n_to_decide', { n: pendingN }),
      'aria-label': tp('machines.n_to_decide_aria', { n: pendingN, machine: p.machine }), onclick: goToBanner }) : null,
    tagConnector(p),
    reconnectButton(p, CONNECT_VIEW),
  ];
  return machineCard(p.machine, p.system && p.system.os === 'linux' ? 'terminal' : 'ecran', lineSystem(p.system),
    extra, counts, open, () => machineTabs(p.machine, [
      { key: 'sessions', label: tp('nav.sessions'), n: n.sessions.n, body: sessionsTab(p) },
      { key: 'repos', label: tp('machines.repos'), n: n.repos.n, body: reposTab(p, claimed) },
      { key: 'tools', label: tp('machines.tools'), n: nTools, body: toolsTab(p, toolsAll, accounts) },
      { key: 'settings', label: tp('machines.settings'), n: null,
        body: settingsTab(p, libs, deprecated, availabilities, token, tokens) },
    ]), reconnectPanel(p, CONNECT_VIEW));
}

/**
 * The card of a machine only the administration knows (a token, nothing declared to the
 * directory): its compact line, unfolding straight into its administration (no tabs);
 * `tokens`: the machines it can be merged into.
 */
function cardTokenOnly(token, tokens, open) {
  return machineCard(token.name, 'ecran', null, [token.kind !== 'machine' ? tag(token.kind) : null],
    h('div', { class: 'mc-counts faint', text: tp('machines.nothing_declared') }), open,
    () => [machineAdmin(token, tokens, loadMachineScreen)]);
}

/**
 * The screen: the installation and, for the platform admin, the enrollment desk at the
 * top; one card per machine (the directory: tools, projects, sessions; the
 * administration: token, identities, actions); the machines at rest; the removed machines
 * at the foot. The accounts and their plans have their own screen (subscriptions.js).
 *
 * `opts`: the options of `api` (`{delaiMs}`), the timeout of a poll), carried by the beat
 * only.
 */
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
  const { data, libs, availabilities, directory, tokens, enrollments, announcement } = loaded;
  lastSnapshot = snapshotOf(data, libs, availabilities, directory, tokens, enrollments, announcement, contextMode(currentContextFilter()));
  renderedAt = Date.now();
  typingSince = null;
  const kept = rendered ? captureView(el) : null;
  focusedKey = kept ? kept.focus : null;
  const accountsById = new Map((data.tool_accounts || []).map((c) => [c.id, c]));
  const { claimed } = placeRepositories((directory && directory.items) || [], data.machines);
  const sheet = machinesSheet(data.machines, tokens && tokens.actives, tokens && tokens.withRetired);
  const tokensList = tokens ? tokens.actives : [];
  const cards = sheet.cards;
  const cardName = (card) => (card.host ? card.host.machine : card.token.name);
  view = mergeViewState(view, cards.map(cardName));
  const activeOnes = cards.filter((card) => card.lively);
  const ofHosts = (pick) => cards.reduce((n, card) => n + (card.host ? pick(card.host) : 0), 0);
  const nSessions = ofHosts((p) => p.sessions.length);
  // One list for the banner, the badge of each machine and the line under the title (the
  // Work / Personal filter applies on the server: sessions and repositories come filtered).
  const pending = pendingActions(data.machines, accountsById, enrollments);
  const counts = pendingCounts(pending);
  pendingDrawn = pending;
  const expanded = defaultExpanded(cards,
    Object.fromEntries(cards.map((card) => [cardName(card), pendingFor(pending, cardName(card))])), view.open);
  const subtitle = machinesSubtitle({ machines: activeOnes.length, sessions: nSessions, aConfirmer: counts.toConfirm, depots: counts.repos });
  el.replaceChildren(h('div', { class: 'machines-page' },
    h('div', { class: 'machines-title' },
      h('div', null, h('h1', { text: tp('nav.postes') }),
        h('p', { text: subtitle })),
      h('div', { class: 'machines-head' },
        h('span', { class: 'machines-update', text: stamp() }),
        connectButton(CONNECT_VIEW))),
    connectPanel(CONNECT_VIEW, (p) => toolCount(machineTools(p))),
    pendingBanner(pending, enrollments, claimed),
    // The pending codes are examined from the banner; the desk keeps its guide and the last
    // decisions.
    enrollments ? enrollDesk({ pending: { items: [] }, recent: enrollments.recent }, loadMachineScreen) : null,
    announcement ? h('div', { class: 'ok-line mannouncement', role: 'status', text: announcement }) : null,
    cards.length ? h('div', { class: 'machines-cards' }, cards.map((card) => (card.host
      ? cardMachine(card.host, accountsById, libs, availabilities, claimed, card.token, tokensList,
        pendingFor(pending, card.host.machine), expanded[card.host.machine])
      : cardTokenOnly(card.token, tokensList, expanded[card.token.name]))))
      : h('div', { class: 'empty', text: tp('machines.none_yet') }),
    sheet.quiet.length ? h('div', { class: 'machines-quiet' }, icon('chevron'),
      tn('machines.idle', sheet.quiet.length),
      h('span', { class: 'mono', text: sheet.quiet.join(' · ') })) : null,
    tokens ? removedBlock(sheet.removed, tokensList, loadMachineScreen, CONNECT_VIEW) : null));
  if (kept) restoreView(el, kept);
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
  let libs;
  let availabilities;
  let directory;
  let tokens = null;        // the administration pages; null when unreadable
  let enrollments = null;   // the enrollment desk; null for anyone but the platform admin
  // A missed tick of an optional read counts like one of the others: the view stays.
  const optional = (read) => read.catch((e) => { if (missedTick(e)) throw e; return null; });
  try {
    const reads = [api('GET', '/api/v3/machines', undefined, opts),
      loadLabelsCapabilities(opts), readDispositions(opts),
      // The directory tells which project each declared repository belongs to; without it,
      // every project leads to its entry without a sheet.
      optional(api('GET', '/api/v3/ui/projects', undefined, opts)),
      // Without the administration, the cards show neither token nor action.
      optional(readAdminMachines(opts))];
    if (isPlatformAdmin()) reads.push(optional(readEnrollments(opts)));
    [data, libs, availabilities, directory, tokens, enrollments] = await Promise.all(reads);
  } catch (e) {
    if (missedTick(e)) return; // a missed tick: the view stays, the next one starts again
    lastSnapshot = null;
    if (e.status !== 401) clear(el).appendChild(errorBox(e));
    return;
  }
  if (enrollments) setBadge(enrollments.pending.items.length);
  const announcement = freshAnnouncement();
  const loaded = { data, libs, availabilities, directory, tokens, enrollments, announcement };
  lastLoaded = loaded;
  const snap = snapshotOf(data, libs, availabilities, directory, tokens, enrollments, announcement, contextMode(currentContextFilter()));
  const rendered = !!el.querySelector('.machines-page');
  if (sameSkip({ tick, rendered, same: sameSnapshot(lastSnapshot, snap), renderedAt, now: Date.now() })) {
    typingSince = null;
    const upd = el.querySelector('.machines-update');
    if (upd) upd.textContent = stamp();
    return;
  }
  renderMachineScreen(el, loaded, rendered);
}
