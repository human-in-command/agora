/*
 * Agora v2 — the user's interface, subscriptions.js:
 * the "Subscriptions" screen: the tool accounts of the owner — a provider, a plan, an
 * identity (the same account on every machine, or local to one) — their plans as large
 * gauges (each window, its reset), how full they were over 7 days, the model each gives at each
 * level (to choose here), the machines that consume them, the arbitration selector
 * ("Auto / Manual / Suspended": how the automatic arbitration may pick the account), how often it is picked and the attachment of a local account to
 * another one of the same provider; then what was launched lately. The quotas are read here,
 * once; the Machines screen only names the accounts of each machine.
 *
 * The credits ribbon of the header (plans.js) leads here from its detail sheet, and from the
 * sober entry of an account whose quota nothing measures.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, ago, api, clear, errorBox, h, parse, span, tag, toolName, when } from './core.js';
import { stamp } from './state.js';
import { currentAppLanguage, tn, tp } from './i18n-pure.js';
import { formatDecimal, formatPercent } from './formats-pure.js';
import { accountArbitrationMode, arbitrationModeSteps, orderSubscriptionAccounts, quotaLevelTier,
  QUOTA_WINDOW_KEYS, stableSnapshot } from './account-quota-pure.js';
import { action } from './machines.js';
import { accountMarkToggles, accountQuotaScopes, isLocalAccount, machineState, quotaUnmeasured,
  reliability, shownAccounts, subscriptionsSubtitle } from './machines-pure.js';
import { refreshPlans } from './plans.js';
import { localizeCause, quotaDisplay } from './plan-metering.js';
import { accountFilling, handoffLines, launchLines, trendPaths } from './levels-panel-pure.js';
import { accountToolOptions, chooseModel, levelMatrix, levelRows, localAccountStatus, mergeAccountDetails, restoreLevel, subscriptionCardId, subscriptionShortName } from './subscription-models-pure.js';
import { missedTick } from './core-pure.js';

// -- the accounts (the tool accounts of the owner; their quotas)
// ------------------------------------------------------------
//
// GET /api/v3/machines carries, with the machines, `tool_accounts`: each account, its
// provider, its label, its plan, its identity (`stable_identifier`: known by its provider,
// so the same on every machine; else local to `local_to`), the machines that consume it
// with their state, and its quotas. "unofficial": the quota source is not a public API of
// the vendor (observed or assumed reliability, a property of the capability).

// The tables below carry keys, translated at use (`tp`): the interface language can change
// after module load.
const WINDOW = QUOTA_WINDOW_KEYS;
const TILE_WINDOW = {
  '5h': 'machines.window_5h_cap', week: 'machines.week_cap', cycle: 'machines.cycle_cap',
  day: 'machines.window_day_cap', jour: 'machines.window_day_cap',
};

/** "in 2 h 10" / "5 min ago": the deadline of a reset. */
function dueDate(iso) {
  const d = parse(iso);
  if (!d) return null;
  const s = (d.getTime() - Date.now()) / 1000;
  return s > 0 ? tp('machines.due_in', { duree: span(s) }) : tp('machines.past_reset', { ago: ago(iso) });
}

/**
 * A quota window as a large gauge: label, large percentage, bar, optional discreet request
 * count, reset and its deadline. Source and age of the measure are not repeated per window:
 * once per account, in `cardAccount`; the detail stays on hover.
 */
function tileQuota(q) {
  const amount = q.unit === 'amount';
  const d = quotaDisplay(q, { style: 'full' });
  const pct = d.pct;
  const tier = amount || pct == null ? 'inconnue' : quotaLevelTier(pct);
  const windowKey = TILE_WINDOW[q.window] || WINDOW[q.window];
  const name = windowKey ? tp(windowKey) : q.window;
  const title = [d.detail, tp('machines.quota_source', { source: q.source }), tp('machines.quota_reliability', { fiabilite: reliability(q.reliability) }),
    tp('machines.quota_measured', { ago: ago(q.measured_at), quand: when(q.measured_at), par: q.machine ? tp('machines.quota_by', { machine: q.machine }) : '' }),
    q.resets_at ? tp('machines.quota_reset', { quand: when(q.resets_at) }) : null].filter(Boolean).join('\n');
  return h('div', { class: `cp-fen ${tier}`, title: title },
    h('div', { class: 'cp-fen-h' }, h('span', { text: name }),
      h('b', { text: d.main })),
    amount ? null : h('div', { class: 'cp-fen-bar', role: 'img', 'aria-label': tp('machines.quota_used_aria', { nom: name, pct: formatDecimal(pct ?? 0, 1) }) },
      h('i', { style: `width:${Math.max(0, Math.min(100, pct ?? 0))}%` })),
    d.detail ? h('small', { class: 'cp-fen-remise cp-fen-count', text: d.detail }) : null,
    q.resets_at ? h('small', { class: 'cp-fen-remise' }, tp('machines.quota_reset_short', { quand: when(q.resets_at) }),
      h('span', { text: ` · ${dueDate(q.resets_at)}` })) : null);
}

/**
 * The name of an account in a list: "Z.ai · GLM Coding Plan — local to thinkpad", or "—
 * identified, read by sentinel" (two accounts can carry the same label).
 */
function accountName(c) {
  const who = (c.machines || []).map((p) => p.machine).join(', ');
  return `${c.provider_label} · ${c.label} — ${c.local_to ? tp('machines.account_local_to', { machine: c.local_to })
    : tp('machines.account_identified', { lu: who ? tp('machines.account_read_by_who', { qui: who }) : '' })}`;
}

/** The short name of a subscription, with its label when its provider has several. */
const cardName = (c, all) => subscriptionShortName(c, all);

/**
 * Attach a local account to another account of the same provider, or undo an attachment.
 */
function attachment(c, all) {
  const msg = h('div', { class: 'inv-msg', role: 'status' });
  const blocks = [];
  for (const r of c.attached || []) {
    const b = h('button', { class: 'btn small', type: 'button', text: tp('machines.detach') });
    b.addEventListener('click', () => action([b], msg, () =>
      api('POST', `/api/v3/ui/tool-accounts/${c.id}/detach`, { machine: r.machine }), loadSubscriptions));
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
      api('POST', `/api/v3/ui/tool-accounts/${c.id}/attach`, { to: Number(sel.value) }), loadSubscriptions));
    blocks.push(h('div', { class: 'cpt-attach' },
      h('label', { for: id, class: 'agent-meta', text: tp('machines.same_account_as') }), sel, b));
  }
  return blocks.length ? h('div', { class: 'cpt-attaches' }, blocks, msg) : null;
}

/**
 * The one arbitration selector of a card ("Auto | Manual | Suspended"), replacing the former
 * suspend, manual-only and auto-pick toggles: pressing another mode posts the ordered steps
 * of `arbitrationModeSteps` (resume first, then unmark manual, opt-in last) and reloads —
 * strict ground truth, no optimistic state. Each kind maps to its own endpoint below.
 */
function arbitrationSelector(c, msg) {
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
    }, loadSubscriptions));
    return b;
  });
  return h('div', { class: 'sp-arb' },
    h('div', { class: 'sp-seg', role: 'group', 'aria-label': tp('abonnements.arb_aria', { account: accountLabel }) }, buttons));
}

/** Selector for the preferred CLI tool bound to a subscription card; surfaces 409 conflicts. */
function preferredToolSelector(c, all, msg) {
  const id = `sp-tool-${c.id}`;
  const opts = accountToolOptions(c);
  const sel = h('select', {
    id,
    class: `sp-model cp-tool-sel${c.preferred_tool ? '' : ' none'}`,
    'aria-label': tp('abonnements.tool_used_aria', { compte: cardName(c, all) }),
  }, opts.map((o) => h('option', { value: o.value, text: o.label })));
  sel.value = c.preferred_tool || '';
  sel.addEventListener('change', async () => {
    const prev = c.preferred_tool || '';
    sel.disabled = true;
    clear(msg);
    try {
      await api('POST', `/api/v3/ui/tool-accounts/${c.id}/preferred-tool`, { preferred_tool: sel.value });
      refreshPlans();
      await loadSubscriptions();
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

/** Live readiness badge and slot occupancy (`X/Y slots`) for a local inference provider card. */
function localStatusBlock(c) {
  const st = localAccountStatus(c);
  if (!st) return null;
  return h('div', { class: `cp-local is-${st.state}` },
    h('span', { class: 'cp-local-state' },
      h('span', { class: 'cp-local-dot', 'aria-hidden': 'true' }),
      h('b', { text: st.label })),
    st.slotsText ? h('span', { class: 'cp-local-slots', 'aria-label': st.slotsAria, text: st.slotsText }) : null);
}

/** The owner's marks on an account: "ZDR yes / no" and "supervised". */
function accountMarks(c, msg) {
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
      api('POST', `/api/v3/ui/tool-accounts/${c.id}/marks`, m.body), loadSubscriptions));
    return b;
  };
  return h('div', { class: 'cp-marks' },
    h('span', { class: 'cp-mark-group', role: 'group', 'aria-label': marks.zdrTip, title: marks.zdrTip },
      h('span', { class: 'cp-mark-name', text: 'ZDR' }), marks.zdr.map(button),
      marks.zdrState === 'unknown' ? h('span', { class: 'cp-mark-name', text: tp('abonnements.zdr_default_non') }) : null),
    button(marks.supervised),
    marks.supervised.on ? h('span', { class: 'cp-mark-name', text: tp('abonnements.supervised_note') }) : null);
}

// The levels a card is asked to add a model to, by `(provider, tool)`: kept across redraws.
const adding = new Set();

// The settings drawers kept open across redraws, by card id; and the last snapshot drawn,
// so a periodic tick with unchanged data skips the redraw entirely.
const openSettings = new Set();
let lastSubsSnap = null;
let subsMounted = false;

/** The model a subscription gives at each level, scoped to `(provider, tool)`. */
function levelModels(c, view, msg) {
  if (!view) return h('div', { class: 'sp-levels faint', text: tp('abonnements.models_failed') });
  const tool = c.preferred_tool || '';
  const scopeKey = `${c.provider}|${tool}`;
  const { rows, missing, options, more, others } = levelRows(view.models, c.provider, tool);
  if (!options.length && !more.length) return null;
  const send = (control, overrides) => action([control], msg, async () => {
    await api('PUT', '/api/v3/ui/model-selection/levels', { overrides });
    refreshPlans();
  }, loadSubscriptions);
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
  // A level the owner emptied keeps its line, to be given back.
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
    const next = levelModels(c, view, msg);
    box.replaceWith(next);
    const first = next.querySelector('.sp-model.none');
    if (first) first.focus();
  });
  return box;
}

const SPARK_W = 400;
const SPARK_H = 34;

/** How full a subscription was over 7 days. */
function fillingLine(c, view) {
  const p = accountFilling(view, c.id, c.provider);
  if (!p) return null;
  const { line, area } = trendPaths(p.history, SPARK_W, SPARK_H);
  const el = (name, attrs) => {
    const n = document.createElementNS('http://www.w3.org/2000/svg', name);
    for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v);
    return n;
  };
  const svg = el('svg', { viewBox: `0 0 ${SPARK_W} ${SPARK_H}`, preserveAspectRatio: 'none', class: 'lv-spark', 'aria-hidden': 'true' });
  const rule = (y, cls) => el('line', { x1: '0', x2: String(SPARK_W), y1: y, y2: y, class: cls });
  svg.append(rule('1.5', 'lv-spark-top'), rule(String(SPARK_H - 1), 'lv-spark-base'),
    el('path', { d: area, class: 'lv-spark-area' }), el('path', { d: line, class: 'lv-spark-line' }));
  return h('div', { class: 'sp-filling' },
    h('div', { class: 'sp-filling-h' }, h('span', { class: 'sp-h', text: tp('abonnements.filling') }),
      p.filling == null ? null : h('b', { text: formatPercent(p.filling, 0) }), p.trend ? h('i', { title: tp('levels.trend_tip'), text: p.trend }) : null),
    svg);
}

/** What was launched and handed over lately, folded at the bottom of the screen. */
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

const WEIGHTS = ['less', 'normal', 'more'];
const BILLING_TIER_OPTIONS = [
  { value: null, key: 'abonnements.tier_auto' },
  { value: 'free', key: 'abonnements.tier_free' },
  { value: 'paid', key: 'abonnements.tier_paid' },
];

/**
 * Operator billing tier selector ("Auto · Free · Paid") on non-local account cards (#503).
 * Strict ground truth: no optimistic state; posts to POST /api/v3/ui/tool-accounts/{id}/billing-tier,
 * refreshes the header ribbon, and reloads the screen.
 */
function billingTierChoice(c, all, msg) {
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
    }, loadSubscriptions));
    return b;
  });
  const detectedLabel = tp(detected === 'free' ? 'abonnements.tier_free' : 'abonnements.tier_paid');
  return h('div', { class: 'sp-tier' },
    h('span', { class: 'sp-h', text: tp('abonnements.billing_tier') }),
    h('div', { class: 'sp-seg', role: 'group', 'aria-label': tp('abonnements.billing_tier_aria', { compte: cardName(c, all) }) }, buttons),
    currentOverride === null ? h('span', { class: 'sp-tier-note', text: tp('abonnements.tier_detected', { tier: detectedLabel }) }) : null);
}

/**
 * How often Agora picks a subscription against the others: "Less · Normal · More". Nothing to
 * set with a single subscription, nor on one Agora never picks by itself: suspended, manual
 * only, or of an unknown filling, which has no quota to weigh.
 */
function weightChoice(c, all, view, msg) {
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
    }, loadSubscriptions));
    return b;
  });
  return h('div', { class: 'sp-weight' },
    h('span', { class: 'sp-h', text: tp('abonnements.weight') }),
    h('div', { class: 'sp-seg', role: 'group', 'aria-label': tp('abonnements.weight') }, buttons));
}

/**
 * The card of an account: its name, its plan, suspended or not; its windows as large gauges
 * and their curve, or the neutral line of a quota nothing measures; the model of each level
 * (once per provider); its marks, the machines consuming it, its attachments.
 */
function cardAccount(c, all, view) {
  const manualMsg = h('div', { class: 'inv-msg', role: 'status' });
  // A single "measured … ago" line per account (not one per quota window): the oldest
  // measure.
  const marker = c.quotas.reduce((m, q) => (!m || q.measured_at < m.measured_at ? q : m), null);
  const readable = c.quota_readable && c.quota_readable.state === 'yes';
  const unmeasured = quotaUnmeasured(c);
  const local = isLocalAccount(c);
  const typeLabel = local ? tp('abonnements.type_local')
    : c.type === 'api' ? 'API' : tp('machines.subscription');
  const machineEntry = (p, i) => [i ? ', ' : '', h('b', { text: p.machine }),
    p.tools.length ? h('span', { class: 'faint', text: ` (${p.tools.map(toolName).join(', ')})` }) : null,
    p.state !== 'confirmed' ? h('span', { class: 'faint', text: ` — ${machineState(p.state)}` }) : null,
    (p.error_code || p.error) ? h('span', { class: 'warn-line', title: localizeCause(p.error_code || 'read_failed') || '', text: tp('machines.poste_failed') }) : null];
  // The main machine reads the quota; the others, if any, only use it (the account appears
  // only under the main one).
  const main = c.machines.find((p) => p.machine === c.main);
  const others = c.machines.filter((p) => p !== main);
  const consumers = main
    ? [tp('machines.account_read_by'), ...machineEntry(main, 0), h('span', { class: 'faint', text: tp('machines.account_main_machine') }),
      ...(others.length ? [tp('machines.account_also_used'), ...others.flatMap(machineEntry)] : [])]
    : [tp('machines.account_consumed_by'), ...c.machines.flatMap(machineEntry)];
  const scopeGroups = accountQuotaScopes(c.quotas);
  const quotasView = !scopeGroups.length ? null
    : (scopeGroups.length === 1 && !scopeGroups[0].scope)
      ? h('div', { class: 'cp-fens' }, scopeGroups[0].quotas.map(tileQuota))
      : h('div', { class: 'cp-scopes' }, scopeGroups.map((g) => h('div', { class: 'cp-scope-group' },
        h('div', { class: 'cp-scope-h', text: g.label }),
        h('div', { class: 'cp-fens' }, g.quotas.map(tileQuota)))));
  return h('article', { id: subscriptionCardId(c.id), class: `card cp${c.suspended === true ? ' is-suspended' : ''}` },
    h('div', { class: 'cp-t' },
      h('span', { class: 'cp-logo', 'aria-hidden': 'true', text: (cardName(c, all) || '?').slice(0, 1).toLocaleUpperCase('fr') }),
      h('b', { class: 'cp-name', title: `${c.provider_label} · ${c.label}`, text: cardName(c, all) }),
      h('span', { class: 'cp-tags' },
        tag(`${c.plan ? `${c.plan} · ` : ''}${typeLabel}`),
        c.billing_tier === 'free' && !local ? tag(tp('abonnements.tier_free'), 'faint') : null,
        c.stable_identifier || local ? null : tag(c.local_to ? tp('machines.account_local_to', { machine: c.local_to }) : 'local', 'faint',
          tp('machines.account_local_tip'))),
      arbitrationSelector(c, manualMsg)),
    manualMsg,
    quotasView,
    fillingLine(c, view),
    // Local providers show live readiness & slots; unmeasured accounts state the fact where
    // gauges stand; a failing reading keeps its warning.
    local ? localStatusBlock(c) : unmeasured
      ? h('div', { class: 'cp-unmeasured', title: tp('machines.quota_unmeasured_tip'), text: tp('machines.quota_unmeasured') })
      : !readable ? h('div', { class: 'agent-meta warn-line', text: tp('machines.quota_unreadable', {
      raison: (c.quota_readable && localizeCause(c.quota_readable.code || (c.quota_readable.reason ? 'read_failed' : null))) || tp('machines.reason_unknown'),
      suite: marker ? tp('machines.quota_last_real', { quand: when(marker.measured_at) }) : '' }) }) : null,
    h('details', { class: 'sp-settings', open: openSettings.has(c.id), ontoggle: (ev) => {
      if (ev.currentTarget.open) openSettings.add(c.id); else openSettings.delete(c.id);
    } },
      h('summary', { text: tp('abonnements.settings') }),
      preferredToolSelector(c, all, manualMsg),
      billingTierChoice(c, all, manualMsg),
      all.find((x) => x.id === c.id) === c
        ? levelModels(c, view, manualMsg) : null,
      weightChoice(c, all, view, manualMsg),
      accountMarks(c, manualMsg),
      attachment(c, all)),
    c.machines.length ? h('div', { class: 'cp-by' }, ...consumers, marker ? h('span', { class: 'faint',
      title: tp('machines.quota_reliability_at', { fiabilite: reliability(marker.reliability), quand: when(marker.measured_at) }),
      text: ` · ${tp('machines.measured', { ago: ago(marker.measured_at) })}` }) : null)
      : h('div', { class: 'cp-by faint', text: tp('machines.account_unused') }));
}

/** Smoothly scrolls to a subscription card on the screen. */
function scrollToCard(cardId) {
  const target = document.getElementById(cardId);
  if (!target) return;
  const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  target.scrollIntoView({ behavior: reduced ? 'auto' : 'smooth', block: 'start' });
}

/** Summary table at the top of Subscriptions: levels (rows) × subscriptions (columns). */
function levelSummaryTable(accounts, view) {
  if (!view || !Array.isArray(view.models)) return null;
  const matrix = levelMatrix(accounts, view.models);
  if (!matrix.columns.length) return null;
  const colStatus = (col) => (col.suspended
    ? { tag: tp('forfaits.suspended_tag'), cls: 'is-suspended' }
    : col.manualOnly
      ? { tag: tp('forfaits.manual_tag'), cls: 'is-manual' }
      : null);
  const colStateClass = (col) => (col.suspended
    ? ' is-suspended is-inactive'
    : col.manualOnly ? ' is-manual is-inactive' : '');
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
    b.addEventListener('click', () => scrollToCard(col.cardId));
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
    b.addEventListener('click', () => scrollToCard(cell.cardId));
    return b;
  };
  return h('section', { class: 'card sp-matrix', 'aria-label': tp('abonnements.matrix_title') },
    h('div', { class: 'sp-matrix-head' },
      h('h2', { class: 'sp-h', text: tp('abonnements.matrix_title') })),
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

/** "Next launch: Google": what the weights lead to, right now, at the standard level. */
function nextLaunch(accounts, view) {
  const next = view && view.next_launch && accounts.find((c) => c.provider === view.next_launch.provider);
  return next && new Set(accounts.map((c) => c.provider)).size > 1
    ? h('p', { class: 'sp-next', title: tp('abonnements.next_tip') }, tp('abonnements.next'), h('b', { text: cardName(next, accounts) })) : null;
}

/**
 * The screen: a card per tool account of the owner. `opts`: the options of `api`
 * (`{delaiMs}`, the timeout of a poll), carried by the 20 s tick only.
 */
export async function loadSubscriptions(opts) {
  const el = $('#view-abonnements');
  let data;
  let view;
  let details;
  try {
    [data, view, details] = await Promise.all([
      api('GET', '/api/v3/machines', undefined, opts),
      // Without it, the cards only lack the models and the curve.
      api('GET', '/api/v3/ui/model-selection/panel', undefined, opts).catch((e) => { if (missedTick(e)) throw e; return null; }),
      // Carries live installation_accounts bindings (local readiness and slot occupancy).
      api('GET', '/api/v3/ui/tool-accounts', undefined, opts).catch((e) => { if (missedTick(e)) throw e; return null; }),
    ]);
  } catch (e) {
    if (missedTick(e)) return; // a missed tick: the view stays, the next one starts again
    if (e.status !== 401) clear(el).appendChild(errorBox(e));
    return;
  }
  // A list being used, or a level waiting for its model: the tick must not close it.
  const busy = el.contains(document.activeElement) && document.activeElement.matches('select');
  if (opts && busy) return;
  const detailAccounts = (details && (details.tool_accounts || details.items)) || [];
  const mergedAccounts = mergeAccountDetails(data.tool_accounts, detailAccounts);
  // Same order as the header ribbon (local -> free -> paid -> backup -> manual -> suspended),
  // for the summary table above and the cards below alike.
  const accounts = orderSubscriptionAccounts(shownAccounts(mergedAccounts));
  const snap = stableSnapshot({ accounts, view, lang: currentAppLanguage() });
  if (opts && subsMounted && snap === lastSubsSnap) return;
  const matrixScroll = el.querySelector('.sp-matrix-wrap')?.scrollLeft;
  const unfolded = !!$('.sp-recent[open]', el);
  el.replaceChildren(h('div', { class: 'machines-page' },
    h('div', { class: 'machines-title' },
      h('div', null, h('h1', { text: tp('nav.abonnements') }),
        h('p', { text: subscriptionsSubtitle({ comptes: accounts.length,
          fournisseurs: new Set(accounts.map((c) => c.provider)).size }) }),
        nextLaunch(accounts, view)),
      h('span', { class: 'machines-update', text: stamp() })),
    levelSummaryTable(accounts, view),
    accounts.length ? h('div', { class: 'accounts-cards' }, accounts.map((c) => cardAccount(c, accounts, view)))
      : h('div', { class: 'empty', text: tp('abonnements.none') }),
    recent(view, unfolded)));
  const wrap = el.querySelector('.sp-matrix-wrap');
  if (wrap && matrixScroll != null) wrap.scrollLeft = matrixScroll;
  lastSubsSnap = snap; subsMounted = true;
}
