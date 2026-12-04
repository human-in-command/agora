/*
 * Agora v2 — the user's interface, machines.js:
 * the "Machines" screen (the glossary withdrew "post"): one card per machine, and all
 * that administers it. The card: its head (system, connector, "Available to a team"), then
 * three columns always visible — Tools (and the accounts it consumes), Projects (the
 * projects it declares as links to the Projects screen, then its roots and their option
 * "Trust new projects"), Sessions (per project, know-how; a link to Sessions, filtered on
 * the machine) — and, at its foot, its administration drawn by admin.js (token,
 * identities, "Revoke…", "Remove…", "Merge…"). At the top of the screen, "Install this
 * machine", and for the platform admin the enrollment desk; at the foot, the machines at
 * rest and the removed ones.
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
import { enrollDesk, freshAnnouncement, installControl, installPanel, machineAdmin, readAdminMachines,
  readEnrollments, removedBlock } from './admin.js';
import { tn, tp } from './i18n-pure.js';
import { formatDecimal, formatPercent } from './formats-pure.js';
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
  if (!c) {
    return p.sessions.length ? tag(tp('machines.no_service'), 'faint mc-conn', tp('machines.no_service_tip')) : null;
  }
  const detail = [c.version ? tp('machines.connector_version', { version: c.version }) : tp('machines.connector'),
    c.fingerprint ? tp('machines.connector_package', { empreinte: c.fingerprint }) : null,
    c.declared_at ? tp('machines.connector_declared', { ago: ago(c.declared_at) }) : null,
    c.seen_at ? tp('machines.connector_last_seen', { ago: ago(c.seen_at) }) : null]
    .filter(Boolean).join(' · ');
  return c.alive ? tag(tp('machines.connected'), 'op mc-conn vivant', detail)
    : tag(tp('machines.service_unresponsive', { depuis: c.seen_at ? tp('machines.since', { quand: when(c.seen_at) }) : '' }), 'warn mc-conn', detail);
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
  if (p.connector && body && state !== 'absent') {
    if (state !== 'confirmed') buttons.push(h('button', { class: 'btn small primary', type: 'button', text: state === 'excluded' ? tp('machines.restore') : tp('machines.confirm'), dataset: { etat: 'confirmed' } }));
    if (state !== 'excluded') buttons.push(h('button', { class: 'btn small', type: 'button', text: tp('machines.exclude'), dataset: { etat: 'excluded' } }));
    buttons.forEach((b) => b.addEventListener('click', () => action(buttons, msg, () =>
      api('POST', '/api/v3/ui/machines/choices', { machine: p.machine, state: b.dataset.etat, ...body }))));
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
  const input = h('input', { type: 'checkbox', checked: checked, disabled: !p.connector,
    'aria-label': label });
  input.addEventListener('change', () => action([input], msg, async () => {
    try {
      await api('POST', '/api/v3/ui/machines/choices', { machine: p.machine, state: input.checked ? 'confirmed' : 'excluded', ...body });
    } catch (e) { input.checked = !input.checked; throw e; }
  }, reload));
  return input;
}

/** Toggle ZDR requirement for a repository ("ZDR required" / "ZDR not required"). */
function zdrButton(p, d, msg, reload) {
  const z = repoZdrToggle(d);
  const b = h('button', {
    class: z.cssClass,
    type: 'button',
    disabled: !p.connector,
    'aria-pressed': String(z.required),
    'aria-label': z.ariaLabel,
    title: z.tip,
    text: z.label,
  });
  b.addEventListener('click', () => action([b], msg, () =>
    api('POST', '/api/v3/ui/machines/choices', {
      machine: p.machine,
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
 * sheet of the project, under its machine.
 */
export function repoLine(p, d, trust, reload) {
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
    c.etiquette ? tag(c.etiquette[0], c.etiquette[1], c.aide) : null,
    // A proposed project one wants neither to approve nor to see.
    !c.coche && d.declared !== false ? dismissButton(p, d, true, msg, reload) : null,
    c.note ? h('div', { class: 'dp-note', text: c.note }) : null,
    msg);
}

/** "Ignore" (or "Stop ignoring") a proposed project. */
function dismissButton(p, d, ignored, msg, reload) {
  const b = h('button', { class: 'btn small', type: 'button', disabled: !p.connector,
    text: ignored ? tp('machines.ignore') : tp('machines.unignore'),
    title: ignored ? tp('machines.ignore_tip') : tp('machines.unignore_tip') });
  b.addEventListener('click', () => action([b], msg, () =>
    api('POST', '/api/v3/ui/machines/projects/dismiss', { machine: p.machine, key: d.key, ignored }), reload));
  return b;
}

/**
 * The folded section "Ignored (N)": one line per project, "Stop ignoring".
 */
export function sectionIgnores(p, ignoredOnes, reload) {
  if (!ignoredOnes.length) return null;
  return h('details', { class: 'dp-ignores' },
    h('summary', { class: 'dp-under-title', text: tp('machines.ignored_n', { n: ignoredOnes.length }) }),
    ignoredOnes.map((d) => {
      const msg = h('div', { class: 'inv-msg', role: 'status' });
      return h('div', { class: 'inv-line dp-line', title: d.path },
        h('span', { class: 'inv-what' }, h('b', { text: d.name }), ' ',
          h('span', { class: 'mono dp-path', text: d.path }),
          d.tools.length ? h('span', { class: 'faint', text: ` · ${d.tools.map(toolName).join(', ')}` }) : null),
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

/**
 * The projects the machine declares, each a link to its place in the Projects
 * screen (its sheet, or its entry when it has none): those to approve first,
 * then the others; the ignored ones folded. `claimed`: the project of each
 * declared repository that has one (`placeRepositories`).
 */
function projectsBlock(p, claimed) {
  const repos = p.repositories || [];
  if (!repos.length) return null;
  const trust = trustedRoots((p.inventory && p.inventory.roots) || []);
  const isIgnored = (d) => !!d.ignored && !d.checked;
  const waits = (d) => d.declared !== false && !d.checked;
  const toApprove = repos.filter((d) => !isIgnored(d) && waits(d));
  const others = repos.filter((d) => !isIgnored(d) && !waits(d));
  const ignoredOnes = repos.filter(isIgnored);
  const link = (d) => {
    const c = repoSlot(d, trust);
    const project = claimed.get(`${p.machine}|${d.key}`);
    return h('a', { class: ['mc-projet', c.classe, c.coche ? 'oui' : ''].filter(Boolean).join(' '),
      href: project ? projectPath(project.id) : sheetlessPath(p.machine, d.key),
      title: [d.path, d.tools.length ? d.tools.map(toolName).join(', ') : null, c.aide,
        tp('machines.open_project_tip')].filter(Boolean).join('\n') },
      h('span', { class: `mc-projet-case${c.coche ? ' oui' : ''}`, 'aria-hidden': 'true', text: c.coche ? '✓' : '' }),
      h('b', { text: d.name }),
      h('span', { class: 'mono dp-path', text: d.path }),
      c.etiquette ? tag(c.etiquette[0], c.etiquette[1]) : null,
      project ? null : tag(tp('repos.badge_no_sheet'), 'faint'));
  };
  return h('div', { class: 'inv-group' },
    h('div', { class: 'inv-title' }, tp('machines.projects_of_machine'),
      toApprove.length ? h('span', { class: 'dp-under-title attente mc-attente', text: tp('machines.to_approve_n', { n: toApprove.length }) }) : null),
    toApprove.map(link), others.map(link),
      ignoredOnes.length ? h('details', { class: 'dp-ignores' },
        h('summary', { class: 'dp-under-title', text: tp('machines.ignored_n', { n: ignoredOnes.length }) }),
        ignoredOnes.map(link)) : null);
}

// -- the card of a machine ----------------------------------------------------------------
//
// Chosen by the user: one full-width card per machine, its head, then three columns always
// visible: Tools (and accounts), Projects (the projects of the machine as links, "To
// approve" first; then its roots and their option), Sessions (per project, know-how); each
// column scrolls alone. Nothing left to unfold, except making available to a team, opened
// from the head. On phones, the columns stack.
const openList = new Map();   // `machine|panel` -> open

/**
 * An unfoldable panel of the card and the button that opens it: `bouton` receives
 * `aria-expanded`, `aria-controls` and `data-panneau`.
 */
function panel(p, key, fallback, content, button) {
  const k = `${p.machine}|${key}`;
  const opened = openList.has(k) ? openList.get(k) : fallback;
  const id = `mc-${key}-${p.machine.replace(/[^A-Za-z0-9_-]/g, '_')}`;
  const el = h('div', { class: `mc-panel mc-panneau-${key}`, id, hidden: !opened }, content);
  button.setAttribute('aria-controls', id);
  button.setAttribute('aria-expanded', String(opened));
  button.dataset.panneau = key;
  button.addEventListener('click', () => {
    const o = el.hidden;
    el.hidden = !o;
    openList.set(k, o);
    button.setAttribute('aria-expanded', String(o));
  });
  return el;
}

/**
 * The scroll of each column, kept from one reread to the next (the view redraws every 20 s
 * and after each action).
 */
const scrolls = new Map();   // `machine|column` -> scrollTop

/**
 * A column of the card: its title (icon, name, number, what awaits an action), then its
 * body, which scrolls alone. `attentes`: [text, help, class].
 */
function column(p, key, ic, title, n, waits, extra, body, help) {
  const k = `${p.machine}|${key}`;
  const el = h('div', { class: 'mc-col-body' }, body);
  el.addEventListener('scroll', () => { scrolls.set(k, el.scrollTop); }, { passive: true });
  if (scrolls.get(k)) requestAnimationFrame(() => { el.scrollTop = scrolls.get(k); });
  return h('section', { class: `mc-col mc-col-${key}`, 'aria-label': tp('machines.column_of', { titre: title, machine: p.machine }) },
    h('div', { class: 'mc-col-t' }, icon(ic), h('h4', { text: title, title: help || null }),
      n != null ? h('span', { class: 'mc-col-n', text: String(n) }) : null,
      waits.filter(Boolean).map(([text, help, cssClass]) =>
        h('span', { class: `mc-waiting${cssClass ? ` ${cssClass}` : ''}`, title: help, text: text })),
      extra),
    el);
}

/** A session in the column: state, name, repository (its color), context. */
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
 * The distribution of sessions per repository: a bar (width = number of sessions; tone =
 * rank, or the palette slot if the server gives it, or its free color if set) and the list
 * of repositories.
 */
function barByRepo(sessions) {
  const withSlot = sessions.filter((s) => s.repo && Number.isInteger(s.color_slot));
  const slots = new Map(withSlot.map((s) => [s.repo, s.color_slot]));
  const bases = new Map(withSlot.map((s) => [s.repo, repoBase({ slot: s.color_slot, hex: s.color_hex })]));
  const segs = repoBar(sessionsByRepo(sessions), slots);
  if (!segs.length) return null;
  const cssClass = (x) => (x.teinte !== null ? 'teinte' : x.ton === null ? 'aucun' : `t${x.ton}`);
  const style = (x) => (x.teinte !== null ? `--c:${bases.get(x.depot)}` : null);
  return [
    h('div', { class: 'mc-bar', role: 'img', 'aria-label': segs.map((x) => `${x.depot || tp('machines.no_depot')} ${x.n}`).join(', ') },
      segs.map((x) => h('i', { class: cssClass(x), style: `flex:${x.n}${style(x) ? `;${style(x)}` : ''}` }))),
    h('div', { class: 'mc-deps' }, segs.map((x) => h('span', { class: `mc-start ${cssClass(x)}`, style: style(x) },
      x.depot || tp('machines.no_depot'), ' ', h('b', { text: String(x.n) })))),
  ];
}

/**
 * What reachable sessions can do, one line per tool; the detail (of one session) unfolds.
 * The line says first what can be expected from the tool (nothing: unknown).
 */
function sessionsCapabilities(sessions, libs, deprecated) {
  const lines = capabilitiesByTool(sessions.map((s) => ({ outil: (s.declaration && s.declaration.tool) || s.agent_type,
    capacites: s.capabilities, etat: sessionState(s), attente: s.waiting })));
  if (!lines.length) return null;
  return lines.map((o) => {
    const capabilities = Object.entries(o.exemple || {});
    return h('details', { class: 'mf-caps' },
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
          h('span', { text: libs[id] || id }), h('span', { class: 'faint', text: ` — ${e.reason || tp('machines.no')}` })))));
  });
}

function cardMachine(p, accountsById, libs, availabilities, claimed, token, tokens) {
  const accounts = (p.tool_accounts || []).map((id) => accountsById.get(id)).filter(Boolean);
  const toolsAll = machineTools(p);
  const deprecated = new Set(toolsAll.filter((o) => o.deprecie).map((o) => o.outil));
  const accountState = (c) => ((c.machines || []).find((x) => x.machine === p.machine) || {}).state || 'detected';
  const roots = (p.inventory && p.inventory.roots) || [];

  // Tools: the tools and accounts of the machine, each with its actions.
  const confirmATools = toolsAll.filter((o) => (o.inventaire || o.vu) && (o.etat || 'detected') === 'detected').length
    + accounts.filter((c) => accountState(c) === 'detected').length;
  const toolsCol = column(p, 'outils', 'outil', tp('machines.tools'),
    toolsAll.filter((o) => o.etat !== 'excluded' && o.etat !== 'absent').length,
    [confirmATools ? [tp('machines.n_to_confirm', { n: confirmATools }), tp('machines.to_confirm_tip')] : null],
    null,
    [groupInv(null, toolsLines(p, toolsAll)) || h('div', { class: 'faint mc-empty', text: tp('machines.no_tool') }),
      groupInv(tp('machines.accounts'), accountsLines(p, accounts))]);

  // Projects: the projects the machine declares, as links to the Projects screen
  // (to approve first), then its roots and their option "Trust new projects".
  const confirmARoots = roots.filter((r) => r.state === 'detected').length;
  const reposCol = column(p, 'depots', 'depot', tp('machines.repos'),
    (p.repositories || []).filter((d) => !(d.ignored && !d.checked)).length, [
      p.repositories_to_check ? [tp('machines.n_to_approve', { n: p.repositories_to_check }), tp('machines.to_approve_tip')] : null,
      confirmARoots ? [tn('machines.root_to_confirm_n', confirmARoots), tp('machines.root_to_confirm_tip')] : null,
      // The checked projects that the last discovery no longer sees.
      missingTag(p.missing_repositories) ? [missingTag(p.missing_repositories),
        tp('machines.missing_tip_card'), 'discrete'] : null],
    null,
    [projectsBlock(p, claimed) || h('div', { class: 'faint mc-empty', text: tp('machines.no_depot_declared') }),
      roots.length ? groupInv(tp('machines.roots'), rootBlocks(p, roots)) : null,
      machineFlow(p, libs),
      h('a', { class: 'mc-link', href: '/projects',
        'aria-label': tp('machines.open_projects_aria', { machine: p.machine,
          resume: p.repositories_to_check ? tn('machines.to_approve', p.repositories_to_check) : tp('machines.nothing_to_approve') }) },
        tp('machines.open_projects'), icon('fleche'))],
    tp('machines.depot_help'));

  // Sessions: per repository, one line each (reachable ones first), know-how per tool; the
  // detail is in Sessions, filtered on the machine.
  const states = p.sessions.map(sessionState);
  const sorted = p.sessions.map((s, i) => [s, i])
    .sort((a, b) => (ORDER_STATE[sessionState(a[0])] - ORDER_STATE[sessionState(b[0])]) || (a[1] - b[1]))
    .map(([s]) => s);
  const know = sessionsCapabilities(p.sessions, libs, deprecated);
  const colSessions = column(p, 'sessions', 'sessions', tp('nav.sessions'), states.length, [],
    states.length ? h('span', { class: 'mc-col-states' }, machineSessionStates(states).flatMap((x, i) =>
      [i ? ' · ' : '', h('span', { class: `e-${x.etat}`, text: x.texte })])) : null,
    states.length ? [barByRepo(p.sessions), h('div', { class: 'mc-sls' }, sorted.map(sessionLine)),
      h('a', { class: 'mc-link', href: machineSessionsPath(p.machine),
        'aria-label': tp('machines.open_sessions_aria', { resume: machineSessionsSummary(states), machine: p.machine }) },
      tp('machines.open_in_sessions'), icon('fleche')),
      know ? groupInv(tp('machines.skills'), know) : null]
      : h('div', { class: 'faint mc-empty', text: tp('machines.no_session') }));

  // Discreet read-only summary when agents of this machine are shared with a team;
  // full sharing management lives on the Teams screen.
  const lentSummary = machineLentSummaryLine(p.machine, availabilities && availabilities.items);

  return h('article', { class: 'card mc', dataset: { machine: p.machine } },
    h('div', { class: 'mc-t' },
      h('span', { class: 'mc-os', 'aria-hidden': 'true' }, icon(p.system && p.system.os === 'linux' ? 'terminal' : 'ecran')),
      h('div', { class: 'mc-name' }, h('h3', { text: p.machine }), lineSystem(p.system)),
      p.kind !== 'machine' ? tag(p.kind) : null,
      tagConnector(p)),
    lentSummary,
    h('div', { class: 'mc-cols' }, toolsCol, reposCol, colSessions),
    // Its token, its identities, "Merge…", "Remove…": for the one who administers it.
    token ? machineAdmin(token, tokens, loadMachineScreen) : null);
}

/**
 * The card of a machine only the administration knows (a token, nothing declared to the
 * directory): its name, its token, its identities and the actions; `tokens`: the machines
 * it can be merged into.
 */
function cardTokenOnly(token, tokens) {
  return h('article', { class: 'card mc', dataset: { machine: token.name } },
    h('div', { class: 'mc-t' },
      h('span', { class: 'mc-os', 'aria-hidden': 'true' }, icon('ecran')),
      h('div', { class: 'mc-name' }, h('h3', { text: token.name })),
      token.kind !== 'machine' ? tag(token.kind) : null),
    h('div', { class: 'faint mc-empty', text: tp('machines.nothing_declared') }),
    machineAdmin(token, tokens, loadMachineScreen));
}

/**
 * `opts`: the options of `api` (`{delaiMs}`, the timeout of a poll), carried by the 20 s
 * tick only.
 */
/**
 * The screen: the installation and, for the platform admin, the enrollment desk at the
 * top; one card per machine (the directory: tools, projects, sessions; the
 * administration: token, identities, actions); the machines at rest; the removed machines
 * at the foot. The accounts and their plans have their own screen (subscriptions.js).
 *
 * `opts`: the options of `api` (`{delaiMs}`), the timeout of a poll), carried by the 20 s
 * tick only.
 */
export async function loadMachineScreen(opts) {
  const el = $('#view-postes');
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
    if (e.status !== 401) clear(el).appendChild(errorBox(e));
    return;
  }
  if (enrollments) setBadge(enrollments.pending.items.length);
  const accountsById = new Map((data.tool_accounts || []).map((c) => [c.id, c]));
  const { claimed } = placeRepositories((directory && directory.items) || [], data.machines);
  const sheet = machinesSheet(data.machines, tokens && tokens.actives, tokens && tokens.withRetired);
  const tokensList = tokens ? tokens.actives : [];
  const cards = sheet.cards;
  const activeOnes = cards.filter((card) => card.lively);
  const ofHosts = (pick) => cards.reduce((n, card) => n + (card.host ? pick(card.host) : 0), 0);
  const confirmN = ofHosts((p) => p.to_confirm || 0);
  const reposN = ofHosts((p) => p.repositories_to_check || 0);
  const nSessions = ofHosts((p) => p.sessions.length);
  const announcement = freshAnnouncement();
  el.replaceChildren(h('div', { class: 'machines-page' },
    h('div', { class: 'machines-title' },
      h('div', null, h('h1', { text: tp('nav.postes') }),
        h('p', { text: machinesSubtitle({ machines: activeOnes.length, sessions: nSessions, aConfirmer: confirmN, depots: reposN }) })),
      h('div', { class: 'machines-head' },
        h('span', { class: 'machines-update', text: stamp() }),
        installControl(loadMachineScreen))),
    enrollments ? enrollDesk(enrollments, loadMachineScreen) : null,
    installPanel(loadMachineScreen),
    announcement ? h('div', { class: 'ok-line mannouncement', role: 'status', text: announcement }) : null,
    cards.length ? h('div', { class: 'machines-cards' }, cards.map((card) => (card.host
      ? cardMachine(card.host, accountsById, libs, availabilities, claimed, card.token, tokensList)
      : cardTokenOnly(card.token, tokensList))))
      : h('div', { class: 'empty', text: tp('machines.none_active_sentence') }),
    sheet.quiet.length ? h('div', { class: 'machines-quiet' }, icon('chevron'),
      tn('machines.idle', sheet.quiet.length),
      h('span', { class: 'mono', text: sheet.quiet.join(' · ') })) : null,
    tokens ? removedBlock(sheet.removed, tokensList, loadMachineScreen) : null));
}
