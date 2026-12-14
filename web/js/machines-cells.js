/*
 * Agora v2 — machines-cells.js:
 * interactive cells of the Machines board (rights switches, tool & project discs, pending
 * decisions, enrollment rows) and column header controls (sphere, state, "···" menu).
 *
 * Native ES module, no build tool; imported by machines.js.
 */

import { ago, api, h, navigate, sessionState, toolName, when } from './core.js';
import { enrollCard } from './admin.js';
import { toggleReconnect } from './machine-connect.js';
import { canReconnect } from './machine-connect-pure.js';
import { OUTILS, providerName } from './outils.js';
import { toolIcon } from './tool-icons.js';
import { machineSphere } from './machine-sphere.js';
import { doOpenMenu } from './session-actions.js';
import { tn, tp } from './i18n-pure.js';
import { deprecatedMark, mergeCandidates, repoSlot, trustedRoots } from './machines-pure.js';
import { machineSessionsPath } from './sessions-pure.js';
import { projectPath, sheetlessPath } from './repositories-pure.js';
import { focusAfter, launchesElsewhere } from './machines-view-pure.js';
import { folderName, nonNativeProvider, projectSessions, toolSessions, trustOf } from './machines-board-pure.js';
import { toolPath } from './tool-sheet-pure.js';
import { action, choiceWords, contextBadge, icon } from './machines-inventory.js';

const CHOICES = '/api/v3/ui/machines/choices';
const SAID = { on: 'machines.used', off: 'machines.ignored', none: 'machines.not_there' };

const safeId = (s) => String(s).replace(/[^A-Za-z0-9_-]/g, '_');
const onMachine = (what, c) => tp('machines.on_machine', { quoi: what, machine: c.name });
// What the owner can change: their own machine, once its connector has declared it.
const changeable = (c) => !!(c.host && c.mine && c.host.connector);
const working = (s) => sessionState(s) === 'occupee';

/** The native provider of a tool (outils.js metadata), or null when it declares none. */
const nativeProviderOf = (t) => (OUTILS[t] || {}).fournisseur || null;

/** Status container for a board row. */
export const message = () => h('div', { class: 'inv-msg mb-msg', role: 'status' });

/** A disc that only says its state. */
function stillDisc(state, title) {
  return h('span', { class: `mb-disc ${state}`, role: 'img', 'aria-label': title, title },
    state === 'on' ? icon('check') : null);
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

/** " · <provider>" when the cell's linked account is not the tool's native provider. */
function pairSuffix(row, cell, accountsById) {
  const provider = cell && cell.account != null && accountsById ? (accountsById.get(cell.account) || {}).provider : null;
  const p = nonNativeProvider(row.tool, provider, nativeProviderOf);
  return p ? ` · ${providerName(p)}` : '';
}

const useTool = (c, tool) => (on) => api('POST', CHOICES,
  { machine_id: c.id, kind: 'tool', key: tool, state: on ? 'confirmed' : 'excluded' });

/** Where a project of a machine is on the Projects screen: its sheet, or its entry without. */
function projectHref(machine, d, claimed) {
  const project = claimed.get(`${machine}|${d.key}`);
  return project ? projectPath(project.id) : sheetlessPath(machine, d.key);
}

/** The name of a project row, a link to the project. */
export function projectName(row, columns, claimed) {
  const first = columns.find((c) => row.cells.has(c.id));
  return h('a', { class: 'mb-name', href: projectHref(first.name, row.cells.get(first.id).repos[0], claimed), text: row.name });
}

/** The name of a tool, with its mark: a click opens its sheet. */
export function toolTitle(tool, deprecated) {
  return h('a', { class: 'mb-tool', href: toolPath(tool), dataset: { key: `sheet|${tool}` } },
    h('span', { class: 'mb-tool-ic', 'aria-hidden': 'true' }, toolIcon(tool)),
    h('span', null, toolName(tool), deprecated ? h('small', { text: ` ${deprecatedMark()}` }) : null), icon('chevron'));
}

/** What a pending row is about. `m`: what is drawn. */
export function pendingLabel(row, m) {
  const kind = h('small', { text: tp(`machines.pending_kind_${row.kind}`) });
  if (row.kind === 'tool') return [toolTitle(row.key, false), kind];
  if (row.kind !== 'repository') return [h('span', { class: row.kind === 'root' ? 'mono' : null, text: row.label }), kind];
  const x = [...row.items.values()][0];
  return [h('a', { class: 'mb-name', href: projectHref(x.machine, { key: x.key }, m.claimed), text: row.label }),
    kind, contextBadge(m.claimed.get(`${x.machine}|${x.key}`))];
}

/** The sphere of a machine: one dot per open session, lit while its agent works. */
export const sphere = (c) => machineSphere(c.id, c.health, c.host ? c.host.sessions : [], working);

/** The sphere at the head of a column; a click opens the machine's sessions. */
export function sphereHead(c) {
  const n = c.host ? c.host.sessions.length : 0;
  if (!n) return h('div', { class: 'mb-sphere' }, sphere(c));
  const label = `${c.name} · ${tn('machines.menu_sessions', n)}`;
  return h('div', { class: 'mb-sphere' }, h('a', { href: machineSessionsPath(c.name), 'aria-label': label, title: tn('machines.menu_sessions', n) }, sphere(c)));
}

/** The state of a machine in a few words. */
export function machineState(c) {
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

/**
 * Creates the interactive cell & menu renderers bound to the Machines screen state controller.
 */
export function createMachineCells(ctx) {
  /** Saves what a control of the board says; it gets the focus back once the view is reread. */
  function save(b, msg, call) {
    return action([b], msg, async () => { await call(); ctx.setFocusTarget(b.dataset.key); });
  }

  /** Under a row: what unticking does to the sessions open there, then "Untick" or "Cancel". */
  function unuseQuestion(what, cost, msg, b, call) {
    const back = () => { ctx.setAsking(null); ctx.redraw(); ctx.focusOn(b.dataset.key); };
    const no = h('button', { class: 'btn small', type: 'button', text: tp('common.cancel'), dataset: { key: 'ask|no' }, onclick: back });
    const yes = h('button', { class: 'btn small danger', type: 'button', text: tp('machines.unuse_do'), dataset: { key: 'ask|yes' } });
    yes.addEventListener('click', () => {
      ctx.setAsking(null);
      action([yes, no, b], msg, async () => { await call(); ctx.setFocusTarget(b.dataset.key); });
    });
    const box = h('div', { class: 'mb-sure', role: 'group', 'aria-label': tp('machines.unuse_ask', { quoi: what }) },
      h('p', null, h('b', { text: tp('machines.unuse_ask', { quoi: what }) }), ' ', cost), yes, no);
    box.addEventListener('keydown', (ev) => { if (ev.key === 'Escape') { ev.stopPropagation(); back(); } });
    msg.replaceChildren(box);
  }

  /** Wires a disc or a switch: a click saves; with a `cost`, turning it off is asked first. */
  function wired(b, on, what, msg, call, cost) {
    const key = b.dataset.key;
    if (!on || !cost) {
      b.addEventListener('click', () => save(b, msg, () => call(!on)));
      return b;
    }
    b.addEventListener('click', () => { ctx.setAsking(key); ctx.redraw(); ctx.focusOn('ask|no'); });
    if (ctx.getAsking() === key) unuseQuestion(what, cost, msg, b, () => call(false));
    return b;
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
        : () => ctx.openPanel(c, 'folders'),
    { title: (t.trusted.length ? t.trusted : t.roots.map((r) => r.path)).join('\n'), partial: t.state === 'partial' }),
    where ? h('small', { text: where }) : null];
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

  /** One gesture of a pending decision; inert (but focusable and explained) when disabled. */
  function pendingButton(x, text, primary, call, buttons, msg) {
    const b = h('button', { class: `btn small${primary ? ' primary' : ''}`, type: 'button', text,
      'aria-label': `${text} · ${x.kind === 'tool' ? toolName(x.label) : x.label} · ${x.machine}`,
      'aria-disabled': x.enabled ? null : 'true', title: x.enabled ? null : tp(x.reason) });
    b.addEventListener('click', () => {
      if (!x.enabled) return;
      const next = focusAfter(ctx.getPendingDrawn(), x.id);
      action(buttons, msg, async () => { await call(); ctx.setFocusTarget(next ? `pending|${next}` : 'title'); });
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
    const title = repository ? [x.detail, (x.tools || []).map(toolName).join(', ')].filter(Boolean).join('\n') : x.detail;
    return h('div', { class: 'mb-act', title: title || null, dataset: { key: `pending|${x.id}` } },
      pendingButton(x, yes, true, choose('confirmed'), buttons, msg),
      pendingButton(x, no, false, repository
        ? () => api('POST', '/api/v3/ui/machines/projects/dismiss', { machine_id: x.machineId, key: x.key, ignored: true })
        : choose('excluded'), buttons, msg));
  }

  /** A machine that asks to enter. */
  function enrollmentRow(row, m) {
    const x = row.enrollment;
    const e = m.codes.get(x.key);
    const id = `mb-enroll-${safeId(x.key)}`;
    const open = ctx.examined.has(x.key);
    return h('div', { class: 'mb-ask', dataset: { key: `pending|${x.id}` } },
      h('div', null, h('b', { text: x.label }),
        h('small', { text: `${tp('machines.enroll_asks', { code: x.key })}${x.at ? ` · ${ago(x.at)}` : ''}` }),
        h('button', { class: 'btn small primary', type: 'button', text: tp('machines.examine'), 'aria-expanded': String(open), 'aria-controls': id,
          onclick: () => { if (open) ctx.examined.delete(x.key); else ctx.examined.add(x.key); ctx.redraw(); } })),
      e && open ? h('div', { id }, enrollCard(e, ctx.reload)) : null);
  }

  /** "See the N others", or "Reduce"; null when every row shows. */
  function pendingMoreButton(rest) {
    const open = ctx.getPendingMore();
    return rest ? h('button', { class: 'btn small mb-more-rows', type: 'button', 'aria-expanded': String(open),
      text: open ? tp('machines.pending_less') : tn('machines.pending_more', rest), dataset: { key: 'pending-more' },
      onclick: () => { ctx.togglePendingMore(); ctx.redraw(); } }) : null;
  }

  /** "···": what is rare on a machine. */
  function machineMenu(c, m) {
    const b = h('button', { class: 'mb-menu', type: 'button', text: '···', 'aria-haspopup': 'menu', 'aria-expanded': 'false',
      'aria-label': tp('machines.menu_of', { machine: c.name }), dataset: { key: `menu|${c.id}` } });
    const items = () => {
      const out = [];
      const n = c.host ? c.host.sessions.length : 0;
      if (n) out.push({ label: tn('machines.menu_sessions', n), action: () => navigate(machineSessionsPath(c.name)) });
      if (c.host) out.push({ label: tp('machines.folders'), action: () => ctx.openPanel(c, 'folders') });
      out.push({ label: tp('machines.details'), action: () => ctx.openPanel(c, 'details') });
      if (c.host && c.health !== 'cut' && canReconnect(c.host)) {
        out.push({ label: tp('reconnect.button'), action: () => toggleReconnect(c.host, ctx.connectView) });
      }
      if (c.token && !c.token.is_operator && c.mine) {
        out.push('-');
        if (mergeCandidates(c.token, m.tokensList).length) {
          out.push({ label: tp('admin.merge_dots'), action: () => ctx.openPanel(c, 'details', '.mmerge-btn') });
        }
        out.push({ label: tp('admin.retire_dots'), action: () => ctx.openPanel(c, 'details', '.mwithdrawal-btn') });
        if (c.token.active_token) {
          out.push({ label: tp('machines.menu_cut'), danger: true, action: () => ctx.openPanel(c, 'details', '.mrevoke-btn') });
        }
      }
      return { titre: c.name, items: out };
    };
    b.addEventListener('click', (ev) => { ev.stopPropagation(); doOpenMenu(b, items); });
    return b;
  }

  return {
    launchCell,
    trustCell,
    toolCell,
    toolSwitch,
    projectCell,
    pendingChoice,
    enrollmentRow,
    pendingMoreButton,
    machineMenu,
  };
}
