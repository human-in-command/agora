/*
 * Agora v2 — subscriptions-drawer.js:
 * Progressive-disclosure side inspector drawer for the Subscriptions screen: opens on
 * clicking any subscription card without deforming neighboring cards. Carries arbitration
 * ("Auto | Manual | Suspended"), weight, primary & secondary quota pools, 7-day history,
 * per-level model overrides, preferred tool, billing tier, ZDR/Supervised marks, local
 * attachments, connected machines, and a direct jump to Usage.
 *
 * Leaf module: never imports `subscriptions.js`. Native ES module, no build tool.
 */

import { ago, api, clear, errorBox, h, parse, span, toolName, when } from './core.js';
import { tn, tp } from './i18n-pure.js';
import { formatDecimal, formatInteger, formatPercent } from './formats-pure.js';
import {
  accountArbitrationMode,
  arbitrationModeSteps,
  quotaLevelTier,
  QUOTA_WINDOW_KEYS,
} from './account-quota-pure.js';
import { action } from './machines.js';
import {
  accountMarkToggles,
  isLocalAccount,
  machineReadFailed,
  machineState,
  quotaUnmeasured,
  reliability,
} from './machines-pure.js';
import { refreshPlans } from './plans.js';
import {
  accountLiveUsage,
  compactTokens,
  localizeCause,
  quotaDisplay,
  scopeLabel,
} from './plan-metering.js';
import { accountFilling, trendPaths } from './levels-panel-pure.js';
import {
  accountToolOptions,
  chooseModel,
  levelRows,
  localAccountStatus,
  restoreLevel,
  subscriptionShortName,
} from './subscription-models-pure.js';
import { toolIcon } from './tool-icons.js';
import {
  accountIconKey,
  accountPlanSubtitle,
  accountPrimaryQuota,
} from './subscriptions-view-pure.js';

const WINDOW = QUOTA_WINDOW_KEYS;
const TILE_WINDOW = {
  '5h': 'machines.window_5h_cap', week: 'machines.week_cap', cycle: 'machines.cycle_cap',
  day: 'machines.window_day_cap', jour: 'machines.window_day_cap',
};
const WEIGHTS = ['less', 'normal', 'more'];
const BILLING_TIER_OPTIONS = [
  { value: null, key: 'abonnements.tier_auto' },
  { value: 'free', key: 'abonnements.tier_free' },
  { value: 'paid', key: 'abonnements.tier_paid' },
];
const SPARK_W = 380;
const SPARK_H = 38;
const adding = new Set();

function dueDate(iso) {
  const d = parse(iso);
  if (!d) return null;
  const s = (d.getTime() - Date.now()) / 1000;
  return s > 0 ? tp('machines.due_in', { duree: span(s) }) : tp('machines.past_reset', { ago: ago(iso) });
}

/** A single quota window gauge (styled differently when belonging to a secondary pool). */
export function tileQuota(q, { secondary = false, poolName = '' } = {}) {
  const amount = q.unit === 'amount';
  const d = quotaDisplay(q, { style: 'full' });
  const pct = d.pct;
  const past = !!(q.resets_at && Date.parse(q.resets_at) <= Date.now());
  const tier = secondary ? 'secondary' : (past || amount || pct == null ? 'inconnue' : quotaLevelTier(pct));
  const windowKey = TILE_WINDOW[q.window] || WINDOW[q.window];
  const name = windowKey ? tp(windowKey) : q.window;
  const headText = poolName ? `${poolName} · ${name}` : name;
  const title = [
    d.detail,
    tp('machines.quota_source', { source: q.source }),
    tp('machines.quota_reliability', { fiabilite: reliability(q.reliability) }),
    tp('machines.quota_measured', {
      ago: ago(q.measured_at),
      quand: when(q.measured_at),
      par: q.machine ? tp('machines.quota_by', { machine: q.machine }) : '',
    }),
    q.resets_at ? tp('machines.quota_reset', { quand: when(q.resets_at) }) : null,
  ].filter(Boolean).join('\n');
  return h('div', { class: `cp-fen ${tier}${secondary ? ' is-secondary' : ''}`, title },
    h('div', { class: 'cp-fen-h' },
      h('span', { text: headText }),
      h('b', { text: d.main })),
    amount ? null : h('div', {
      class: 'cp-fen-bar',
      role: 'img',
      'aria-label': tp('machines.quota_used_aria', { nom: headText, pct: formatDecimal(pct ?? 0, 1) }),
    }, h('i', { style: `width:${Math.max(0, Math.min(100, pct ?? 0))}%` })),
    d.detail ? h('small', { class: 'cp-fen-remise cp-fen-count', text: d.detail }) : null,
    q.resets_at ? h('small', { class: 'cp-fen-remise' },
      tp('machines.quota_reset_short', { quand: when(q.resets_at) }),
      h('span', { text: ` · ${dueDate(q.resets_at)}` })) : null);
}

/** Live readiness badge and slot occupancy (`X/Y slots`) for a local inference provider. */
export function localStatusBlock(c) {
  const st = localAccountStatus(c);
  if (!st) return null;
  return h('div', { class: `cp-local is-${st.state}` },
    h('span', { class: 'cp-local-state' },
      h('span', { class: 'cp-local-dot', 'aria-hidden': 'true' }),
      h('b', { text: st.label })),
    st.slotsText ? h('span', { class: 'cp-local-slots', 'aria-label': st.slotsAria, text: st.slotsText }) : null);
}

function accountName(c) {
  const who = (c.machines || []).map((p) => p.machine).join(', ');
  return `${c.provider_label} · ${c.label} — ${c.local_to ? tp('machines.account_local_to', { machine: c.local_to })
    : tp('machines.account_identified', { lu: who ? tp('machines.account_read_by_who', { qui: who }) : '' })}`;
}

function attachment(c, all, onReload) {
  const msg = h('div', { class: 'inv-msg', role: 'status' });
  const blocks = [];
  for (const r of c.attached || []) {
    const b = h('button', { class: 'btn small', type: 'button', text: tp('machines.detach') });
    b.addEventListener('click', () => action([b], msg, () =>
      api('POST', `/api/v3/ui/tool-accounts/${c.id}/detach`, { machine: r.machine }), onReload));
    blocks.push(h('div', { class: 'agent-meta cpt-attach' },
      h('span', { text: tp('machines.account_linked_here', { machine: r.machine, par: r.set_by, quand: when(r.set_at) }) }), b));
  }
  const others = c.local_to ? all.filter((x) => x.id !== c.id && x.provider === c.provider) : [];
  if (others.length) {
    const id = `ratt-${c.id}`;
    const sel = h('select', { id, class: 'cpt-sel' },
      others.map((x) => h('option', { value: String(x.id), text: accountName(x) })));
    const b = h('button', { class: 'btn small', type: 'button', text: tp('machines.link') });
    b.addEventListener('click', () => action([b, sel], msg, () =>
      api('POST', `/api/v3/ui/tool-accounts/${c.id}/attach`, { to: Number(sel.value) }), onReload));
    blocks.push(h('div', { class: 'cpt-attach' },
      h('label', { for: id, class: 'agent-meta', text: tp('machines.same_account_as') }), sel, b));
  }
  return blocks.length ? h('div', { class: 'cpt-attaches' }, blocks, msg) : null;
}

function arbitrationSelector(c, msg, onReload) {
  const mode = accountArbitrationMode(c);
  const accountLabel = c.label || c.provider_label || c.provider || '';
  const pathFor = (kind) => (kind === 'suspended' ? `/api/v3/ui/tool-accounts/${c.id}/suspended`
    : kind === 'manual_only' ? `/api/v3/ui/tool-accounts/${c.id}/manual-only`
      : `/api/v3/ui/tool-accounts/${c.id}/auto-pick`);
  const modes = [['auto', 'abonnements.arb_auto'], ['manual', 'abonnements.arb_manual'],
    ['suspended', 'abonnements.arb_suspended']];
  const buttons = modes.map(([value, key]) => {
    const on = mode === value;
    const b = h('button', {
      type: 'button', class: on ? 'on' : null, 'data-mode': value,
      'aria-pressed': String(on), text: tp(key),
    });
    b.addEventListener('click', () => on || action(buttons, msg, async () => {
      for (const step of arbitrationModeSteps(c, value)) await api('POST', pathFor(step.kind), step.body);
      refreshPlans();
    }, onReload));
    return b;
  });
  return h('div', { class: 'sp-arb-box' },
    h('span', { class: 'sp-h', text: tp('abonnements.arb_aria', { account: '' }).replace(/\s+de\s*$/i, '').replace(/\s+of\s*$/i, '') }),
    h('div', { class: 'sp-arb' },
      h('div', { class: 'sp-seg', role: 'group', 'aria-label': tp('abonnements.arb_aria', { account: accountLabel }) }, buttons)));
}

function weightChoice(c, all, view, msg, onReload) {
  const account = view && (view.accounts || []).find((a) => a.id === c.id)
    || view && (view.accounts || []).find((a) => a.provider === c.provider);
  const weighable = all.filter((x) => !x.suspended && !x.manual_only && x.filling_known !== false);
  if (!account || !account.weight || !weighable.includes(c)
      || new Set(weighable.map((x) => x.id ?? x.provider)).size < 2) return null;
  const buttons = WEIGHTS.map((weight) => {
    const on = account.weight === weight;
    const b = h('button', { type: 'button', class: on ? 'on' : null, 'aria-pressed': String(on), text: tp(`abonnements.weight_${weight}`) });
    b.addEventListener('click', () => on || action(buttons, msg, async () => {
      await api('POST', `/api/v3/ui/tool-accounts/${account.id}/weight`, { weight });
      refreshPlans();
    }, onReload));
    return b;
  });
  return h('div', { class: 'sp-weight' },
    h('span', { class: 'sp-h', text: tp('abonnements.weight') }),
    h('div', { class: 'sp-seg', role: 'group', 'aria-label': tp('abonnements.weight') }, buttons));
}

function preferredToolSelector(c, all, msg, onReload) {
  const id = `sp-tool-${c.id}`;
  const opts = accountToolOptions(c);
  const sel = h('select', {
    id,
    class: `sp-model cp-tool-sel${c.preferred_tool ? '' : ' none'}`,
    'aria-label': tp('abonnements.tool_used_aria', { compte: subscriptionShortName(c, all) }),
  }, opts.map((o) => h('option', { value: o.value, text: o.label })));
  sel.value = c.preferred_tool || '';
  sel.addEventListener('change', async () => {
    const prev = c.preferred_tool || '';
    sel.disabled = true;
    clear(msg);
    try {
      await api('POST', `/api/v3/ui/tool-accounts/${c.id}/preferred-tool`, { preferred_tool: sel.value });
      refreshPlans();
      await onReload();
    } catch (e) {
      sel.value = prev;
      sel.disabled = false;
      if (e.status !== 401) msg.appendChild(errorBox(e));
    }
  });
  return h('div', { class: 'cp-tool-row' },
    h('label', { for: id, class: 'sp-h', text: tp('abonnements.tool_used') }),
    sel);
}

function billingTierChoice(c, all, msg, onReload) {
  if (isLocalAccount(c)) return null;
  const currentOverride = c.billing_tier_override === 'free' || c.billing_tier_override === 'paid'
    ? c.billing_tier_override
    : null;
  const detected = c.detected_billing_tier === 'free' ? 'free' : 'paid';
  const buttons = BILLING_TIER_OPTIONS.map((opt) => {
    const on = currentOverride === opt.value;
    const b = h('button', {
      type: 'button',
      class: on ? 'on' : null,
      'aria-pressed': String(on),
      text: tp(opt.key),
    });
    b.addEventListener('click', () => on || action(buttons, msg, async () => {
      await api('POST', `/api/v3/ui/tool-accounts/${c.id}/billing-tier`, { billing_tier_override: opt.value });
      refreshPlans();
    }, onReload));
    return b;
  });
  const detectedLabel = tp(detected === 'free' ? 'abonnements.tier_free' : 'abonnements.tier_paid');
  return h('div', { class: 'sp-tier' },
    h('span', { class: 'sp-h', text: tp('abonnements.billing_tier') }),
    h('div', { class: 'sp-seg', role: 'group', 'aria-label': tp('abonnements.billing_tier_aria', { compte: subscriptionShortName(c, all) }) }, buttons),
    currentOverride === null ? h('span', { class: 'sp-tier-note', text: tp('abonnements.tier_detected', { tier: detectedLabel }) }) : null);
}

function accountMarks(c, msg, onReload) {
  const marks = accountMarkToggles(c);
  const button = (m) => {
    const b = h('button', {
      class: m.cssClass,
      type: 'button',
      'aria-pressed': String(m.on),
      'aria-label': m.ariaLabel,
      title: m.tip || marks.zdrTip,
      text: m.label,
    });
    b.addEventListener('click', () => action([b], msg, () =>
      api('POST', `/api/v3/ui/tool-accounts/${c.id}/marks`, m.body), onReload));
    return b;
  };
  return h('div', { class: 'cp-marks' },
    h('span', { class: 'cp-mark-group', role: 'group', 'aria-label': marks.zdrTip, title: marks.zdrTip },
      h('span', { class: 'cp-mark-name', text: 'ZDR' }), marks.zdr.map(button),
      marks.zdrState === 'unknown' ? h('span', { class: 'cp-mark-name', text: tp('abonnements.zdr_default_non') }) : null),
    button(marks.supervised),
    marks.supervised.on ? h('span', { class: 'cp-mark-name', text: tp('abonnements.supervised_note') }) : null);
}

function levelModels(c, view, msg, onReload) {
  if (!view) return h('div', { class: 'sp-levels faint', text: tp('abonnements.models_failed') });
  const tool = c.preferred_tool || '';
  const scopeKey = `${c.provider}|${tool}`;
  const { rows, missing, options, more, others } = levelRows(view.models, c.provider, tool);
  if (!options.length && !more.length) return null;
  const send = (control, overrides) => action([control], msg, async () => {
    await api('PUT', '/api/v3/ui/model-selection/levels', { overrides });
    refreshPlans();
  }, onReload);
  const option = (o) => h('option', { value: o.key, text: o.name });
  const line = (r, current) => {
    const id = `sp-${c.id}-${r.rank}`;
    const sel = h('select', { id, class: `sp-model${current ? '' : ' none'}`, 'aria-label': tp('abonnements.level_model', { niveau: r.label }) },
      h('option', { value: '', text: tp('abonnements.no_model') }), options.map(option),
      more.length ? h('optgroup', { label: tp('abonnements.other_models') }, more.map(option)) : null);
    sel.value = current;
    sel.addEventListener('change', () => {
      adding.delete(scopeKey);
      sel.blur();
      send(sel, chooseModel(view.models, c.provider, r.rank, sel.value, tool));
    });
    const restore = r.own ? h('button', { class: 'sp-link', type: 'button', text: tp('abonnements.restore') }) : null;
    if (restore) restore.addEventListener('click', () => send(restore, restoreLevel(view.models, c.provider, r.rank, tool)));
    return h('div', { class: 'sp-l' }, h('label', { for: id, class: 'sp-lv', text: r.label }), sel,
      restore ? h('span', { class: 'sp-own' }, `${tp('abonnements.own')} · `, restore) : null);
  };
  const shown = [...rows.map((r) => ({ ...r, value: r.current })),
    ...missing.filter((r) => r.own || adding.has(scopeKey)).map((r) => ({ ...r, value: '' }))]
    .sort((a, b) => a.rank - b.rank);
  const addable = adding.has(scopeKey) ? [] : missing.filter((r) => !r.own);
  const add = addable.length ? h('button', { class: 'sp-link', type: 'button',
    text: tp('abonnements.add_model', { niveaux: addable.map((r) => r.label.toLocaleLowerCase()).join(', ') }) }) : null;
  const box = h('div', { class: 'sp-levels' },
    h('span', { class: 'sp-h', text: tp('abonnements.levels_title') }),
    shown.map((r) => line(r, r.value)),
    add,
    others ? h('span', { class: 'sp-o', text: tn('abonnements.others', others) }) : null);
  if (add) add.addEventListener('click', () => {
    adding.add(scopeKey);
    const next = levelModels(c, view, msg, onReload);
    box.replaceWith(next);
    const first = next.querySelector('.sp-model.none');
    if (first) first.focus();
  });
  return box;
}

function fillingHistoryBlock(c, view, live) {
  const p = accountFilling(view, c.id, c.provider);
  const u7 = live.usage7d;
  if (!p && !u7) return null;
  const svg = (() => {
    const series = (p && Array.isArray(p.history) && p.history.length >= 2) ? p.history
      : (u7 && Array.isArray(u7.daily) && u7.daily.length >= 2 ? u7.daily : null);
    if (!series) return null;
    const { line, area } = trendPaths(series, SPARK_W, SPARK_H);
    const el = (name, attrs) => {
      const n = document.createElementNS('http://www.w3.org/2000/svg', name);
      for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v);
      return n;
    };
    const node = el('svg', { viewBox: `0 0 ${SPARK_W} ${SPARK_H}`, preserveAspectRatio: 'none', class: 'lv-spark', 'aria-hidden': 'true' });
    const rule = (y, cls) => el('line', { x1: '0', x2: String(SPARK_W), y1: y, y2: y, class: cls });
    node.append(rule('1.5', 'lv-spark-top'), rule(String(SPARK_H - 1), 'lv-spark-base'),
      el('path', { d: area, class: 'lv-spark-area' }), el('path', { d: line, class: 'lv-spark-line' }));
    return node;
  })();
  const usageRight = u7 && (u7.tokens > 0 || u7.sessions > 0)
    ? `${compactTokens(u7.tokens)} · ${formatInteger(u7.sessions || 0)} sess.`
    : null;
  return h('div', { class: 'sp-dr-sec' },
    h('div', { class: 'sp-dr-sec-h' },
      h('span', { text: tp('abonnements.drawer_history') }),
      usageRight ? h('b', { text: usageRight }) : null),
    h('div', { class: 'sp-filling' },
      p ? h('div', { class: 'sp-filling-h' },
        h('span', { class: 'sp-h', text: tp('abonnements.filling') }),
        p.filling == null ? null : h('b', { text: formatPercent(p.filling, 0) }),
        p.trend ? h('i', { title: tp('levels.trend_tip'), text: p.trend }) : null) : null,
      svg));
}

function windowsSection(c, live) {
  const local = isLocalAccount(c);
  const unmeasured = quotaUnmeasured(c);
  const readable = c.quota_readable && c.quota_readable.state === 'yes';
  const marker = (c.quotas || []).reduce((m, q) => (!m || q.measured_at < m.measured_at ? q : m), null);
  const info = accountPrimaryQuota(c);
  const blocks = [];

  if (info.primaryGroup) {
    const primaryLabel = info.primaryGroup.scope ? scopeLabel(info.primaryGroup.scope) : '';
    blocks.push(h('div', { class: 'sp-dr-pool-block' },
      info.secondaryCount > 0 ? h('div', { class: 'sp-dr-pool-h' },
        h('span', { text: primaryLabel || tp('abonnements.pool_primary') }),
        h('span', { class: 'sp-pill sp-pill-pri', text: tp('abonnements.pool_primary') })) : null,
      h('div', { class: 'cp-fens' }, info.primaryGroup.quotas.map((q) => tileQuota(q)))));
    for (const sec of info.secondaryPools) {
      const secName = sec.scope ? scopeLabel(sec.scope) : tp('abonnements.pool_secondary');
      blocks.push(h('div', { class: 'sp-dr-pool-block is-secondary' },
        h('div', { class: 'sp-dr-pool-h' },
          h('span', { text: secName }),
          h('span', { class: 'sp-pill', text: tp('abonnements.pool_secondary') })),
        h('div', { class: 'cp-fens' }, sec.quotas.map((q) => tileQuota(q, { secondary: true })))));
    }
  } else if (local) {
    blocks.push(localStatusBlock(c));
  } else if (unmeasured) {
    const u24 = live.usage24h;
    const has24 = !!(u24 && ((u24.tokens || 0) > 0 || (u24.requests || 0) > 0));
    if (has24) {
      blocks.push(h('div', { class: 'sp-dr-unm-live' },
        h('div', { class: 'sp-dr-unm-top' },
          h('span', { text: tp('abonnements.usage_24h_activity', { req: formatInteger(u24.requests || 0) }) }),
          h('b', { text: compactTokens(u24.tokens || 0) })),
        live.retry ? h('small', { class: 'sp-retry-txt', text: live.retry.label }) : null));
    }
    blocks.push(h('div', { class: 'cp-unmeasured', title: tp('machines.quota_unmeasured_tip'), text: tp('machines.quota_unmeasured') }));
  } else if (!readable) {
    blocks.push(h('div', {
      class: 'agent-meta warn-line',
      text: tp('machines.quota_unreadable', {
        raison: (c.quota_readable && localizeCause(c.quota_readable.code || (c.quota_readable.reason ? 'read_failed' : null))) || tp('machines.reason_unknown'),
        suite: marker ? tp('machines.quota_last_real', { quand: when(marker.measured_at) }) : '',
      }),
    }));
  }

  return h('div', { class: 'sp-dr-sec' },
    h('div', { class: 'sp-dr-sec-h' }, h('span', { text: tp('abonnements.drawer_windows') })),
    ...blocks.filter(Boolean));
}

/** Renders the progressive-disclosure side inspector drawer for account `c`. */
export function renderAccountDrawer({ account: c, all, view, onClose, onReload }) {
  const manualMsg = h('div', { class: 'inv-msg', role: 'status' });
  const live = accountLiveUsage(c, Date.now());
  const name = subscriptionShortName(c, all);
  const marker = (c.quotas || []).reduce((m, q) => (!m || q.measured_at < m.measured_at ? q : m), null);
  const machineEntry = (p, i) => [i ? ', ' : '', h('b', { text: p.machine }),
    p.tools.length ? h('span', { class: 'faint', text: ` (${p.tools.map(toolName).join(', ')})` }) : null,
    p.state !== 'confirmed' ? h('span', { class: 'faint', text: ` — ${machineState(p.state)}` }) : null,
    machineReadFailed(p) ? h('span', { class: 'warn-line', title: localizeCause(p.error_code || 'read_failed') || '', text: tp('machines.poste_failed') }) : null];
  const mainM = (c.machines || []).find((p) => p.machine === c.main);
  const otherMs = (c.machines || []).filter((p) => p !== mainM);
  const consumers = mainM
    ? [tp('machines.account_read_by'), ...machineEntry(mainM, 0), h('span', { class: 'faint', text: tp('machines.account_main_machine') }),
      ...(otherMs.length ? [tp('machines.account_also_used'), ...otherMs.flatMap(machineEntry)] : [])]
    : [tp('machines.account_consumed_by'), ...(c.machines || []).flatMap(machineEntry)];

  const closeBtn = h('button', {
    class: 'sp-dr-close',
    type: 'button',
    'aria-label': tp('abonnements.drawer_close'),
    title: tp('abonnements.drawer_close'),
    text: '×',
  });
  closeBtn.addEventListener('click', onClose);

  return h('aside', {
    class: 'sp-drawer',
    role: 'region',
    'aria-label': tp('abonnements.drawer_aria', { compte: name }),
    dataset: { accountId: String(c.id) },
  },
  h('div', { class: 'sp-dr-head' },
    h('span', { class: 'sp-dr-icon', 'aria-hidden': 'true' }, toolIcon(accountIconKey(c))),
    h('div', { class: 'sp-dr-title' },
      h('h2', null,
        h('span', { text: name }),
        c.zdr === 'yes' ? h('span', { class: 'sp-badge is-zdr', text: tp('abonnements.badge_zdr') }) : null),
      h('span', { class: 'sp-dr-sub', text: accountPlanSubtitle(c) })),
    closeBtn),
  manualMsg,
  h('div', { class: 'sp-dr-controls' },
    arbitrationSelector(c, manualMsg, onReload),
    weightChoice(c, all, view, manualMsg, onReload)),
  windowsSection(c, live),
  fillingHistoryBlock(c, view, live),
  h('div', { class: 'sp-dr-sec' },
    preferredToolSelector(c, all, manualMsg, onReload),
    all.find((x) => x.id === c.id) === c ? levelModels(c, view, manualMsg, onReload) : null),
  h('div', { class: 'sp-dr-sec' },
    h('div', { class: 'sp-dr-sec-h' }, h('span', { text: tp('abonnements.drawer_governance') })),
    accountMarks(c, manualMsg, onReload),
    billingTierChoice(c, all, manualMsg, onReload),
    attachment(c, all, onReload)),
  h('div', { class: 'sp-dr-foot' },
    (c.machines || []).length
      ? h('div', { class: 'cp-by' }, ...consumers, marker ? h('span', {
        class: 'faint',
        title: tp('machines.quota_reliability_at', { fiabilite: reliability(marker.reliability), quand: when(marker.measured_at) }),
        text: ` · ${tp('machines.measured', { ago: ago(marker.measured_at) })}`,
      }) : null)
      : h('div', { class: 'cp-by faint', text: tp('machines.account_unused') }),
    h('a', { class: 'sp-dr-usage-link', href: '/usage', text: tp('abonnements.drawer_open_usage') })));
}
