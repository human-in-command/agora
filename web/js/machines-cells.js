/*
 * Odea v2 — machines-cells.js:
 * interactive controls and inline machine detail drawer of the Machines screen:
 * switches (rights, tools, projects), pending decision actions, enrollment rows,
 * 4-tab progressive detail drawer (Tools, Projects, Rights & folders, Advanced),
 * and the "···" machine menu. Zero decorative icons or spheres.
 *
 * Native ES module, no build tool; imported by machines.js.
 */

import { ago, api, clear, errorBox, h, navigate, sessionState, toolName, when } from './core.js';
import { enrollCard, machineAdmin } from './admin.js';
import { toggleReconnect } from './machine-connect.js';
import { canReconnect } from './machine-connect-pure.js';
import { connectableTools, OUTILS, providerName } from './outils.js';
import { doOpenMenu } from './session-actions.js';
import { machineLentSummaryLine } from './layouts.js';
import { tn, tp } from './i18n-pure.js';
import { deprecatedMark, mergeCandidates, repoSlot, trustedRoots } from './machines-pure.js';
import { machineSessionsPath } from './sessions-pure.js';
import { projectPath, sheetlessPath } from './repositories-pure.js';
import { filterItems, filterVisible, focusAfter, launchesElsewhere } from './machines-view-pure.js';
import { bulkApprovePayload, focusAfterGroupBulk, PENDING_GROUPS_VISIBLE, pendingKindCounts,
  slicePendingGroups, summarizeBulkResult } from './machines-pending-pure.js';
import { folderName, ignoredRepos, nonNativeProvider, projectSessions, toolSessions, trustOf } from './machines-board-pure.js';
import { toolPath } from './tool-sheet-pure.js';
import { accountsLines, action, choiceWords, connectorFacts, contextBadge, groupInv, lineSystem,
  machineFlow, machineTools, rootBlocks, sectionIgnores, tagConnector } from './machines-inventory.js';

const CHOICES = '/api/v3/ui/machines/choices';
const SAID = { on: 'machines.used', off: 'machines.ignored', none: 'machines.not_there' };

const safeId = (s) => String(s).replace(/[^A-Za-z0-9_-]/g, '_');
const onMachine = (what, c) => tp('machines.on_machine', { quoi: what, machine: c.name });
const changeable = (c) => !!(c.host && c.mine && c.host.connector);
const working = (s) => sessionState(s) === 'occupee';
const nativeProviderOf = (t) => (OUTILS[t] || {}).fournisseur || null;

/** Status container for a row. */
export const message = () => h('div', { class: 'inv-msg mb-msg', role: 'status' });

function toolCost(c, tool) {
  const n = toolSessions(c.host, tool);
  return n ? tn('machines.unuse_tool', n) : null;
}

function projectCost(c, name) {
  const { n, stopped } = projectSessions(c.host, name);
  if (!n) return null;
  if (!stopped) return tn('machines.unuse_goes_on', n);
  return stopped === n ? tn('machines.unuse_stops', n) : tn('machines.unuse_some', stopped, { total: n });
}

function toggle(on, what, key, msg, call, { title = null, partial = false } = {}) {
  const b = h('button', { class: `mb-switch${on ? ' on' : ''}${partial ? ' partial' : ''}`, type: 'button', role: 'switch',
    'aria-checked': String(on), 'aria-label': what, title, disabled: !call, dataset: { key } });
  if (call) b.addEventListener('click', () => call(b, msg));
  return b;
}

/** Non-native provider label when the linked account differs from the tool's native provider. */
export function pairProvider(tool, accountId, accountsById) {
  const provider = accountId != null && accountsById ? (accountsById.get(accountId) || {}).provider : null;
  const p = nonNativeProvider(tool, provider, nativeProviderOf);
  return p ? providerName(p) : null;
}

const useTool = (c, tool) => (on) => api('POST', CHOICES,
  { machine_id: c.id, kind: 'tool', key: tool, state: on ? 'confirmed' : 'excluded' });

/** Where a project of a machine is on the Projects screen: its sheet, or its entry without. */
export function projectHref(machine, d, claimed) {
  const project = claimed.get(`${machine}|${d.key}`);
  return project ? projectPath(project.id) : sheetlessPath(machine, d.key);
}

/** Plain-text link to a tool's capabilities sheet (no decorative icon). */
export function toolTitle(tool, deprecated) {
  return h('a', { class: 'ml-tool-link', href: toolPath(tool), dataset: { key: `sheet|${tool}` } },
    toolName(tool), deprecated ? h('small', { text: ` (${deprecatedMark()})` }) : null);
}

/** Label of a pending decision item. */
export function pendingItemLabel(x, claimed) {
  const kindTag = h('span', { class: 'ml-kind-tag', text: tp(`machines.kind_short_${x.kind}`) });
  if (x.kind === 'tool') {
    return [kindTag, toolTitle(x.key, false), x.detail ? h('span', { class: 'mono ml-muted', text: x.detail }) : null];
  }
  if (x.kind === 'repository') {
    const toolsTxt = (x.tools || []).map(toolName).join(', ');
    return [
      kindTag,
      h('a', { class: 'ml-name-link', href: projectHref(x.machine, { key: x.key }, claimed), text: x.label }),
      contextBadge(claimed.get(`${x.machine}|${x.key}`)),
      x.detail ? h('span', { class: 'mono ml-pend-path', text: x.detail, title: x.detail }) : null,
      toolsTxt ? h('span', { class: 'ml-muted', text: `· ${toolsTxt}` }) : null,
    ];
  }
  return [kindTag, h('span', { class: x.kind === 'root' ? 'mono ml-name-link' : 'ml-name-link', text: x.label })];
}

/** The state of a machine in a few words. */
export function machineState(c) {
  if (c.health === 'cut') return h('span', { class: 'ml-state cut', title: tp('machines.access_cut_tip'), text: tp('machines.access_cut') });
  if (c.health === 'live') {
    const n = c.host.sessions.filter(working).length;
    return h('span', { class: 'ml-state live', text: n ? tn('machines.working', n) : tp('machines.resting') });
  }
  if (c.health === 'away') {
    const seen = c.host.connector.seen_at;
    return h('span', { class: 'ml-state away', text: seen ? tp('machines.off_since', { quand: when(seen) }) : tp('machines.off') });
  }
  if (c.health === 'no_service') return h('span', { class: 'ml-state away', title: tp('machines.no_service_tip'), text: tp('machines.no_service_short') });
  return h('span', { class: 'ml-state away', title: tp('machines.nothing_declared'), text: tp('machines.nothing_yet') });
}

/**
 * Creates the interactive cell, menu, and inline detail renderers bound to the Machines controller.
 */
export function createMachineCells(ctx) {
  function save(b, msg, call) {
    return action([b], msg, async () => { await call(); ctx.setFocusTarget(b.dataset.key); });
  }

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

  function launchCell(c, msg, machines) {
    const on = c.host ? launchesElsewhere(c.host, machines) : null;
    if (on === null) return null;
    return toggle(on, onMachine(tp('machines.right_launch'), c), `launch|${c.id}`, msg, c.mine ? (b) => save(b, msg,
      () => api('PUT', `/api/v3/ui/machines/${c.id}/launches-elsewhere`, { launches_elsewhere: !on })) : null,
    { title: tp('machines.launches_elsewhere') });
  }

  function trustCell(c, msg) {
    const t = trustOf(c.host);
    if (!t) return null;
    const one = t.roots.length === 1;
    const on = t.state !== 'off';
    const where = t.state === 'partial' ? tp('machines.trust_in', { dossiers: t.trusted.map(folderName).join(', ') }) : null;
    return [toggle(on, onMachine(tp('machines.right_trust'), c), `trust|${c.id}`, msg, !changeable(c) ? null
      : one ? (b) => save(b, msg, () => api('POST', CHOICES, { machine_id: c.id, kind: 'trusted_root', key: t.roots[0].path,
        state: on ? 'excluded' : 'confirmed' }))
        : () => ctx.openMachineTab(c.id, 'rights'),
    { title: (t.trusted.length ? t.trusted : t.roots.map((r) => r.path)).join('\n'), partial: t.state === 'partial' }),
    where ? h('small', { class: 'ml-muted', text: where }) : null];
  }

  function toolSwitch(c, row, msg) {
    const cell = row.cells.get(c.id);
    if (!cell || cell.fixed || !changeable(c)) return null;
    const on = cell.state === 'on';
    const what = onMachine(toolName(row.tool), c);
    const b = toggle(on, what, `tool|${c.id}|${row.tool}`, msg, null, { title: `${what} · ${tp(SAID[on ? 'on' : 'off'])}` });
    return wired(b, on, what, msg, useTool(c, row.tool), toolCost(c, row.tool));
  }

  function toolCell(c, row, msg) {
    const cell = row.cells.get(c.id);
    if (!cell) return h('span', { class: 'ml-cell-none', text: '—' });
    const sw = toolSwitch(c, row, msg);
    if (sw) return sw;
    const state = cell.state === 'new' ? 'off' : cell.state;
    return h('span', { class: 'ml-cell-txt', text: tp(SAID[state]) });
  }

  function projectToggle(c, d, msg) {
    const what = onMachine(d.name || d.key, c);
    const slot = repoSlot(d, trustedRoots((c.host.inventory && c.host.inventory.roots) || []));
    const on = !!d.checked;
    if (!changeable(c)) {
      return h('span', { class: 'ml-cell-txt', text: tp(on ? 'machines.state_approved' : 'machines.state_excluded'), title: slot.aide });
    }
    const b = toggle(on, what, `repo|${c.id}|${d.key}`, msg, null, { title: [d.path, slot.aide].filter(Boolean).join('\n') });
    return wired(b, on, what, msg, (next) => api('POST', CHOICES,
      { machine_id: c.id, kind: 'repository', key: d.key, state: next ? 'confirmed' : 'excluded' }),
    projectCost(c, d.name || d.key));
  }

  function pendingButton(x, text, primary, call, buttons, msg, groupKey) {
    const b = h('button', { class: `btn small${primary ? ' primary' : ''}`, type: 'button', text,
      'aria-label': `${text} · ${x.kind === 'tool' ? toolName(x.label) : x.label} · ${x.machine}`,
      'aria-disabled': x.enabled ? null : 'true', title: x.enabled ? null : tp(x.reason) });
    b.addEventListener('click', () => {
      if (!x.enabled) return;
      const next = focusAfter(ctx.getPendingDrawn(), x.id);
      action(buttons, msg, async () => {
        await call();
        if (groupKey) ctx.clearBulkError(groupKey);
        ctx.setFocusTarget(next ? `pending|${next}` : 'title');
      });
    });
    buttons.push(b);
    return b;
  }

  function pendingChoice(x, msg, groupKey = null) {
    const buttons = [];
    const choose = (state) => () => api('POST', CHOICES, { machine_id: x.machineId, state, ...x.body });
    const repository = x.kind === 'repository';
    const [yes, no] = repository ? [tp('machines.approve'), tp('machines.ignore')] : choiceWords(x.kind);
    return h('div', { class: 'ml-pend-actions', dataset: { key: `pending|${x.id}` } },
      pendingButton(x, yes, true, choose('confirmed'), buttons, msg, groupKey),
      pendingButton(x, no, false, repository
        ? () => api('POST', '/api/v3/ui/machines/projects/dismiss', { machine_id: x.machineId, key: x.key, ignored: true })
        : choose('excluded'), buttons, msg, groupKey));
  }

  function enrollmentRow(x, m) {
    const e = m.codes.get(x.key);
    const id = `mb-enroll-${safeId(x.key)}`;
    const open = ctx.examined.has(x.key);
    return h('div', { class: 'ml-enroll-row', dataset: { key: `pending|${x.id}` } },
      h('div', { class: 'ml-enroll-head' },
        h('span', { class: 'ml-kind-tag', text: tp('machines.kind_short_enrollment') }),
        h('b', { text: x.label }),
        h('span', { class: 'ml-muted', text: `${tp('machines.enroll_asks', { code: x.key })}${x.at ? ` · ${ago(x.at)}` : ''}` }),
        h('button', { class: 'btn small primary', type: 'button', text: tp('machines.examine'), 'aria-expanded': String(open), 'aria-controls': id,
          onclick: () => { if (open) ctx.examined.delete(x.key); else ctx.examined.add(x.key); ctx.redraw(); } })),
      e && open ? h('div', { id, class: 'ml-enroll-body' }, enrollCard(e, ctx.reload)) : null);
  }

  async function runBulkApprove(g, groupEl, msg) {
    const safe = g.safeItems || [];
    if (!safe.length) return;
    const buttons = [...groupEl.querySelectorAll('button')];
    buttons.forEach((b) => { b.disabled = true; });
    clear(msg);
    const results = [];
    for (const item of safe) {
      const payload = bulkApprovePayload(item);
      if (!payload) continue;
      try {
        await api('POST', CHOICES, payload);
        results.push({ item, ok: true, error: null });
      } catch (e) {
        if (e.status === 401) {
          buttons.forEach((b) => { b.disabled = false; });
          return;
        }
        results.push({ item, ok: false, error: e });
      }
    }
    const summary = summarizeBulkResult(results);
    if (!summary.failed.length) {
      ctx.clearBulkError(g.key);
      ctx.setFocusTarget(focusAfterGroupBulk(ctx.getPendingGroups(), g.key));
      await ctx.reload();
      return;
    }
    if (summary.succeeded > 0) {
      ctx.setBulkError(g.key, { machine: g.machine, ...summary });
      ctx.setFocusTarget(`pending-bulk|${g.key}`);
      await ctx.reload();
      return;
    }
    buttons.forEach((b) => { b.disabled = false; });
    if (summary.firstError) msg.appendChild(errorBox(summary.firstError));
  }

  function bulkErrorBanner(g, err) {
    if (!err) return null;
    return h('div', { class: 'ml-bulk-error', role: 'alert' },
      h('div', { class: 'ml-bulk-error-head' },
        h('span', { text: tp('machines.bulk_partial_error', {
          machine: err.machine || g.machine, ok: err.succeeded, total: err.total, failed: err.failed.length,
        }) }),
        h('button', { class: 'btn small', type: 'button', text: tp('common.close'),
          onclick: () => { ctx.clearBulkError(g.key); ctx.redraw(); } })),
      err.firstError ? errorBox(err.firstError) : null);
  }

  function pendingRow(x, m, groupKey) {
    const msg = message();
    return h('div', { class: 'ml-pend-row' },
      h('div', { class: 'ml-pend-main' }, ...pendingItemLabel(x, m.claimed)),
      pendingChoice(x, msg, groupKey),
      msg);
  }

  function pendingGroup(g, m, state) {
    const groupMsg = message();
    const bulkErr = ctx.getBulkError(g.key);
    const groupEl = h('div', { class: 'ml-pend-group', dataset: { machine: g.machine } });
    const bulkBtn = g.canBulkApprove ? h('button', {
      class: 'btn small primary ml-bulk-btn',
      type: 'button',
      text: tp('machines.approve_all_n', { n: g.safeItems.length }),
      'aria-label': tp('machines.approve_all_aria', { n: g.safeItems.length, machine: g.machine }),
      dataset: { key: `pending-bulk|${g.key}` },
      onclick: () => runBulkApprove(g, groupEl, groupMsg),
    }) : null;
    let groupFoot = null;
    if (g.hiddenItemsCount > 0 || (g.canFold && g.expanded && !state.showAll)) {
      groupFoot = h('div', { class: 'ml-pend-group-foot' },
        h('button', {
          class: 'ml-pend-link-btn',
          type: 'button',
          'aria-expanded': String(g.expanded),
          dataset: { key: `pending-group-more|${g.key}` },
          text: g.hiddenItemsCount > 0
            ? tn('machines.pending_group_more', g.hiddenItemsCount, { machine: g.machine })
            : tp('machines.pending_less'),
          onclick: () => {
            const next = new Set(state.expandedGroups);
            if (g.hiddenItemsCount > 0) next.add(g.key);
            else next.delete(g.key);
            ctx.setPendingState({ ...state, expandedGroups: next });
            ctx.redraw();
          },
        }));
    }
    groupEl.replaceChildren(...[
      h('div', { class: 'ml-pend-group-head' },
        h('div', { class: 'ml-pend-group-title' },
          h('span', { class: 'ml-pend-group-name', text: g.machine }),
          h('span', { class: 'ml-pend-group-count', text: String(g.total) })),
        bulkBtn),
      bulkErrorBanner(g, bulkErr),
      groupMsg,
      ...g.visibleItems.map((x) => pendingRow(x, m, g.key)),
      groupFoot,
    ].filter(Boolean));
    return groupEl;
  }

  function pendingBox(m, grouped) {
    if (!grouped || !grouped.total) return null;
    const state = ctx.getPendingState();
    const slice = slicePendingGroups(grouped.groups, state);
    const breakdown = pendingKindCounts(ctx.getPendingDrawn())
      .map((k) => tn(`machines.pending_count_${k.kind}`, k.count))
      .join(' · ');
    const toggleAllBtn = slice.anyFoldable ? h('button', {
      class: 'btn small ml-pend-toggle-all',
      type: 'button',
      'aria-expanded': String(slice.isFullyExpanded),
      dataset: { key: 'pending-show-all' },
      text: tp(slice.isFullyExpanded ? 'machines.pending_less' : 'machines.pending_show_all'),
      onclick: () => {
        ctx.setPendingState(slice.isFullyExpanded
          ? { showAll: false, showAllGroups: false, expandedGroups: new Set() }
          : { showAll: true, showAllGroups: true, expandedGroups: new Set() });
        ctx.redraw();
      },
    }) : null;
    const showGroupsToggle = slice.hiddenGroupsCount > 0
      || (grouped.groups.length > PENDING_GROUPS_VISIBLE && state.showAllGroups && !state.showAll);
    const groupsFoot = showGroupsToggle ? h('div', { class: 'ml-pending-more-wrap' },
      h('button', {
        class: 'btn small mb-more-rows',
        type: 'button',
        'aria-expanded': String(state.showAllGroups),
        dataset: { key: 'pending-groups-more' },
        text: slice.hiddenGroupsCount > 0
          ? tn('machines.pending_machines_more', slice.hiddenGroupsCount)
          : tp('machines.pending_machines_less'),
        onclick: () => {
          ctx.setPendingState({ ...state, showAllGroups: !state.showAllGroups });
          ctx.redraw();
        },
      })) : null;
    return h('section', { class: 'ml-pending-strip', id: 'ml-pending', 'aria-label': tp('machines.pending_heading') },
      h('div', { class: 'ml-pending-strip-head' },
        h('div', { class: 'ml-pending-head-left' },
          h('h2', { text: tp('machines.pending_heading') }),
          h('span', { class: 'ml-gold-pill', text: String(grouped.total) }),
          breakdown ? h('span', { class: 'ml-pending-breakdown', text: breakdown }) : null),
        toggleAllBtn),
      grouped.enrollments.length ? h('div', { class: 'ml-enroll-list' },
        grouped.enrollments.map((x) => enrollmentRow(x, m))) : null,
      slice.visibleGroups.map((g) => pendingGroup(g, m, state)),
      groupsFoot);
  }

  // -- inline 4-tab progressive disclosure drawer --

  function detailTools(c, m) {
    const list = c.host ? machineTools(c.host).filter((o) => o.etat !== 'absent') : [];
    if (!list.length) return h('p', { class: 'ml-empty', text: tp('machines.no_tool', { tools: connectableTools().join(', ') }) });
    const byTool = new Map(m.tools.map((r) => [r.tool, r]));
    return h('div', { class: 'ml-sub-list' }, list.map((o) => {
      const fallbackState = o.etat === 'excluded' ? 'off' : o.etat === 'detected' ? 'new' : 'on';
      const row = byTool.get(o.outil) || {
        tool: o.outil, deprecated: o.deprecie,
        cells: new Map([[c.id, { state: fallbackState, version: o.version, fixed: !o.etat, account: o.account }]]),
      };
      const msg = message();
      const prov = pairProvider(o.outil, o.account, m.accountsById);
      const stateKey = o.etat === 'excluded' ? 'machines.ignored' : o.etat === 'detected' ? 'machines.inv_to_confirm' : 'machines.used';
      return h('div', { class: 'ml-sub-row' },
        h('div', { class: 'ml-sub-main' },
          toolTitle(o.outil, o.deprecie),
          o.version ? h('span', { class: 'mono ml-muted', text: o.version }) : null,
          prov ? h('span', { class: 'ml-muted', text: `· ${prov}` }) : null,
          h('span', { class: `ml-chip-state ${o.etat || 'confirmed'}`, text: tp(stateKey) })),
        h('div', { class: 'ml-sub-right' }, toolCell(c, row, msg)),
        msg);
    }));
  }

  function detailProjects(c, m) {
    const allRepos = (c.host && c.host.repositories) || [];
    const active = allRepos.filter((d) => !(d.ignored && !d.checked));
    const ignored = c.host ? ignoredRepos(c.host) : [];
    if (!active.length && !ignored.length) return h('p', { class: 'ml-empty', text: tp('machines.no_depot_declared') });
    const box = h('div', { class: 'ml-sub-list' });
    const renderRows = (q) => {
      const found = filterItems(active, q, (d) => [d.name, d.path, ...(d.tools || [])]);
      box.replaceChildren(...(found.length ? found.map((d) => {
        const msg = message();
        const toolsTxt = (d.tools || []).map(toolName).join(', ');
        return h('div', { class: `ml-sub-row${d.checked ? '' : ' off'}` },
          h('div', { class: 'ml-sub-main' },
            h('a', { class: 'ml-name-link', href: projectHref(c.name, d, m.claimed), text: d.name || d.key }),
            contextBadge(m.claimed.get(`${c.name}|${d.key}`)),
            h('span', { class: 'mono ml-pend-path', text: d.path, title: d.path }),
            toolsTxt ? h('span', { class: 'ml-muted', text: `· ${toolsTxt}` }) : null),
          h('div', { class: 'ml-sub-right' }, projectToggle(c, d, msg)),
          msg);
      }) : [h('p', { class: 'ml-empty', text: tp('machines.filter_none') })]));
    };
    const v = ctx.getView();
    const filterKey = `filter|projects|${c.id}`;
    let filter = null;
    if (filterVisible({ n: active.length, query: v.projectQuery, focused: ctx.getFocusedKey() === `field|${filterKey}`, wasShown: v.projectFilterShown })) {
      v.projectFilterShown = true;
      filter = h('input', { type: 'search', class: 'mb-filter', value: v.projectQuery,
        placeholder: tp('machines.search_project'), 'aria-label': tp('machines.search_project'),
        autocomplete: 'off', spellcheck: 'false', dataset: { key: filterKey, pollFree: '' } });
      filter.classList.add('ml-search', 'ml-sub-search');
      filter.addEventListener('input', () => { v.projectQuery = filter.value; ctx.saveView(); renderRows(filter.value); });
    }
    renderRows(v.projectQuery);
    return h('div', { class: 'ml-projects-wrap' },
      filter,
      box,
      ignored.length ? sectionIgnores(c.host, ignored, ctx.reload, m.claimed) : null);
  }

  function detailRights(c, m) {
    const p = c.host;
    const msgL = message();
    const launch = launchCell(c, msgL, m.machines);
    const roots = (p && p.inventory && p.inventory.roots) || [];
    return h('div', { class: 'ml-rights-detail' },
      launch ? h('div', { class: 'ml-sub-row' },
        h('div', { class: 'ml-sub-main' },
          h('strong', { text: tp('machines.right_launch') }),
          h('span', { class: 'ml-muted', text: tp('machines.launches_elsewhere') })),
        h('div', { class: 'ml-sub-right' }, launch),
        msgL) : null,
      p ? machineFlow(p) : null,
      h('div', { class: 'ml-roots-block' },
        h('h3', { class: 'ml-sub-heading', text: tp('machines.folders') }),
        roots.length ? rootBlocks(p, roots) : h('p', { class: 'ml-empty', text: tp('machines.no_root') })));
  }

  function detailAdvanced(c, m) {
    const p = c.host;
    const accounts = p ? (p.tool_accounts || []).map((id) => m.accountsById.get(id)).filter(Boolean) : [];
    return h('div', { class: 'ml-advanced-detail' },
      p ? h('div', { class: 'mb-facts' }, tagConnector(p), lineSystem(p.system)) : null,
      p ? connectorFacts(p) : null,
      accounts.length ? groupInv(tp('machines.accounts'), accountsLines(p, accounts)) : null,
      p ? machineLentSummaryLine(p.machine, m.availabilities && m.availabilities.items) : null,
      c.token ? machineAdmin(c.token, m.tokensList, ctx.reload) : null);
  }

  function machineDetailDrawer(c, m, counts) {
    const activeTab = ctx.getView().openTab || 'tools';
    const tabs = [
      ['tools', `${tp('machines.tools')} (${counts.totalTools})`],
      ['projects', `${tp('machines.repos')} (${counts.totalProjects})`],
      ['rights', tp('machines.tab_rights_folders')],
      ['advanced', tp('machines.tab_advanced')],
    ];
    let content = null;
    if (activeTab === 'tools') content = detailTools(c, m);
    else if (activeTab === 'projects') content = detailProjects(c, m);
    else if (activeTab === 'rights') content = detailRights(c, m);
    else content = detailAdvanced(c, m);

    return h('div', { class: 'ml-detail', id: `ml-detail-${c.id}` },
      h('div', { class: 'ml-detail-bar' },
        h('div', { class: 'ml-tabs', role: 'tablist', 'aria-label': c.name },
          tabs.map(([id, label]) => h('button', {
            class: `ml-tab${activeTab === id ? ' on' : ''}`,
            type: 'button',
            role: 'tab',
            'aria-selected': String(activeTab === id),
            dataset: { key: `tab|${c.id}|${id}` },
            text: label,
            onclick: () => ctx.show({ openMachine: c.id, openTab: id }),
          }))),
        counts.sessions ? h('a', { class: 'ml-sessions-link', href: machineSessionsPath(c.name),
          text: `${tn('machines.menu_sessions', counts.sessions)} ›` }) : null),
      h('div', { class: 'ml-detail-body' }, content));
  }

  function machineMenu(c, m) {
    const b = h('button', { class: 'ml-menu-btn', type: 'button', text: '···', 'aria-haspopup': 'menu', 'aria-expanded': 'false',
      'aria-label': tp('machines.menu_of', { machine: c.name }), dataset: { key: `menu|${c.id}` } });
    const items = () => {
      const out = [];
      const n = c.host ? c.host.sessions.length : 0;
      if (n) out.push({ label: tn('machines.menu_sessions', n), action: () => navigate(machineSessionsPath(c.name)) });
      out.push({ label: tp('machines.tools'), action: () => ctx.openMachineTab(c.id, 'tools') });
      out.push({ label: tp('machines.repos'), action: () => ctx.openMachineTab(c.id, 'projects') });
      if (c.host) out.push({ label: tp('machines.tab_rights_folders'), action: () => ctx.openMachineTab(c.id, 'rights') });
      out.push({ label: tp('machines.tab_advanced'), action: () => ctx.openMachineTab(c.id, 'advanced') });
      if (c.host && c.health !== 'cut' && canReconnect(c.host)) {
        out.push({ label: tp('reconnect.button'), action: () => toggleReconnect(c.host, ctx.connectView) });
      }
      if (c.token && !c.token.is_operator && c.mine) {
        out.push('-');
        if (mergeCandidates(c.token, m.tokensList).length) {
          out.push({ label: tp('admin.merge_dots'), action: () => ctx.openMachineTab(c.id, 'advanced', '.mmerge-btn') });
        }
        out.push({ label: tp('admin.retire_dots'), action: () => ctx.openMachineTab(c.id, 'advanced', '.mwithdrawal-btn') });
        if (c.token.active_token) {
          out.push({ label: tp('machines.menu_cut'), danger: true, action: () => ctx.openMachineTab(c.id, 'advanced', '.mrevoke-btn') });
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
    projectToggle,
    pendingBox,
    machineDetailDrawer,
    machineMenu,
  };
}
