/*
 * Odea v2 — the user's interface, tool-sheet.js:
 * the two tool capability views of the Machines screen (#728, Lot 3):
 * - /machines/tools: filterable Tools & capabilities view (Missing only, machine,
 *   subject, tool pills with lack counters, poll-free search, desktop matrix + 1-col
 *   mobile cards, collapsible per-machine installation matrix).
 * - /machines/tools/<tool>: sober individual tool sheet (factual header + machines,
 *   What it does first, Limits to know only when real lacks or local unavailability
 *   exist, Not seen yet last).
 *
 * Zero decorative icons, zero armillary spheres. Pure logic in tool-sheet-pure.js and
 * tool-capabilities-pure.js. Native ES module, no build tool.
 */

import { h, toolName } from './core.js';
import { localizeServerText, tn, tp } from './i18n-pure.js';
import { nonNativeProvider } from './machines-board-pure.js';
import { filterItems } from './machines-view-pure.js';
import { deprecatedMark } from './machines-pure.js';
import { OUTILS, providerName } from './outils.js';
import { bySubject, compareRows, knowHow, shortVersion, TOOLS_PATH, toolPath, verdict } from './tool-sheet-pure.js';
import { availableSubjects, DEFAULT_CAP_FILTERS, filterCapabilityRows, machinesForCapFilter,
  reconcileCapFilters, toolLackCounts, toolsForCapFilter } from './tool-capabilities-pure.js';

// -- shared text helpers
// ---------------------------------------------------------------------------------

const rich = (text) => text.split('*').map((x, i) => (i % 2 ? h('b', { text: x }) : x));
const nameOf = (k) => k.name || tp(`machines.know_${k.id}`);
const meaning = (k, answer) => (k.name ? null : tp(`machines.know_${k.id}_${answer}`));

function inWords(n, capital = false) {
  const w = tp('machines.count_words').split(',')[n] || String(n);
  return capital ? w.charAt(0).toUpperCase() + w.slice(1) : w;
}

function verdictText(v) {
  if (v.kind === 'none') return [tp('machines.verdict_none')];
  if (v.kind === 'all') return [tp('machines.verdict_all')];
  if (v.kind === 'but') return rich(tn('machines.verdict_but', v.no, { nb: inWords(v.no) }));
  if (v.kind === 'some') return rich(tn('machines.verdict_some', v.yes, { nb: inWords(v.yes), total: inWords(v.total) }));
  return [...rich(tn('machines.verdict_seen', v.yes, { nb: inWords(v.yes) })), ' ',
    tn('machines.verdict_unseen', v.unseen, { nb: inWords(v.unseen, true) })];
}

const backLink = () => h('a', { class: 'ts-back', href: '/machines', dataset: { key: 'tools-back' } },
  h('span', { 'aria-hidden': 'true', text: '‹ ' }), tp('nav.postes'));

const compareNavLink = () => h('a', { class: 'btn small ts-compare', href: TOOLS_PATH, dataset: { key: 'tools-compare' },
  text: tp('machines.tools_and_capabilities') });

const exceptNote = (list) => (list && list.length
  ? h('small', { class: 'ts-except', text: ` (${tp('machines.know_except', { machines: list.join(', ') })})` })
  : null);

function formatUnavailableEntries(entries) {
  return (entries || []).map((u) => {
    const why = u.reason ? localizeServerText(u.reason) : '';
    return why ? `${u.machine} : ${why}` : u.machine;
  }).join(' · ');
}

function formatNaEntries(entries) {
  const reasons = [...new Set((entries || []).map((u) => (u.reason ? localizeServerText(u.reason) : '')).filter(Boolean))];
  return reasons.join(' · ');
}

function statusBadge(status, detail = null) {
  if (status === 'yes') {
    const ex = detail && detail.except && detail.except.length ? tp('machines.know_except', { machines: detail.except.join(', ') }) : null;
    return h('div', { class: 'tc-status-wrap' },
      h('span', { class: 'tc-badge yes', text: tp('machines.cap_status_yes'), title: ex }),
      ex ? h('small', { class: 'tc-status-note', text: ex }) : null);
  }
  if (status === 'unsupported') {
    const ex = detail && detail.except && detail.except.length ? tp('machines.know_except', { machines: detail.except.join(', ') }) : null;
    return h('div', { class: 'tc-status-wrap' },
      h('span', { class: 'tc-badge unsupported', text: tp('machines.cap_status_unsupported'), title: ex }),
      ex ? h('small', { class: 'tc-status-note', text: ex }) : null);
  }
  if (status === 'unavailable') {
    const note = detail ? formatUnavailableEntries(detail.unavailable) : '';
    return h('div', { class: 'tc-status-wrap' },
      h('span', { class: 'tc-badge unavailable', text: tp('machines.cap_status_unavailable'), title: note || null }),
      note ? h('small', { class: 'tc-status-note', text: note, title: note }) : null);
  }
  if (status === 'not_applicable') {
    const why = detail ? formatNaEntries(detail.notApplicable) : '';
    const tip = why ? `${tp('machines.cap_status_not_applicable')} · ${why}` : tp('machines.cap_status_not_applicable');
    return h('div', { class: 'tc-status-wrap' },
      h('span', { class: 'tc-badge na', text: '—', title: tip, 'aria-label': tip }));
  }
  return h('div', { class: 'tc-status-wrap' },
    h('span', { class: 'tc-badge unseen', text: tp('machines.cap_status_unseen') }));
}

// -- individual tool sheet (/machines/tools/<tool>)
// ---------------------------------------------------------------------------------

const RAIL_FILTER_FROM = 13;
let railQuery = '';

function rail(tool, m) {
  const list = h('nav', { class: 'ts-rail-list', 'aria-label': tp('machines.tools') });
  const line = (r) => {
    const used = [...r.cells.values()].some((x) => x.state === 'on');
    const on = r.tool === tool;
    return h('a', {
      class: `ts-other${on ? ' on' : ''}${used ? '' : ' unused'}`,
      href: toolPath(r.tool),
      'aria-current': on ? 'page' : null,
      dataset: { key: `sheet|${r.tool}` },
      text: toolName(r.tool),
    });
  };
  const filtered = m.tools.length >= RAIL_FILTER_FROM;
  if (!filtered) railQuery = '';
  const fill = () => list.replaceChildren(...filterItems(m.tools, railQuery, (r) => [toolName(r.tool), r.tool]).map(line));
  const field = filtered ? h('input', {
    type: 'search',
    class: 'mb-filter ts-search',
    value: railQuery,
    placeholder: tp('machines.search_tool'),
    'aria-label': tp('machines.search_tool'),
    autocomplete: 'off',
    spellcheck: 'false',
    dataset: { key: 'filter|tools', pollFree: '' },
  }) : null;
  if (field) field.addEventListener('input', () => { railQuery = field.value; fill(); });
  fill();
  return h('div', { class: 'ts-rail' }, h('div', { class: 'ts-rail-top' }, backLink(), compareNavLink()), field, list);
}

const MANY_PLACES = 5;

function placeRow(c, row, tool, msg, toolSwitch, accountsById) {
  const cell = row && row.cells.get(c.id);
  const there = !!cell;
  const said = !there ? tp('machines.not_installed')
    : cell.state === 'off' ? tp('machines.ignored')
      : cell.state === 'new' ? tp('machines.inv_to_confirm')
        : cell.version ? shortVersion(cell.version) : tp('machines.used');
  const provider = cell && cell.account != null && accountsById ? (accountsById.get(cell.account) || {}).provider : null;
  const pair = nonNativeProvider(tool, provider, (t) => (OUTILS[t] || {}).fournisseur || null);
  const meta = [said, pair ? providerName(pair) : null, c.owner ? tp('machines.owned_by', { owner: c.owner }) : null]
    .filter(Boolean).join(' · ');
  return h('div', { class: `ts-place${there ? '' : ' none'}` },
    h('div', { class: 'ts-place-main' },
      h('span', { class: `ml-dot ${there ? c.health : 'away'}`, 'aria-hidden': 'true' }),
      h('span', { class: 'ts-place-name', text: c.name }),
      h('span', { class: 'ts-place-meta', title: (cell && cell.version) || null, text: meta })),
    there ? h('div', { class: 'ts-place-ctl' }, toolSwitch(c, row, msg)) : null);
}

function placesBlock(tool, row, m, toolSwitch, msg) {
  const many = m.columns.length >= MANY_PLACES;
  const shown = many ? m.columns.filter((c) => row && row.cells.has(c.id)) : m.columns;
  const rest = m.columns.filter((c) => !shown.includes(c));
  return h('div', { class: 'ts-places' },
    shown.map((c) => placeRow(c, row, tool, msg, toolSwitch, m.accountsById)),
    rest.length ? h('p', { class: 'ts-absent', text: tp('machines.not_installed_on', { machines: rest.map((c) => c.name).join(', ') }) }) : null);
}

function section(title, ...content) {
  return h('section', { class: 'ts-part' }, h('h2', { text: title }), content);
}

function skillsSection(know) {
  const groups = bySubject(know, 'yes');
  if (!groups.length) return null;
  return section(tp('machines.sheet_what_it_does'),
    h('div', { class: 'ts-skills' }, groups.map((g) => h('div', { class: 'ts-subject' },
      h('h3', { text: tp(`machines.subject_${g.subject}`) }),
      g.items.map((k) => h('div', { class: 'ts-skill' },
        h('b', null, nameOf(k), exceptNote(k.except)),
        k.name ? null : h('span', { text: meaning(k, 'yes') })))))));
}

function limitsSection(know) {
  const lacks = know.filter((k) => k.answer === 'unsupported');
  const localNotes = know.filter((k) => k.unavailable && k.unavailable.length > 0);
  if (!lacks.length && !localNotes.length) return null;
  const parts = [];
  if (lacks.length) {
    parts.push(h('div', { class: 'ts-lacks' }, lacks.map((k) => h('div', { class: 'ts-lack' },
      h('div', { class: 'ts-lack-head' },
        h('span', { class: 'tc-badge unsupported', text: tp('machines.cap_status_unsupported') }),
        h('b', null, nameOf(k), exceptNote(k.except))),
      k.name ? null : h('span', { class: 'ts-lack-desc', text: meaning(k, 'no') })))));
  }
  if (localNotes.length) {
    parts.push(h('div', { class: 'ts-local-box' },
      h('h3', { text: tp('machines.sheet_local_unavailable') }),
      h('p', { class: 'ts-hint', text: tp('machines.sheet_local_unavailable_hint') }),
      h('div', { class: 'ts-local-list' }, localNotes.map((k) => h('div', { class: 'ts-local-row' },
        h('span', { class: 'tc-badge unavailable', text: tp('machines.cap_status_unavailable') }),
        h('b', { text: nameOf(k) }),
        h('span', { class: 'ts-local-reason', text: formatUnavailableEntries(k.unavailable) }))))));
  }
  return section(tp('machines.sheet_limits'), ...parts);
}

function unseenSection(know) {
  const list = know.filter((k) => k.answer === 'unseen');
  if (!list.length) return null;
  return section(tp('machines.unseen'),
    h('p', { class: 'ts-hint', text: tp('machines.unseen_hint') }),
    h('div', { class: 'ts-unseen' }, list.map((k) => h('div', { class: 'ts-unseen-item', text: nameOf(k) }))));
}

/**
 * Individual tool sheet (/machines/tools/<tool>).
 * Order per progressive disclosure: (1) factual header + machines, (2) What it does,
 * (3) Limits to know (only when real lacks or local unavailability exist), (4) Not seen yet.
 */
export function toolSheet(tool, m, { phone, toolSwitch, msg }) {
  const row = m.tools.find((r) => r.tool === tool) || null;
  const know = knowHow(tool, m.machines);
  const head = h('div', { class: 'ts-hero' },
    h('div', { class: 'ts-name' },
      h('h1', { tabindex: '-1', dataset: { key: 'tools-title' } },
        toolName(tool), row && row.deprecated ? h('small', { text: ` (${deprecatedMark()})` }) : null),
      h('p', { class: 'ts-verdict' }, row ? verdictText(verdict(know)) : tp('machines.tool_nowhere'))),
    row ? placesBlock(tool, row, m, toolSwitch, msg) : null,
    msg);
  const body = row ? [skillsSection(know), limitsSection(know), unseenSection(know)].filter(Boolean) : [];
  return h('div', { class: `ts${phone ? ' phone' : ''}` },
    rail(tool, m),
    h('div', { class: 'ts-sheet' }, head, ...body));
}

/** On a phone, brings the selected tool pill into the horizontal rail. */
export function placeToolStrip(el) {
  const list = el.querySelector('.ts.phone .ts-rail-list');
  const on = list && list.querySelector('.on');
  if (on) list.scrollLeft = on.offsetLeft + on.offsetWidth / 2 - list.clientWidth / 2;
}

// -- filterable comparison view (/machines/tools)
// ---------------------------------------------------------------------------------

/** @typedef {ReturnType<typeof compareRows>[number]} CompareRow */

/** @type {import('./tool-capabilities-pure.js').CapabilityFilters} */
let capFilters = { ...DEFAULT_CAP_FILTERS };

function rowConsequence(r, activeTools) {
  const anyMissing = activeTools.some((t) => r.answers.get(t) === 'unsupported');
  return meaning(r, anyMissing ? 'no' : 'yes');
}

function desktopMatrix(rows, activeTools, lit) {
  const groups = /** @type {Array<{subject: string, items: CompareRow[]}>} */ (/** @type {unknown} */ (bySubject(rows)));
  const bodyRows = [];
  for (const g of groups) {
    bodyRows.push(h('tr', { class: 'tc-subject-row' },
      h('th', { colspan: String(activeTools.length + 1), scope: 'colgroup', text: tp(`machines.subject_${g.subject}`) })));
    for (const r of g.items) {
      const desc = rowConsequence(r, activeTools);
      bodyRows.push(h('tr', { class: `tc-cap-row${r.hasMissing ? ' has-missing' : ''}` },
        h('th', { class: 'tc-cap-head', scope: 'row' },
          h('span', { class: 'tc-cap-name', text: nameOf(r) }),
          desc ? h('span', { class: 'tc-cap-desc', text: desc }) : null),
        activeTools.map((t) => h('td', { class: `tc-cap-cell${lit === t ? ' lit' : ''}`, dataset: { tool: t } },
          statusBadge(r.answers.get(t), r.details.get(t))))));
    }
  }
  return h('div', { class: 'tc-table-scroll' },
    h('table', { class: 'tc-table', 'aria-label': tp('machines.tools_and_capabilities') },
      h('thead', null, h('tr', null,
        h('th', { class: 'tc-col-cap', scope: 'col', text: tp('machines.cap_col_capability') }),
        activeTools.map((t) => h('th', { class: `tc-col-tool${lit === t ? ' lit' : ''}`, scope: 'col', dataset: { tool: t } },
          h('a', { class: 'tc-tool-link', href: toolPath(t), dataset: { key: `sheet|${t}` }, text: toolName(t) }))))),
      h('tbody', null, bodyRows)));
}

function mobileCards(rows, activeTools) {
  const groups = /** @type {Array<{subject: string, items: CompareRow[]}>} */ (/** @type {unknown} */ (bySubject(rows)));
  return h('div', { class: 'tc-cards' }, groups.map((g) => h('div', { class: 'tc-card-group' },
    h('h3', { class: 'tc-card-subject', text: tp(`machines.subject_${g.subject}`) }),
    g.items.map((r) => {
      const desc = rowConsequence(r, activeTools);
      return h('article', { class: `tc-card${r.hasMissing ? ' has-missing' : ''}` },
        h('div', { class: 'tc-card-head' },
          h('strong', { text: nameOf(r) }),
          desc ? h('p', { class: 'tc-cap-desc', text: desc }) : null),
        h('div', { class: 'tc-card-tools' }, activeTools.map((t) => h('div', { class: 'tc-card-tool' },
          h('a', { class: 'tc-tool-link', href: toolPath(t), dataset: { key: `sheet|${t}` }, text: toolName(t) }),
          statusBadge(r.answers.get(t), r.details.get(t))))));
    }))));
}

function legendBar() {
  const items = [
    ['yes', tp('machines.cap_status_yes'), tp('machines.legend_yes')],
    ['unsupported', tp('machines.cap_status_unsupported'), tp('machines.legend_no')],
    ['unavailable', tp('machines.cap_status_unavailable'), tp('machines.cap_legend_unavailable')],
    ['na', '—', tp('machines.cap_legend_na')],
    ['unseen', tp('machines.cap_status_unseen'), tp('machines.legend_unseen')],
  ];
  return h('div', { class: 'tc-legend' }, items.map(([cls, badge, text]) => h('span', { class: 'tc-legend-item' },
    h('span', { class: `tc-badge ${cls}`, 'aria-hidden': 'true', text: badge }),
    h('span', { text }))));
}

function installMatrixFold(m, { toolCell, message }) {
  if (!m.columns.length || !m.tools.length) return null;
  const summaryText = tp('machines.cap_install_summary', {
    machines: tn('machines.summary_machines', m.columns.length),
    tools: tn('machines.count_tools', m.tools.length),
  });
  return h('details', { class: 'tc-install-fold', dataset: { key: 'cap-install-matrix' } },
    h('summary', { class: 'tc-install-summary', text: summaryText }),
    h('div', { class: 'tc-table-scroll' },
      h('table', { class: 'tc-install-table' },
        h('thead', null, h('tr', null,
          h('th', { scope: 'col', text: tp('machines.col_machine') }),
          m.tools.map((r) => h('th', { scope: 'col' },
            h('a', { class: 'tc-tool-link', href: toolPath(r.tool), text: toolName(r.tool) }))))),
        h('tbody', null, m.columns.map((c) => {
          const msg = message();
          return [
            h('tr', null,
              h('th', { class: 'tc-inst-machine', scope: 'row' },
                h('span', { class: `ml-dot ${c.health}`, 'aria-hidden': 'true' }),
                h('span', { text: c.name })),
              m.tools.map((r) => h('td', { class: 'tc-inst-cell' }, toolCell(c, r, msg)))),
            h('tr', { class: 'tc-inst-msg-row' }, h('td', { colspan: String(m.tools.length + 1) }, msg)),
          ];
        })))));
}

/**
 * Filterable Tools & capabilities view (/machines/tools).
 */
export function toolComparison(m, options) {
  const { phone, lit, redraw } = options;
  const machineIds = m.columns.map((c) => c.id);
  const preMachine = capFilters.machineId !== 'all' && machineIds.some((id) => String(id) === String(capFilters.machineId))
    ? capFilters.machineId : 'all';
  const scopedMachines = machinesForCapFilter(m.columns, preMachine);
  const scopedTools = toolsForCapFilter(m.tools, preMachine);
  const baseRows = compareRows(scopedTools, scopedMachines);
  const subjects = availableSubjects(baseRows);
  capFilters = reconcileCapFilters(capFilters, { machineIds, tools: scopedTools, subjects });

  const counts = toolLackCounts(baseRows, scopedTools);
  const resultsBox = h('div', { class: 'tc-results' });

  const updateFilter = (patch) => {
    capFilters = { ...capFilters, ...patch };
    redraw();
  };
  const resetFilters = () => {
    capFilters = { ...DEFAULT_CAP_FILTERS };
    redraw();
  };

  const drawResults = () => {
    const { rows, activeTools, hasActiveFilters } = filterCapabilityRows(baseRows, capFilters, {
      tools: scopedTools,
      nameOf,
      detailOf: (r) => [meaning(r, 'yes'), meaning(r, 'no')].filter(Boolean).join(' '),
    });
    if (!rows.length) {
      resultsBox.replaceChildren(h('div', { class: 'tc-empty' },
        h('p', { text: tp(capFilters.onlyMissing ? 'machines.cap_empty_missing' : 'machines.cap_empty_filtered') }),
        hasActiveFilters ? h('button', { class: 'btn small', type: 'button', dataset: { key: 'cap-reset' },
          text: tp('machines.cap_reset_filters'), onclick: resetFilters }) : null));
      return;
    }
    resultsBox.replaceChildren(phone ? mobileCards(rows, activeTools) : desktopMatrix(rows, activeTools, lit));
  };

  const machineSelect = h('select', {
    class: 'tc-select',
    'aria-label': tp('machines.cap_machine_filter_aria'),
    dataset: { key: 'cap-machine' },
  },
  h('option', { value: 'all', selected: capFilters.machineId === 'all',
    text: tp('machines.cap_all_machines', { n: m.columns.length }) }),
  m.columns.map((c) => h('option', {
    value: String(c.id),
    selected: String(capFilters.machineId) === String(c.id),
    text: c.name,
  })));
  machineSelect.addEventListener('change', () => updateFilter({ machineId: machineSelect.value }));

  const search = h('input', {
    type: 'search',
    class: 'mb-filter tc-search',
    value: capFilters.query,
    placeholder: tp('machines.cap_search_placeholder'),
    'aria-label': tp('machines.cap_search_placeholder'),
    autocomplete: 'off',
    spellcheck: 'false',
    dataset: { key: 'filter|capabilities', pollFree: '' },
  });
  search.addEventListener('input', () => {
    capFilters = { ...capFilters, query: search.value };
    drawResults();
  });

  const missingBtn = h('button', {
    class: `ml-pill tc-missing-toggle${capFilters.onlyMissing ? ' on' : ''}`,
    type: 'button',
    'aria-pressed': String(capFilters.onlyMissing),
    dataset: { key: 'cap-only-missing' },
    text: tp('machines.cap_missing_only'),
    onclick: () => updateFilter({ onlyMissing: !capFilters.onlyMissing }),
  });

  const subjectPills = h('div', { class: 'ml-pills tc-subject-pills', role: 'group', 'aria-label': tp('machines.cap_subjects_aria') },
    h('button', {
      class: `ml-pill${capFilters.subject === 'all' ? ' on' : ''}`,
      type: 'button',
      'aria-pressed': String(capFilters.subject === 'all'),
      dataset: { key: 'cap-subject|all' },
      text: tp('machines.cap_all_subjects'),
      onclick: () => updateFilter({ subject: 'all' }),
    }),
    subjects.map((s) => h('button', {
      class: `ml-pill${capFilters.subject === s ? ' on' : ''}`,
      type: 'button',
      'aria-pressed': String(capFilters.subject === s),
      dataset: { key: `cap-subject|${s}` },
      text: tp(`machines.subject_${s}`),
      onclick: () => updateFilter({ subject: s }),
    })));

  const toolPills = h('div', { class: 'ml-pills tc-tool-pills', role: 'group', 'aria-label': tp('machines.cap_tools_aria') },
    h('button', {
      class: `ml-pill${capFilters.tool === 'all' ? ' on' : ''}`,
      type: 'button',
      'aria-pressed': String(capFilters.tool === 'all'),
      dataset: { key: 'cap-tool|all' },
      text: tp('machines.cap_all_tools'),
      onclick: () => updateFilter({ tool: 'all' }),
    }),
    counts.map((entry) => {
      const on = capFilters.tool === entry.tool;
      return h('button', {
        class: `ml-pill tc-tool-pill${on ? ' on' : ''}`,
        type: 'button',
        'aria-pressed': String(on),
        dataset: { key: `cap-tool|${entry.tool}` },
        onclick: () => updateFilter({ tool: on ? 'all' : entry.tool }),
      },
      h('span', { text: toolName(entry.tool) }),
      entry.missing > 0
        ? h('span', { class: 'tc-pill-count missing', text: tn('machines.cap_lacks', entry.missing) })
        : h('span', { class: 'tc-pill-count ok', text: tp('machines.cap_complete') }));
    }));

  drawResults();

  return h('div', { class: `tc-page${phone ? ' phone' : ''}` },
    h('header', { class: 'tc-header' },
      backLink(),
      h('h1', { tabindex: '-1', dataset: { key: 'tools-title' }, text: tp('machines.tools_and_capabilities') }),
      h('p', { class: 'tc-subtitle', text: tp('machines.cap_subtitle') })),
    h('div', { class: 'tc-filters' },
      h('div', { class: 'tc-filter-row' }, missingBtn, machineSelect, search),
      subjectPills,
      toolPills),
    resultsBox,
    legendBar(),
    installMatrixFold(m, options));
}
