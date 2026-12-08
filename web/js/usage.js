/*
 * Agora v2 — the user's interface, usage.js:
 * the "Consumption" screen (a separate menu, between Network and Sessions, instead of a
 * toggle of the Sessions view): who burned what over the window (24 h or 7 days): open
 * sessions first (the user looks at those), rings by repository, thread, model and spawner,
 * filters, and the name of each thread leading to that thread. The pure part lives in
 * usage-pure.js; the route is `GET /api/v3/ui/usage?window=24h|7d`, read only.
 * The ⋯ menu of a row is that of the Sessions view (session-actions.js); its confirmation
 * strip sits at the bottom of the screen.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tn, tp } from './i18n-pure.js';
import { formatInteger } from './formats-pure.js';
import { $, ago, api, afterAction, modelBadge, clear, errorBox, h, modelLabel, doSessionName } from './core.js';
import { threadAAddStrip, handoffNoteStrip, handoffStrip, renameStrip, terminateStrip, menuButton,
  sessionItems, readSessions, forgetSessions, openThreadWith } from './session-actions.js';
import { SLOT_COLORS } from './tints-pure.js';
import { USAGE_WINDOWS, USAGE_NOTE, pieArcs, priceSummary, modelSlot, filterUsage, fmtUsage, fmtUsd, modelEffort,
  fmtPart, baseModel, cachedShares, pieShares, apiPrice, priceByRepo,
  regroupModels, usageUnderContext, pruneUsageFilters } from './usage-pure.js';
import { contextLabels, contextMode } from './context-filter-pure.js';
import { currentContextFilter } from './context-filter.js';
import { DATE_PRICES } from './api-prices.js';
import { t as tr } from './i18n.js';

const WINDOW_STORE = 'agora.conso.fenetre';   // the window, per browser
function readStore(key) { try { return localStorage.getItem(key); } catch (e) { return null; } }
function writeStore(key, v) {
  try { localStorage.setItem(key, v); } catch (e) { /* storage refused: in memory */ }
}

let usage = null;               // the last read {window, totals, sessions, …}
// A browser may still hold the former spelling of the 7-day window.
const storedWindow = readStore(WINDOW_STORE) === '7j' ? '7d' : readStore(WINDOW_STORE);
let window = USAGE_WINDOWS.some(([id]) => id === storedWindow) ? storedWindow : '24h';
let filters = { depot: null, modele: null, ouvertes: true };
let stripEl = null;             // the strip of an open action (kept from one reread to the
                                // next)

function view() { return $('#view-consommation'); }

/**
 * Loads the current window; a missed read keeps the display as it is (the pattern of the
 * plans: nothing erases what has already been read). The 20 s heartbeat does not redraw
 * under an open strip.
 */
export async function loadUsage(full, opts) {
  const el = view();
  if (!el) return;
  if (!full && stripEl) return;
  try {
    usage = await api('GET', `/api/v3/ui/usage?window=${window}`, undefined, opts);
  } catch (e) {
    if (e && e.status === 401) return;
    if (!usage) { clear(el).appendChild(errorBox(e)); return; }
  }
  render();
}

afterAction('consommation', () => { forgetSessions(); loadUsage(true); });
globalThis.addEventListener('agora:theme', () => { if (usage && view()?.classList.contains('on')) render(); });
globalThis.addEventListener('agora:context-filter', () => { if (usage && view()) render(); });

/** Reads a repository tone from the active palette's `--scene-depot-*` tokens, with SLOT_COLORS fallback. */
function slotTone(index) {
  const i = Math.abs(index) % SLOT_COLORS.length;
  const styles = typeof getComputedStyle === 'function' ? getComputedStyle(document.documentElement) : null;
  const token = styles ? styles.getPropertyValue(`--scene-depot-${i}`).trim() : '';
  return token || SLOT_COLORS[i];
}

// -- the small parts
// -------------------------------------------------------------------------

function chips(list, isActive, choose, label) {
  return h('div', { class: 'co-seg', role: 'group', 'aria-label': label },
    list.map(([id, lib]) => h('button', { class: 'chip' + (id === isActive ? ' on' : ''), type: 'button',
      'aria-pressed': id === isActive ? 'true' : 'false', text: lib, onclick: () => choose(id) })));
}

function group(k, ...children) {
  return h('div', { class: 'co-fgr' }, h('span', { class: 'co-k', text: k }), ...children);
}

function figure(v, txt, cls, title) {
  return h('div', { class: 'co-ch' + (cls ? ' ' + cls : ''), title: title || null },
    h('b', { text: String(v) }), h('span', { text: txt }));
}

/** A row of chips "all · a · b": one click chooses, a second one undoes. */
function doChips(label, list, current, choose, labelOf, titleOf) {
  return wide(group(label, h('div', { class: 'co-seg' },
    h('button', { class: 'chip' + (current ? '' : ' on'), type: 'button', 'aria-pressed': current ? 'false' : 'true',
      onclick: () => choose(null) }, tr('usage.all_chip')),
    list.map((x) => h('button', { class: 'chip' + (current === x.name ? ' on' : ''), type: 'button',
      'aria-pressed': current === x.name ? 'true' : 'false', title: titleOf(x),
      onclick: () => choose(current === x.name ? null : x.name) },
    labelOf(x), h('span', { class: 'co-n', text: String(x.sessions) }))))));
}

/** A group of chips on its own line (long lists: repository, model). */
function wide(el) { el.classList.add('large'); return el; }

// -- the screen
// ------------------------------------------------------------------------------

function render() {
  const el = view();
  if (!el) return;
  if (!usage) { clear(el).appendChild(h('div', { class: 'empty' }, tr('usage.loading'))); return; }
  // The Work / Personal filter: rows of the other side's projects are hidden, and the
  // figures and rings below are recomputed from the visible rows (`u`); `u.all` keeps the
  // window's real total, said in the line under the figures.
  const ctxFilter = currentContextFilter();
  const u = usageUnderContext(usage, ctxFilter);
  const t = u.totals;
  const models = regroupModels(u.models);
  filters = pruneUsageFilters(filters, u, models);
  const lines = filterUsage(u.sessions, filters);
  const maxJ = Math.max(1, ...(lines.length ? lines.map((s) => s.tokens) : [1]));
  const whoseClaude = (t.engines || {}).claude ? tp('usage.incl_claude', { v: fmtUsage(t.engines.claude) }) : null;
  // Cache reads apart, and the API price equivalent (the visible rows, not the table chips)
  const pc = cachedShares(t);
  const summary = priceSummary(u.sessions);
  const byRepo = priceByRepo(u.sessions);

  const locWindows = USAGE_WINDOWS.map(([id, lib]) => [id, tr('usage.win_' + id) || lib]);
  const title = h('div', { class: 'co-title' },
    h('div', { class: 'co-titre-t' },
      h('h1', { text: tr('usage.title') }),
      h('p', { text: window === '24h' ? tr('usage.sub_24h') : tr('usage.sub_7j') })),
    group(tr('usage.window'), chips(locWindows, window, (f) => {
      window = f; writeStore(WINDOW_STORE, f); usage = null; loadUsage(true);
    }, tr('usage.window'))));

  const withoutPrice = summary.sansPrix.jetons
    ? `${fmtUsage(summary.sansPrix.jetons)} ${summary.sansPrix.modeles.map(modelLabel).join(', ')}` : null;
  const figures = h('div', { class: 'co-figures' },
    h('div', { class: 'co-rang' },
      figure(t.sessions, t.sessions > 1 ? tr('usage.sessions_many') : tr('usage.sessions_one')),
      figure(t.open, t.open > 1 ? tr('usage.open_many') : tr('usage.open_one'), 'v'),
      figure(fmtUsage(pc.brut), tr('usage.total_tokens'), null, whoseClaude || null),
      figure(fmtUsage(pc.cacheLu), tr('usage.cache_read', { part: fmtPart(pc.brut ? pc.cacheLu / pc.brut : 0) }), 'cache'),
      figure(fmtUsage(pc.horsCache), tr('usage.non_cache')),
      figure(fmtUsage(pc.ecart), tr('usage.diff')),
      figure(formatInteger(t.requests), tr('usage.requests'))),
    h('div', { class: 'co-rang price' },
      figure(`≈ ${fmtUsd(summary.usd)}`, tr('usage.api_equiv'), 'usd'),
      figure(summary.moyenParM == null ? '—' : fmtUsd(summary.moyenParM), tr('usage.per_m')),
      withoutPrice ? figure('—', withoutPrice, 'sp') : null,
      h('span', { class: 'co-prices', text: tr('usage.rates_date', { date: DATE_PRICES }) })),
    u.filtered ? contextNote(u, summary.usd, pc.brut, contextLabels()[contextMode(ctxFilter)]) : null);

  const rings = h('div', { class: 'co-pies' },
    piePanel(tr('usage.by_repo'), u.repositories, t.tokens, null, (name) => {
      const b = byRepo.get(name);
      if (!b) return null;
      return b.jetonsPrices ? fmtUsd(b.usd) : '—';
    }),
    piePanel(tr('usage.by_thread'), u.threads, t.tokens),
    piePanel(tr('usage.by_model'), models.map((m) => ({ ...m, name: modelLabel(m.name), color: modelSlot(m.name) })), t.tokens),
    piePanel(tr('usage.by_launcher'), u.launchers, t.tokens));

  const bar = h('div', { class: 'co-tools' },
    h('div', { class: 'co-filters' },
      group(tr('usage.show'), chips([['ouvertes', tr('usage.show_open')], ['toutes', tr('usage.show_all')]],
        filters.ouvertes ? 'ouvertes' : 'toutes',
        (v) => { filters.ouvertes = v === 'ouvertes'; render(); }, tr('usage.show'))),
      doChips(tr('usage.repo'), (u.repositories || []).slice(0, 6), filters.depot, (v) => { filters.depot = v; render(); },
        (d) => d.name, (d) => `${tn('ss.n_sessions', d.sessions)} · ${fmtUsage(d.tokens)}`),
      doChips(tr('usage.model'), models.slice(0, 5), filters.modele, (v) => { filters.modele = v; render(); },
        (m) => modelLabel(m.name), (m) => `${tn('ss.n_sessions', m.sessions)} · ${fmtUsage(m.tokens)}`)));
  const filterN = `${lines.length} / ${(u.sessions || []).length} ${tr('usage.sessions_many')}`;

  const page = h('div', { class: 'co-page' },
    title, figures, rings,
    h('div', { class: 'co-note', text: tr('usage.note') }),
    bar,
    h('section', { class: 'panel co-table' },
      h('div', { class: 'panel-title' }, tr('nav.sessions'),
        h('span', { class: 'sub', role: 'status' }, filterN)),
      h('div', { class: 'panel-body co-body' },
        h('div', { class: 'co-header', role: 'row' },
          h('span', { text: tr('usage.col_session') }), h('span', { text: tr('usage.col_repo') }), h('span', { text: tr('usage.col_model') }),
          h('span', { text: tr('usage.col_launcher') }), h('span', { text: tr('usage.col_thread') }), h('span', { class: 'ta-r', text: tr('usage.col_tokens') }),
          h('span', { class: 'ta-r', text: tr('usage.col_api') }), h('span', { class: 'ta-r', text: tr('usage.col_req') }), h('span', { text: tr('usage.col_state') }), h('span')),
        lines.length ? null : h('div', { class: 'co-empty co-empty-table', text: filters.ouvertes && !filters.depot && !filters.modele
          ? tr('usage.empty_open') : tr('usage.empty_filtered') }),
        lines.slice(0, LIMIT).map((s) => line(s, maxJ)),
        lines.length > LIMIT
          ? h('div', { class: 'co-more', text: tp('usage.more_rows', { n: lines.length - LIMIT }) }) : null)),
    stripEl ? h('div', { class: 'co-dock' }, stripEl) : null);
  clear(el).appendChild(page);
}

/**
 * The line under the figures while the Work / Personal filter is on: what is shown against
 * the whole window ("Pro filter: ≈ $412 shown out of $980 in total"), so the real total
 * stays in sight and the filtered figure is never read as the bill.
 */
function contextNote(u, usdShown, tokensShown, mode) {
  return h('div', { class: 'co-ctx-note', role: 'status' },
    h('b', { text: tr('usage.ctx_note', { mode, shown: fmtUsd(usdShown), total: fmtUsd(u.all.usd) }) }),
    h('span', { text: tr('usage.ctx_note_detail', { n: t0(u.sessions.length), total: t0(u.all.sessions),
      tokens: fmtUsage(tokensShown), all_tokens: fmtUsage(u.all.tokens) }) }));
}
function t0(n) { return formatInteger(n || 0); }

/**
 * The number of rows in the table: the 7-day window serves hundreds. The screen stays
 * readable, filters bring back the rest.
 */
const LIMIT = 50;

/**
 * A table row: the session, its repository, model, spawner, thread (the name leads to the
 * thread), tokens, and the ⋯ menu of the Sessions view: end, hand off, open the thread.
 */
function line(s, maxJ) {
  const part = Math.max(2, Math.round(s.tokens / maxJ * 100));
  const color = slotTone(modelSlot(s.model));
  const name = s.role || s.agent || tp('ss.session_n', { id: s.id });
  const pc = cachedShares(s);
  const price = apiPrice(s);
  return h('div', { class: 'co-l' + (s.open ? '' : ' fermee'), role: 'row' },
    h('div', { class: 'co-who' },
      h('b', { class: 'co-name', title: name, text: name }),
      h('span', { class: 'co-sub', text: `${tp('usage.num', { id: s.id })}${s.agent ? ` · ${s.agent}` : ''}` })),
    h('span', { class: 'co-repo', title: s.repository, text: s.repository }),
    h('span', { class: 'co-model' }, modelBadge(baseModel(s.model), modelEffort(s.model), s.level) || h('span', { class: 'co-nc', text: '—' })),
    h('span', { class: 'co-lanceur', text: s.launcher || '—', title: s.launcher ? tp('usage.launched_by', { qui: s.launcher }) : tp('usage.external_launch') }),
    s.thread_subject
      ? h('a', { class: 'co-thread', href: `/threads/${s.thread_id}`, title: tp('usage.open_thread', { sujet: s.thread_subject }) }, s.thread_subject)
      : h('span', { class: 'co-thread nc', text: '—' }),
    h('span', { class: 'co-tokens', title: tp('usage.cache_tip', { lu: fmtUsage(pc.cacheLu), hors: fmtUsage(pc.horsCache) }) },
      h('span', { class: 'vbar co-vbar' }, h('i', { style: `width:${part}%;background:${color}` })),
      h('b', { text: fmtUsage(s.tokens) })),
    h('span', { class: 'co-price' + (price == null ? ' sp' : ''), title: price == null
      ? tp('usage.no_rate_for', { modele: s.model || tp('usage.this_model') }) : tp('usage.api_rate_tip', { date: DATE_PRICES }),
    text: price == null ? (pc.brut ? tr('usage.unpriced') : '—') : `≈ ${fmtUsd(price)}` }),
    h('span', { class: 'co-req', text: String(s.requests ?? 0) }),
    h('span', { class: 'co-state' }, s.open
      ? h('span', { class: 'co-open', text: tr('usage.state_open') })
      : h('span', { class: 'co-end', title: s.ended_at || null, text: tr('usage.state_ended', { ago: ago(s.ended_at) }) })),
    h('span', { class: 'co-c-menu' },
      menuButton(doSessionName({ role: s.role, repo: s.repository, agent_type: 'claude-code' }),
        () => actionsList({ id: s.id, ended_at: s.open ? null : (s.ended_at || ''), role: s.role }))));
}

// -- actions (the ⋯ menu of the Sessions view)
// -----------------------------------------------

function openStrip(el) {
  stripEl = el;
  render();
  el.focusGeste();
}

function closeStrip() {
  stripEl = null;
  render();
}

/** After an action that touches a session, the screen rereads itself. */
function reread() { forgetSessions(); loadUsage(true); }

/**
 * The "⋯" menu of a row: the common verbs, reread at opening time (the row can be 20 s old).
 */
async function actionsList(s0) {
  let s = s0;
  try { s = (await readSessions()).parId.get(s0.id) || s0; } catch (e) { s = s0; }
  return {
    titre: s.ended_at ? tp('ss.menu_ended', { nom: doSessionName(s) }) : tp('ss.menu_open', { nom: doSessionName(s) }),
    items: sessionItems(s, {
      ouvrirFil: () => openThreadWith(s, openStrip, { fermer: closeStrip }),
      ajouterAFil: () => openStrip(threadAAddStrip(s, { fermer: closeStrip, apres: reread })),
      relayer: () => openStrip(handoffStrip(s, { fermer: closeStrip, apres: reread })),
      passation: s.handoff ? () => openStrip(handoffNoteStrip(s, { fermer: closeStrip })) : null,
      renommer: s.code ? () => openStrip(renameStrip(s, { fermer: closeStrip, apres: reread })) : null,
      terminer: () => openStrip(terminateStrip([s], { fermer: closeStrip, apres: () => reread() })),
    }),
  };
}

// -- the rings
// -------------------------------------------------------------------------------
//
// One panel per grouping: the ring (SVG, the geometry comes from the pure part), the total
// in the center, the legend beside it: share, name, value.
const SVG_NS = 'http://www.w3.org/2000/svg';

function piePanel(title, groups, windowTotal, reason, priceOf) {
  const shares = pieShares(groups);
  const total = (groups || []).reduce((a, x) => a + (x.tokens || 0), 0);
  const arcs = pieArcs(shares);
  const ring = svgEl('svg', { viewBox: '0 0 42 42', class: 'co-ring', role: 'img',
    'aria-label': `${title} : ` + (shares.map((p) => `${p.nom} ${fmtPart(p.part)}`).join(', ') || tp('usage.nothing')) });
  arcs.forEach((a, i) => ring.appendChild(svgEl('path', {
    d: a.d, fill: 'none', 'stroke-width': 5.5, class: 'co-arc' + (shares[i].couleur == null ? ' neutre' : ''),
    stroke: partColor(shares[i]) })));
  return h('section', { class: 'panel co-cam' },
    h('div', { class: 'panel-title' }, title,
      // a ring that does not cover the whole window says so: "3,30 Md sur 11,62 Md"
      total < (windowTotal || 0) * 0.99
        ? h('span', { class: 'sub', title: reason || null }, `${fmtUsage(total)} / ${fmtUsage(windowTotal)}${reason ? ` · ${reason}` : ''}`)
        : h('span', { class: 'sub' }, fmtUsage(total) + (priceOf ? ' · API $' : ''))),
    h('div', { class: 'panel-body co-cam-body' },
      shares.length ? [
        h('span', { class: 'co-cam-ring' }, ring, h('span', { class: 'co-cam-total' }, h('b', { text: fmtUsage(total) }))),
        h('div', { class: 'co-captions' }, shares.map((p) => h('div', {
          class: 'co-caption' + (priceOf ? ' with-price' : ''),
          title: `${p.nom} : ${fmtUsage(p.valeur)} · ${fmtPart(p.part)}${priceOf && p.n != null ? tp('usage.api_price_part', { prix: priceOf(p.nom) }) : ''}` },
          h('i', { class: p.couleur == null ? 'neutre' : null, style: `background:${partColor(p)}` }),
          h('em', { text: p.nom }), h('b', { text: fmtUsage(p.valeur) }),
          priceOf ? h('span', { class: 'co-usd', text: p.n == null ? '' : (priceOf(p.nom) || '') }) : null,
          priceOf ? null : h('span', { class: 'co-part', text: fmtPart(p.part) }))))]
        : h('span', { class: 'co-empty', text: tr('usage.empty_ring') })));
}

/**
 * The color of a slice: that of the palette, or the grey of "others" (the CSS adapts it to
 * the theme: `.neutre`).
 */
function partColor(p) {
  if (p.couleur != null) return slotTone(p.couleur);
  const styles = typeof getComputedStyle === 'function' ? getComputedStyle(document.documentElement) : null;
  return (styles && styles.getPropertyValue('--muted').trim()) || '#8a90a8';
}

function svgEl(tag, attrs) {
  const e = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs || {})) e.setAttribute(k, String(v));
  return e;
}
