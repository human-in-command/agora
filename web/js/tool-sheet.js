/*
 * Agora v2 — the user's interface, tool-sheet.js:
 * the two views of the tools in the Machines screen. The sheet of a tool
 * (/machines/tools/<tool>): what it cannot do first, its machines with their switch, what it
 * can do by subject; the other tools on the side. The comparison (/machines/tools): every
 * tool against every ability, a list by ability on a phone.
 *
 * What they say is computed in tool-sheet-pure.js; machines.js reads the data, draws the
 * cells that act (disc, switch) and rereads the view. `m`: what that screen draws.
 *
 * Native ES module, no build tool.
 */

import { h, sessionState, svgIcon, toolName } from './core.js';
import { tn, tp } from './i18n-pure.js';
import { machineSphere } from './machine-sphere.js';
import { nonNativeProvider, sessionTool } from './machines-board-pure.js';
import { filterItems } from './machines-view-pure.js';
import { deprecatedMark } from './machines-pure.js';
import { OUTILS, providerName } from './outils.js';
import { hasToolIcon, toolIcon } from './tool-icons.js';
import { bySubject, compareRows, knowHow, shortVersion, TOOLS_PATH, toolPath, verdict } from './tool-sheet-pure.js';

// -- the drawings
// ---------------------------------------------------------------------------------

const DRAWINGS = {
  launch: ['M8 5l11 7-11 7z'],
  close: ['M12 4v8', 'M7 7a7 7 0 1 0 10 0'],
  find: ['M11 4a7 7 0 1 1 0 14 7 7 0 0 1 0-14', 'M16 16l5 5'],
  wake: ['M6 16v-5a6 6 0 0 1 12 0v5l2 2H4z', 'M10 21h4'],
  permission: ['M12 3l7 3v6c0 4.5-3 7.5-7 9-4-1.5-7-4.5-7-9V6z', 'M9 12l2 2 4-4'],
  effort: ['M4 18a8 8 0 1 1 16 0', 'M12 18l4-6'],
  compact: ['M12 3v6', 'M9 6l3 3 3-3', 'M12 21v-6', 'M9 18l3-3 3 3', 'M4 12h16'],
  state: ['M3 12h4l3-7 4 14 3-7h4'],
  memory: ['M12 4l8 4-8 4-8-4z', 'M4 12l8 4 8-4', 'M4 16l8 4 8-4'],
  model: ['M7 7h10v10H7z', 'M10 3v4M14 3v4M10 17v4M14 17v4M3 10h4M3 14h4M17 10h4M17 14h4'],
  usage: ['M5 20v-9', 'M12 20V5', 'M19 20v-6'],
  quota: ['M3 8h15v8H3z', 'M21 11v2', 'M6 11v2M9 11v2M12 11v2'],
  models: ['M4 6h2M4 12h2M4 18h2', 'M9 6h11M9 12h11M9 18h11'],
  // an ability that has no drawing yet
  other: ['M12 4l2.2 5.8L20 12l-5.8 2.2L12 20l-2.2-5.8L4 12l5.8-2.2z'],
  compare: ['M4 5h6v14H4z', 'M14 5h6v14h-6z'],
  check: ['m5 12.5 4.5 4.5L19 7.5'],
  cross: ['M6 6l12 12M18 6 6 18'],
};

const draw = (kind, strokeWidth = 1.7) => svgIcon(DRAWINGS[kind] || DRAWINGS.other,
  { viewBox: '0 0 24 24', className: 'ts-ic', strokeWidth });

/** The mark of a tool in its tile; its initial, until it has one. */
const tile = (tool, cssClass = '') => h('span', { class: `ts-tile ${cssClass}`.trim(), 'aria-hidden': 'true' },
  hasToolIcon(tool) ? toolIcon(tool) : h('b', { text: toolName(tool).charAt(0).toUpperCase() }));

/** A text whose words between stars are bold. */
const rich = (text) => text.split('*').map((x, i) => (i % 2 ? h('b', { text: x }) : x));

// -- the words
// ---------------------------------------------------------------------------------

const nameOf = (k) => k.name || tp(`machines.know_${k.id}`);
// What it changes for the user; nothing for an ability that has no words yet.
const meaning = (k, answer) => (k.name ? null : tp(`machines.know_${k.id}_${answer}`));

/** "three"; the figures past the words. */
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

/** The way to the comparison. */
export function compareLink() {
  return h('a', { class: 'btn small ts-compare', href: TOOLS_PATH, dataset: { key: 'tools-compare' } }, draw('compare', 2), tp('machines.compare'));
}

// -- the sheet of a tool
// ---------------------------------------------------------------------------------

// From this many tools, the side list has a filter.
const FILTER_FROM = 13;
let query = '';

/** The other tools, one click away. */
function rail(tool, m) {
  const list = h('nav', { class: 'ts-rail-list', 'aria-label': tp('machines.tools') });
  const line = (r) => {
    const used = [...r.cells.values()].some((x) => x.state === 'on');
    const on = r.tool === tool;
    return h('a', { class: `ts-other${on ? ' on' : ''}${used ? '' : ' unused'}`, href: toolPath(r.tool), title: toolName(r.tool),
      'aria-current': on ? 'page' : null, dataset: { key: `sheet|${r.tool}` } }, tile(r.tool), h('span', { text: toolName(r.tool) }));
  };
  const filtered = m.tools.length >= FILTER_FROM;
  if (!filtered) query = '';
  const fill = () => list.replaceChildren(...filterItems(m.tools, query, (r) => [toolName(r.tool), r.tool]).map(line));
  const field = filtered ? h('input', { type: 'search', class: 'mb-filter', value: query, placeholder: tp('machines.search_tool'),
    'aria-label': tp('machines.search_tool'), autocomplete: 'off', spellcheck: 'false', dataset: { key: 'filter|tools', pollFree: '' } }) : null;
  if (field) field.addEventListener('input', () => { query = field.value; fill(); });
  fill();
  return h('div', { class: 'ts-rail' }, h('div', { class: 'ts-rail-top' }, backLink(), compareLink()), field, list);
}

/** The tool on a machine: how it is there, and its switch. */
function place(c, row, tool, msg, toolSwitch, accountsById) {
  const cell = row && row.cells.get(c.id);
  const there = !!cell;
  const sessions = there && c.host ? c.host.sessions.filter((s) => sessionTool(s) === tool) : [];
  const said = !there ? tp('machines.not_installed') : cell.state === 'off' ? tp('machines.ignored')
    : cell.state === 'new' ? tp('machines.inv_to_confirm') : cell.version ? shortVersion(cell.version) : tp('machines.used');
  const provider = cell && cell.account != null && accountsById ? (accountsById.get(cell.account) || {}).provider : null;
  const pair = nonNativeProvider(tool, provider, (t) => (OUTILS[t] || {}).fournisseur || null);
  return h('div', { class: `ts-place${there ? '' : ' none'}` },
    machineSphere(c.id, there || c.health !== 'live' ? c.health : 'away', sessions, (s) => sessionState(s) === 'occupee'),
    h('span', { class: 'mb-machine', text: c.name }),
    h('small', { title: (cell && cell.version) || null, text: said }),
    pair ? h('small', { text: providerName(pair) }) : null,
    c.owner ? h('small', { text: tp('machines.owned_by', { owner: c.owner }) }) : null,
    there ? toolSwitch(c, row, msg) : null);
}

// From this many machines, those without the tool are said in one line.
const MANY_PLACES = 5;

function places(tool, row, m, toolSwitch, msg) {
  const many = m.columns.length >= MANY_PLACES;
  const shown = many ? m.columns.filter((c) => row && row.cells.has(c.id)) : m.columns;
  const rest = m.columns.filter((c) => !shown.includes(c));
  return h('div', { class: `ts-places${many ? ' many' : ''}` }, shown.map((c) => place(c, row, tool, msg, toolSwitch, m.accountsById)),
    rest.length ? h('p', { class: 'ts-absent', text: tp('machines.not_installed_on', { machines: rest.map((c) => c.name).join(', ') }) }) : null);
}

const except = (k) => (k.except.length ? h('small', { text: ` ${tp('machines.know_except', { machines: k.except.join(', ') })}` }) : null);

function section(title, ...content) {
  return h('section', { class: 'ts-part' }, h('h2', { text: title }), content);
}

// Past this many lacks, their names alone.
const MANY_LACKS = 8;

function lacks(know) {
  const list = know.filter((k) => k.answer === 'no');
  if (!list.length) return null;
  const brief = list.length > MANY_LACKS;
  return section(tp('machines.cannot'), h('div', { class: `ts-lacks${brief ? ' brief' : ''}` }, list.map((k) => h('div', { class: 'ts-lack',
    title: brief ? meaning(k, 'no') : null },
  h('span', { class: 'ts-lack-ic', 'aria-hidden': 'true' }, draw(k.id), h('i', null, draw('cross', 3.4))),
  h('div', null, h('b', null, nameOf(k), except(k)), brief || k.name ? null : h('span', { text: meaning(k, 'no') }))))));
}

function skills(know) {
  const groups = bySubject(know, 'yes');
  if (!groups.length) return null;
  return section(tp('machines.can'), h('div', { class: 'ts-skills' }, groups.map((g) => h('div', { class: 'ts-subject' },
    h('h3', { text: tp(`machines.subject_${g.subject}`) }),
    g.items.map((k) => h('div', { class: 'ts-skill' }, draw(k.id),
      h('div', null, h('b', null, nameOf(k), except(k)), k.name ? null : h('span', { text: meaning(k, 'yes') }))))))));
}

function unseen(know) {
  const list = know.filter((k) => k.answer === 'unseen');
  if (!list.length) return null;
  return section(tp('machines.unseen'), h('p', { class: 'ts-hint', text: tp('machines.unseen_hint') }),
    h('div', { class: 'ts-unseen' }, list.map((k) => h('div', null, draw(k.id), h('span', { text: nameOf(k) })))));
}

/**
 * The sheet of `tool`. `phone`: one column, the machines under what it cannot do.
 * `toolSwitch(column, row, msg)`: the switch of the tool on a machine; `msg`: where it speaks.
 */
export function toolSheet(tool, m, { phone, toolSwitch, msg }) {
  const row = m.tools.find((r) => r.tool === tool) || null;
  const know = knowHow(tool, m.machines);
  const title = h('div', { class: 'ts-name' },
    h('h1', { tabindex: '-1', dataset: { key: 'tools-title' } }, toolName(tool), row && row.deprecated ? h('small', { text: ` ${deprecatedMark()}` }) : null),
    h('p', { class: 'ts-verdict' }, row ? verdictText(verdict(know)) : tp('machines.tool_nowhere')));
  const where = row ? places(tool, row, m, toolSwitch, msg) : null;
  const parts = row ? [skills(know), unseen(know)] : [];
  return h('div', { class: `ts${phone ? ' phone' : ''}` }, rail(tool, m),
    h('div', { class: 'ts-sheet' }, phone
      ? [title, row ? lacks(know) : null, where ? section(tp('machines.its_machines'), where, msg) : null, ...parts]
      : [h('div', { class: `ts-hero${m.columns.length >= MANY_PLACES ? ' wide' : ''}` }, tile(tool, 'big'), title, where), msg,
        row ? lacks(know) : null, ...parts]));
}

/** On a phone, brings the tool shown into the strip. */
export function placeToolStrip(el) {
  const list = el.querySelector('.ts.phone .ts-rail-list');
  const on = list && list.querySelector('.on');
  if (on) list.scrollLeft = on.offsetLeft + on.offsetWidth / 2 - list.clientWidth / 2;
}

// -- the comparison
// ---------------------------------------------------------------------------------

// From this many tools, narrow columns and upright names.
const DENSE_FROM = 13;
let onlyDiffering = false;

const ANSWER = { yes: 'machines.yes_word', no: 'machines.no_word', unseen: 'machines.know_unseen' };

function mark(answer, label = null) {
  return h('span', { class: `ts-mark ${answer}`, role: label ? 'img' : null, 'aria-label': label, 'aria-hidden': label ? null : 'true', title: label },
    answer === 'yes' ? draw('check', 3) : null);
}

function choiceOfRows(redraw) {
  const b = (value, key) => h('button', { class: onlyDiffering === value ? 'on' : null, type: 'button', 'aria-pressed': String(onlyDiffering === value),
    text: tp(key), dataset: { key: `compare|${value}` }, onclick: () => { onlyDiffering = value; redraw(); } });
  return h('div', { class: 'ts-choice', role: 'group', 'aria-label': tp('machines.compare') },
    b(false, 'machines.compare_all'), b(true, 'machines.compare_differ'));
}

const subjects = (rows) => bySubject(rows.filter((r) => !onlyDiffering || r.differs));

/** Every tool against every ability. `lit`: the tool in light until the pointer picks another. */
function matrix(m, rows, { lit, toolCell, message, redraw }) {
  const tools = m.tools.map((r) => r.tool);
  const line = (label, cells, cssClass, missing = []) => h('div', { class: `tm-row ${cssClass}`.trim(), role: 'row', dataset: { missing: missing.join(' ') } }, label, cells);
  const heading = (text) => h('div', { class: 'tm-row tm-subject', role: 'row' }, h('div', { class: 'tm-label', role: 'rowheader', text }));
  const cell = (tool, content) => h('div', { class: 'tm-cell', role: 'cell', dataset: { tool } }, content);
  const machineLine = (c) => {
    const msg = message();
    return [line(h('div', { class: 'tm-label', role: 'rowheader' }, machineSphere(c.id, c.health, c.host ? c.host.sessions : [], (s) => sessionState(s) === 'occupee'),
      h('span', { class: 'mb-machine', text: c.name })), m.tools.map((r) => cell(r.tool, toolCell(c, r, msg))), 'tm-machine'), msg];
  };
  const abilityLine = (r) => {
    const no = tools.filter((t) => r.answers.get(t) === 'no');
    return line(h('div', { class: 'tm-label', role: 'rowheader' }, draw(r.id),
      h('span', null, nameOf(r), meaning(r, 'no') ? h('small', { text: meaning(r, 'no') }) : null)),
    tools.map((t) => cell(t, mark(r.answers.get(t), `${toolName(t)} · ${nameOf(r)} · ${tp(ANSWER[r.answers.get(t)])}`))), 'tm-ability', no);
  };
  const el = h('div', { class: `tm${tools.length >= DENSE_FROM ? ' dense' : ''}`, style: `--tools:${tools.length}` },
    h('div', { class: 'tm-grid', role: 'table', 'aria-label': tp('machines.tools') },
      h('div', { class: 'tm-bands', 'aria-hidden': 'true' }, h('i'), tools.map((t) => h('b', { dataset: { tool: t } }))),
      line(h('div', { class: 'tm-label', role: 'columnheader' }, backLink(), h('h1', { tabindex: '-1', dataset: { key: 'tools-title' }, text: tp('machines.tools') }), choiceOfRows(redraw)),
        tools.map((t) => h('div', { class: 'tm-cell', role: 'columnheader', dataset: { tool: t } },
          h('a', { class: 'tm-tool', href: toolPath(t), dataset: { key: `sheet|${t}` } }, tile(t), h('span', { text: toolName(t) })))), 'tm-head'),
      heading(tp('machines.its_machines')), m.columns.map(machineLine),
      subjects(rows).map((g) => [heading(tp(`machines.subject_${g.subject}`)), g.items.map(abilityLine)])),
    legend());
  const light = (tool) => {
    for (const x of el.querySelectorAll('[data-tool]')) x.classList.toggle('lit', x.dataset.tool === tool);
    for (const x of el.querySelectorAll('[data-missing]')) x.classList.toggle('missing', !!tool && x.dataset.missing.split(' ').includes(tool));
  };
  const under = (ev) => { const x = ev.target.closest('[data-tool]'); if (x) light(x.dataset.tool); };
  el.addEventListener('pointerover', under);
  el.addEventListener('focusin', under);
  el.addEventListener('pointerleave', () => light(lit));
  light(lit);
  return el;
}

const legend = () => h('div', { class: 'tm-legend', 'aria-hidden': 'true' },
  ['yes', 'no', 'unseen'].map((a) => h('span', null, mark(a), tp(`machines.legend_${a}`))));

/** The same on a phone: ability by ability, the tools lit that can. */
function compareList(m, rows, { redraw }) {
  const tools = m.tools.map((r) => r.tool);
  const strip = (r) => {
    const names = (a) => tools.filter((t) => r.answers.get(t) === a).map(toolName).join(', ');
    const said = ['yes', 'no', 'unseen'].filter(names).map((a) => `${tp(ANSWER[a])} : ${names(a)}`).join(' · ');
    return h('div', { class: 'tc-strip', role: 'img', 'aria-label': said }, tools.map((t) => tile(t, r.answers.get(t))));
  };
  return h('div', { class: 'tc' }, backLink(), h('h1', { tabindex: '-1', dataset: { key: 'tools-title' }, text: tp('machines.tools') }), choiceOfRows(redraw),
    subjects(rows).map((g) => [h('h3', { text: tp(`machines.subject_${g.subject}`) }),
      g.items.map((r) => h('div', { class: 'tc-line' }, h('div', null, h('span', { text: nameOf(r) }),
        h('small', { text: tp('machines.n_of', { n: [...r.answers.values()].filter((a) => a === 'yes').length, total: tools.length }) })), strip(r)))]),
    legend());
}

/** The comparison of the tools. `redraw()`: draws the screen again. */
export function toolComparison(m, options) {
  const rows = compareRows(m.tools.map((r) => r.tool), m.machines);
  return options.phone ? compareList(m, rows, options) : matrix(m, rows, options);
}
