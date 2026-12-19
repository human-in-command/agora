/*
 * Odea v2 — the user's interface, subscriptions.js:
 * the "Subscriptions" screen: collapsible level matrix, grouped sections (Local / Free /
 * Paid / Manual-Suspended), uniform-height resting cards with real tool icons, closed-card
 * governance badges (ZDR / Supervised / retry cooldown / read health), primary gauge + 7-day
 * real consumption mini-sparkline, and progressive-disclosure side inspector drawer
 * (`subscriptions-drawer.js`). Pure view logic: `subscriptions-view-pure.js`.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, ago, api, clear, errorBox, h, parse, span, when } from './core.js';
import { stamp } from './state.js';
import { currentAppLanguage, tp } from './i18n-pure.js';
import { formatInteger } from './formats-pure.js';
import {
  accountArbitrationMode,
  orderSubscriptionAccounts,
  QUOTA_WINDOW_KEYS,
  stableSnapshot,
} from './account-quota-pure.js';
import { isLocalAccount, quotaUnmeasured, shownAccounts, subscriptionsSubtitle } from './machines-pure.js';
import { accountLiveUsage, compactTokens, isUnmeasuredConnected, quotaDisplay, scopeLabel } from './plan-metering.js';
import { handoffLines, launchLines } from './levels-panel-pure.js';
import {
  levelMatrix,
  mergeAccountDetails,
  subscriptionCardId,
  subscriptionShortName,
} from './subscription-models-pure.js';
import { missedTick } from './core-pure.js';
import { toolIcon } from './tool-icons.js';
import {
  SUBS_INACTIVE_OPEN_KEY,
  SUBS_MATRIX_OPEN_KEY,
  accountHealthBadges,
  accountIconKey,
  accountPlanSubtitle,
  accountPrimaryQuota,
  groupSubscriptionSections,
  mergeQuotaTelemetry,
  noMeterRestLine,
  readBoolPref,
  usageSparklineModel,
  writeBoolPref,
} from './subscriptions-view-pure.js';
import { localStatusBlock, renderAccountDrawer } from './subscriptions-drawer.js';

const SVG_NS = 'http://www.w3.org/2000/svg';
const WINDOW = QUOTA_WINDOW_KEYS;
const TILE_WINDOW = {
  '5h': 'machines.window_5h_cap', week: 'machines.week_cap', cycle: 'machines.cycle_cap',
  day: 'machines.window_day_cap', jour: 'machines.window_day_cap',
};

let lastSubsSnap = null;
let subsMounted = false;
let selectedAccountId = null;
let matrixOpen = readBoolPref(globalThis.localStorage, SUBS_MATRIX_OPEN_KEY, false);
let inactiveOpen = readBoolPref(globalThis.localStorage, SUBS_INACTIVE_OPEN_KEY, false);
let lastState = null;
let wiredEsc = false;

const cardName = (c, all) => subscriptionShortName(c, all);

function dueDate(iso) {
  const d = parse(iso);
  if (!d) return null;
  const s = (d.getTime() - Date.now()) / 1000;
  return s > 0 ? tp('machines.due_in', { duree: span(s) }) : tp('machines.past_reset', { ago: ago(iso) });
}

function sparklineSvg(paths, tone = 'default') {
  if (!paths) return null;
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 100 22');
  svg.setAttribute('class', `sp-spark-svg is-${tone}${paths.flat ? ' is-flat' : ''}`);
  svg.setAttribute('aria-hidden', 'true');
  if (paths.dArea) {
    const area = document.createElementNS(SVG_NS, 'path');
    area.setAttribute('d', paths.dArea);
    area.setAttribute('class', 'sp-spark-area');
    svg.appendChild(area);
  }
  const line = document.createElementNS(SVG_NS, 'path');
  line.setAttribute('d', paths.dLine);
  line.setAttribute('class', 'sp-spark-line');
  svg.appendChild(line);
  return svg;
}

function modeBadge(c) {
  const mode = accountArbitrationMode(c);
  const key = mode === 'suspended' ? 'abonnements.arb_suspended'
    : mode === 'manual' ? 'abonnements.arb_manual' : 'abonnements.arb_auto';
  return h('span', { class: `sp-mode-pill is-${mode}`, text: tp(key) });
}

function restingGaugeBlock(c, primaryInfo, live) {
  const local = isLocalAccount(c);
  const unmeasured = quotaUnmeasured(c);
  if (local) return localStatusBlock(c);
  // A provider whose rows all come from refusals has no meter (#910): never a guessed
  // percentage nor a window — the backoff while it runs, else "Available".
  const noMeter = noMeterRestLine(c);
  if (noMeter) {
    return h('div', { class: 'cp-unmeasured sp-card-unm', text: noMeter.text });
  }
  if (primaryInfo.primary) {
    const q = primaryInfo.primary;
    const d = quotaDisplay(q, { style: 'full' });
    const amount = q.unit === 'amount';
    const wKey = TILE_WINDOW[q.window] || WINDOW[q.window];
    const wName = wKey ? tp(wKey) : q.window;
    const scopeTxt = primaryInfo.primaryGroup && primaryInfo.primaryGroup.scope
      ? scopeLabel(primaryInfo.primaryGroup.scope) : '';
    const due = q.resets_at ? dueDate(q.resets_at) : null;
    const label = [scopeTxt, wName, due].filter(Boolean).join(' · ');
    return h('div', { class: `sp-card-gauge is-${primaryInfo.tier}` },
      h('div', { class: 'sp-cg-top' },
        h('span', { class: 'sp-cg-lbl', text: label }),
        h('b', { class: 'sp-cg-val', text: d.main })),
      amount ? null : h('div', { class: 'sp-cg-bar', 'aria-hidden': 'true' },
        h('i', { style: `width:${Math.max(0, Math.min(100, primaryInfo.pct ?? 0))}%` })));
  }
  if (unmeasured) {
    const u24 = live.usage24h;
    const has24 = !!(u24 && ((u24.tokens || 0) > 0 || (u24.requests || 0) > 0));
    if (has24) {
      return h('div', { class: 'sp-card-gauge is-activity' },
        h('div', { class: 'sp-cg-top' },
          h('span', { class: 'sp-cg-lbl', text: tp('abonnements.usage_24h_activity', { req: formatInteger(u24.requests || 0) }) }),
          h('b', { class: 'sp-cg-val', text: compactTokens(u24.tokens || 0) })),
        h('div', { class: 'sp-cg-bar', 'aria-hidden': 'true' },
          h('i', { style: 'width:42%' })));
    }
    if (!isUnmeasuredConnected(c)) {
      return h('div', { class: 'cp-unmeasured sp-card-unm', title: tp('forfaits.unconnected_tip'), text: tp('forfaits.unconnected_tag') });
    }
    return h('div', { class: 'cp-unmeasured sp-card-unm', title: tp('machines.quota_unmeasured_tip'), text: tp('machines.quota_unmeasured') });
  }
  return h('div', { class: 'cp-unmeasured sp-card-unm', text: tp('abonnements.badge_read_err') });
}

/**
 * @param {any} c
 * @param {any[]} all
 * @param {any} view
 * @param {{ isLocalRow?: boolean, onSelect?: (id: any) => void }} [opts]
 */
function restingCard(c, all, view, { isLocalRow = false, onSelect } = {}) {
  const nowMs = Date.now();
  const selected = selectedAccountId === c.id;
  const primaryInfo = accountPrimaryQuota(c);
  const live = accountLiveUsage(c, nowMs);
  const badges = accountHealthBadges(c, nowMs, primaryInfo);
  const spark = usageSparklineModel(c, view);
  const name = cardName(c, all);
  const hasErr = badges.some((b) => b.kind === 'err' || b.kind === 'warn' || b.kind === 'retry');
  const unconnected = quotaUnmeasured(c) && !isUnmeasuredConnected(c);
  const sparkTone = primaryInfo.tier === 'haut' ? 'bad'
    : primaryInfo.tier === 'moyen' ? 'warn'
      : isLocalAccount(c) || (quotaUnmeasured(c) && !unconnected) ? 'live' : 'accent';

  const card = h('button', {
    id: subscriptionCardId(c.id),
    type: 'button',
    class: `card cp sp-card${isLocalRow ? ' is-local-row' : ''}${selected ? ' is-selected' : ''}${c.suspended === true ? ' is-suspended' : ''}${hasErr ? ' has-alert' : ''}`,
    'aria-pressed': selected ? 'true' : 'false',
    'aria-label': `${name} — ${tp('abonnements.drawer_aria', { compte: name })}`,
    onclick: () => onSelect(c.id),
  },
  h('div', { class: 'sp-card-head' },
    h('span', { class: 'sp-card-icon', 'aria-hidden': 'true' }, toolIcon(accountIconKey(c))),
    h('div', { class: 'sp-card-titles' },
      h('div', { class: 'sp-card-name-row' },
        h('b', { class: 'cp-name', text: name }),
        modeBadge(c)),
      h('span', { class: 'sp-card-plan', text: accountPlanSubtitle(c) }))),
  h('div', { class: 'sp-card-badges' },
    badges.map((b) => h('span', { class: `sp-badge is-${b.kind}`, title: b.title || null, text: b.text }))),
  restingGaugeBlock(c, primaryInfo, live),
  h('div', { class: 'sp-card-spark' },
    h('div', { class: 'sp-spark-meta' },
      h('span', { class: 'sp-spark-lbl', text: spark.label }),
      h('span', { class: `sp-spark-val${spark.idle ? ' is-idle' : ''}`, text: spark.summary })),
    sparklineSvg(spark.paths, sparkTone)));
  return card;
}

function levelSummaryTable(accounts, view, onPickAccount) {
  if (!view || !Array.isArray(view.models)) return null;
  const matrix = levelMatrix(accounts, view.models, view.choices);
  if (!matrix.columns.length) return null;
  const activeCount = matrix.columns.filter((c) => !c.suspended && !c.manualOnly).length;
  const colStatus = (col) => (col.suspended
    ? { tag: tp('forfaits.suspended_tag'), cls: 'is-suspended' }
    : col.manualOnly
      ? { tag: tp('forfaits.manual_tag'), cls: 'is-manual' }
      : null);
  const colStateClass = (col) => (col.suspended
    ? ' is-suspended is-inactive'
    : col.manualOnly ? ' is-manual is-inactive' : '');
  const pick = (cardId) => {
    const match = accounts.find((a) => subscriptionCardId(a.id) === cardId);
    if (match) onPickAccount(match.id);
    const target = document.getElementById(cardId);
    if (target) {
      const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      target.scrollIntoView({ behavior: reduced ? 'auto' : 'smooth', block: 'nearest' });
    }
  };
  const colBtn = (col) => {
    const titleText = col.displayLabel || col.label;
    const st = colStatus(col);
    const gotoLabel = tp('abonnements.matrix_goto', { nom: titleText });
    const ariaLabel = st ? `${titleText} (${st.tag}) — ${gotoLabel}` : gotoLabel;
    const b = h('button', {
      type: 'button',
      class: `sp-matrix-head-btn${colStateClass(col)}`,
      title: ariaLabel,
      'aria-label': ariaLabel,
    },
    h('span', { class: 'sp-matrix-col-name', text: titleText }),
    st ? h('span', { class: `sp-matrix-badge ${st.cls}`, text: st.tag }) : null);
    b.addEventListener('click', () => pick(col.cardId));
    return b;
  };
  const cellBtn = (cell, col, row) => {
    const detail = cell.empty ? tp('abonnements.no_model') : cell.text;
    const st = colStatus(col);
    const colDesc = st ? `${col.label} (${st.tag})` : col.label;
    const label = `${colDesc} · ${row.label}: ${detail} — ${tp('abonnements.matrix_goto', { nom: col.label })}`;
    const b = h('button', {
      type: 'button',
      class: `sp-matrix-cell-btn${cell.empty ? ' is-empty' : ''}${cell.own ? ' is-own' : ''}${colStateClass(col)}`,
      title: tp('abonnements.matrix_goto', { nom: col.label }),
      'aria-label': label,
      text: cell.text,
    });
    b.addEventListener('click', () => pick(cell.cardId));
    return b;
  };

  const toggleHint = h('span', { class: 'sp-matrix-hint', text: tp(matrixOpen ? 'abonnements.matrix_toggle_close' : 'abonnements.matrix_toggle_open') });
  return h('details', {
    class: 'card sp-matrix sp-matrix-fold',
    open: matrixOpen,
    ontoggle: (ev) => {
      matrixOpen = ev.currentTarget.open;
      writeBoolPref(globalThis.localStorage, SUBS_MATRIX_OPEN_KEY, matrixOpen);
      toggleHint.textContent = tp(matrixOpen ? 'abonnements.matrix_toggle_close' : 'abonnements.matrix_toggle_open');
    },
  },
  h('summary', { class: 'sp-matrix-sum' },
    h('span', { class: 'sp-matrix-sum-l' },
      h('b', { text: tp('abonnements.matrix_title') }),
      h('span', { class: 'sp-badge', text: tp('abonnements.matrix_summary_active', { n: activeCount }) })),
    toggleHint),
  h('div', { class: 'sp-matrix-scroll sp-matrix-wrap' },
    h('table', { class: 'sp-matrix-table' },
      h('thead', null,
        h('tr', null,
          h('th', { scope: 'col', class: 'sp-matrix-lv-h', text: tp('abonnements.matrix_level') }),
          matrix.columns.map((col) => h('th', { scope: 'col', class: `sp-matrix-col${colStateClass(col)}` }, colBtn(col))))),
      h('tbody', null,
        matrix.rows.map((row) => h('tr', null,
          h('th', { scope: 'row', class: 'sp-matrix-lv', text: row.label }),
          row.cells.map((cell, i) => {
            const col = matrix.columns[i];
            return h('td', { class: `sp-matrix-cell${cell.empty ? ' is-empty' : ''}${colStateClass(col)}` },
              cellBtn(cell, col, row));
          })))))));
}

function nextLaunch(accounts, view) {
  const next = view && view.next_launch && accounts.find((c) => c.provider === view.next_launch.provider);
  return next && new Set(accounts.map((c) => c.provider)).size > 1
    ? h('p', { class: 'sp-next', title: tp('abonnements.next_tip') }, tp('abonnements.next'), h('b', { text: cardName(next, accounts) })) : null;
}

function recent(view, open) {
  if (!view) return null;
  const row = (l) => h(l.href ? 'a' : 'div', { class: 'lv-row', href: l.href },
    h('time', { datetime: l.at, text: when(l.at) }),
    h('span', { class: 'lv-who', text: l.name }),
    h('span', { class: 'lv-what' }, h('span', { class: l.warn ? 'warn' : null, text: l.how }), ' · ',
      l.from ? `${l.from} → ` : null, h('b', { text: l.model })));
  const list = (title, lines) => h('section', { class: 'lv-list' }, h('h3', { class: 'lv-title', text: title }),
    lines.length ? lines.map(row) : h('p', { class: 'lv-empty', text: tp('levels.list_empty') }));
  return h('details', { class: 'card sp-recent', open }, h('summary', { text: tp('abonnements.recent') }),
    h('div', { class: 'lv-two' }, list(tp('levels.launches'), launchLines(view)), list(tp('levels.handoffs'), handoffLines(view))));
}

/**
 * @param {string} titleKey
 * @param {any[]} items
 * @param {any[]} all
 * @param {any} view
 * @param {{ isLocal?: boolean, onSelect?: (id: any) => void }} [opts]
 */
function sectionBlock(titleKey, items, all, view, { isLocal = false, onSelect } = {}) {
  if (!items.length) return null;
  return h('section', { class: 'sp-section' },
    h('div', { class: 'sp-sec-hdr' },
      h('span', { text: tp(titleKey) }),
      h('i', { text: String(items.length) })),
    h('div', { class: isLocal ? 'sp-local-list' : 'sp-cards-grid' },
      items.map((c) => restingCard(c, all, view, { isLocalRow: isLocal, onSelect }))));
}

function inactiveSection(items, all, view, onSelect) {
  if (!items.length) return null;
  return h('details', {
    class: 'card sp-inactive-fold',
    open: inactiveOpen,
    ontoggle: (ev) => {
      inactiveOpen = ev.currentTarget.open;
      writeBoolPref(globalThis.localStorage, SUBS_INACTIVE_OPEN_KEY, inactiveOpen);
    },
  },
  h('summary', { class: 'sp-inactive-sum' },
    h('span', { class: 'sp-inactive-l' },
      h('b', { text: `${tp('abonnements.sec_inactive')} · ${items.length}` }),
      ...items.map((c) => h('span', {
        class: `sp-badge${c.suspended === true ? ' is-err is-struck' : ''}`,
        text: `${cardName(c, all)} · ${tp(c.suspended === true ? 'forfaits.suspended_tag' : 'forfaits.manual_tag')}`,
      }))),
    h('span', { class: 'sp-matrix-hint', text: tp('abonnements.drawer_hint') })),
  h('div', { class: 'sp-cards-grid sp-inactive-grid' },
    items.map((c) => restingCard(c, all, view, { onSelect }))));
}

function wireEscape() {
  if (wiredEsc) return;
  wiredEsc = true;
  document.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape' && selectedAccountId != null && $('#view-abonnements')?.classList.contains('on')) {
      selectedAccountId = null;
      if (lastState) drawSubscriptions(lastState.el, lastState.accounts, lastState.view);
    }
  });
}

function drawSubscriptions(el, accounts, view) {
  lastState = { el, accounts, view };
  if (selectedAccountId != null && !accounts.some((c) => c.id === selectedAccountId)) {
    selectedAccountId = null;
  }
  const selectedAccount = selectedAccountId != null ? accounts.find((c) => c.id === selectedAccountId) : null;
  const matrixScroll = el.querySelector('.sp-matrix-wrap')?.scrollLeft;
  const unfolded = !!$('.sp-recent[open]', el);
  const sections = groupSubscriptionSections(accounts);

  const onSelect = (id) => {
    selectedAccountId = selectedAccountId === id ? null : id;
    lastSubsSnap = null;
    drawSubscriptions(el, accounts, view);
  };
  const onPickAccount = (id) => {
    selectedAccountId = id;
    lastSubsSnap = null;
    drawSubscriptions(el, accounts, view);
  };
  const onClose = () => {
    selectedAccountId = null;
    lastSubsSnap = null;
    drawSubscriptions(el, accounts, view);
  };

  const mainPane = h('div', { class: 'sp-main-pane' },
    accounts.length ? [
      sectionBlock('abonnements.sec_local', sections.local, accounts, view, { isLocal: true, onSelect }),
      sectionBlock('abonnements.sec_free', sections.free, accounts, view, { onSelect }),
      sectionBlock('abonnements.sec_paid', sections.paid, accounts, view, { onSelect }),
      inactiveSection(sections.inactive, accounts, view, onSelect),
    ] : h('div', { class: 'empty', text: tp('abonnements.none') }),
    recent(view, unfolded));

  const drawer = selectedAccount
    ? renderAccountDrawer({ account: selectedAccount, all: accounts, view, onClose, onReload: () => loadSubscriptions() })
    : null;

  el.replaceChildren(h('div', { class: 'machines-page sp-page' },
    h('div', { class: 'machines-title' },
      h('div', null, h('h1', { text: tp('nav.abonnements') }),
        h('p', { text: subscriptionsSubtitle({
          comptes: accounts.length,
          fournisseurs: new Set(accounts.map((c) => c.provider)).size,
        }) }),
        nextLaunch(accounts, view)),
      h('span', { class: 'machines-update', text: stamp() })),
    levelSummaryTable(accounts, view, onPickAccount),
    h('div', { class: `sp-workspace${drawer ? ' has-drawer' : ''}` }, mainPane, drawer)));

  const wrap = el.querySelector('.sp-matrix-wrap');
  if (wrap && matrixScroll != null) wrap.scrollLeft = matrixScroll;
}

/**
 * Loads the Subscriptions screen: tool accounts, model-selection panel, installation
 * bindings, and live quota telemetry (`usage_24h` / `usage_7d` / `retry_at`).
 */
export async function loadSubscriptions(opts) {
  wireEscape();
  const el = $('#view-abonnements');
  let data;
  let view;
  let details;
  let quotas;
  try {
    [data, view, details, quotas] = await Promise.all([
      api('GET', '/api/v3/machines', undefined, opts),
      api('GET', '/api/v3/ui/model-selection/panel', undefined, opts).catch((e) => { if (missedTick(e)) throw e; return null; }),
      api('GET', '/api/v3/ui/tool-accounts', undefined, opts).catch((e) => { if (missedTick(e)) throw e; return null; }),
      api('GET', '/api/v3/ui/quotas', undefined, opts).catch((e) => { if (missedTick(e)) throw e; return null; }),
    ]);
  } catch (e) {
    if (missedTick(e)) return;
    if (e.status !== 401) clear(el).appendChild(errorBox(e));
    return;
  }
  const busy = el.contains(document.activeElement) && document.activeElement.matches('select');
  if (opts && busy) return;
  const detailAccounts = (details && (details.tool_accounts || details.items)) || [];
  const quotaAccounts = (quotas && quotas.tool_accounts) || [];
  const mergedAccounts = mergeQuotaTelemetry(
    mergeAccountDetails(data.tool_accounts, detailAccounts),
    quotaAccounts,
  );
  const accounts = orderSubscriptionAccounts(shownAccounts(mergedAccounts));
  const snap = stableSnapshot({ accounts, view, selectedAccountId, matrixOpen, inactiveOpen, lang: currentAppLanguage() });
  if (opts && subsMounted && snap === lastSubsSnap) return;
  drawSubscriptions(el, accounts, view);
  lastSubsSnap = snap;
  subsMounted = true;
}
