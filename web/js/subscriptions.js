/*
 * Agora v2 — the user's interface, subscriptions.js:
 * the "Subscriptions" screen: the tool accounts of the owner — a provider, a plan, an
 * identity (the same account on every machine, or local to one) — their plans as large
 * gauges (each window, its reset), the machines that consume them, their position
 * (when the automatic arbitration picks them) and the attachment of a local
 * account to another one of the same provider. The quotas are read here, once; the
 * Machines screen only names the accounts of each machine.
 *
 * The credits ribbon of the header (plans.js) leads here from its detail sheet.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, ago, api, clear, errorBox, h, parse, span, tag, toolName, when } from './core.js';
import { stamp } from './state.js';
import { tp } from './i18n-pure.js';
import { formatDecimal, formatPercent } from './formats-pure.js';
import { GAUGE_THRESHOLD } from './participants.js';
import { action } from './machines.js';
import { accountMarkToggles, accountPositions, accountQuotaScopes, accountSuspendToggle, gaugeLevel, machineState, reliability,
  subscriptionsSubtitle } from './machines-pure.js';
import { refreshPlans } from './plans.js';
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
const WINDOW = { '5h': 'machines.window_5h', week: 'machines.week' };
const TILE_WINDOW = { '5h': 'machines.window_5h_cap', week: 'machines.week_cap' };

/** "in 2 h 10" / "5 min ago": the deadline of a reset. */
function dueDate(iso) {
  const d = parse(iso);
  if (!d) return null;
  const s = (d.getTime() - Date.now()) / 1000;
  return s > 0 ? tp('machines.due_in', { duree: span(s) }) : tp('machines.past_reset', { ago: ago(iso) });
}

/**
 * A quota window as a large gauge: label, large percentage, bar, reset and its deadline.
 * Source and age of the measure are not repeated per window: once per account, in
 * `cardAccount`; the detail stays on hover.
 */
function tileQuota(q) {
  const amount = q.unit === 'amount';
  const pct = amount ? null : Math.round(q.utilization * 10) / 10;
  const tier = amount ? 'inconnue' : gaugeLevel(pct, GAUGE_THRESHOLD);
  const windowKey = TILE_WINDOW[q.window] || WINDOW[q.window];
  const name = windowKey ? tp(windowKey) : q.window;
  const title = [tp('machines.quota_source', { source: q.source }), tp('machines.quota_reliability', { fiabilite: reliability(q.reliability) }),
    tp('machines.quota_measured', { ago: ago(q.measured_at), quand: when(q.measured_at), par: q.machine ? tp('machines.quota_by', { machine: q.machine }) : '' }),
    q.resets_at ? tp('machines.quota_reset', { quand: when(q.resets_at) }) : null].filter(Boolean).join('\n');
  return h('div', { class: `cp-fen ${tier}`, title: title },
    h('div', { class: 'cp-fen-h' }, h('span', { text: name }),
      h('b', { text: amount ? formatDecimal(q.utilization, 1) : formatPercent(pct, 1) })),
    amount ? null : h('div', { class: 'cp-fen-bar', role: 'img', 'aria-label': tp('machines.quota_used_aria', { nom: name, pct: formatDecimal(pct, 1) }) },
      h('i', { style: `width:${Math.max(0, Math.min(100, pct))}%` })),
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

/**
 * The identity tag of an account: identified by its provider (the same account on all
 * machines), or local to a machine.
 */
function accountIdentity(c) {
  if (c.stable_identifier) {
    return tag(tp('machines.account_identified_tag'), 'op', tp('machines.account_identified_tip'));
  }
  return tag(c.local_to ? tp('machines.account_local_to', { machine: c.local_to }) : 'local', 'faint',
    tp('machines.account_local_tip'));
}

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

/** When Agora takes the subscription on its own: first, after the others, when named. */
function accountPosition(c, msg) {
  return h('span', { class: 'cp-mark-group', role: 'group', 'aria-label': tp('machines.position_title') },
    h('span', { class: 'cp-mark-name', text: tp('machines.position_title') }),
    accountPositions(c).map((p) => {
      const b = h('button', {
        class: p.cssClass,
        type: 'button',
        'aria-pressed': String(p.on),
        'aria-label': p.ariaLabel,
        title: p.tip,
        text: p.label,
      });
      b.addEventListener('click', () => action([b], msg, async () => {
        await api('POST', `/api/v3/ui/tool-accounts/${c.id}/position`, p.body);
        refreshPlans();
      }, loadSubscriptions));
      return b;
    }));
}

/** Suspend or resume the account's provider ("Suspend Claude" / "Claude suspended"). */
function suspendButton(c, msg) {
  const m = accountSuspendToggle(c);
  const b = h('button', {
    class: m.cssClass,
    type: 'button',
    'aria-pressed': String(m.suspended),
    'aria-label': m.ariaLabel,
    title: m.tip,
    text: m.label,
  });
  b.addEventListener('click', () => action([b], msg, async () => {
    await api('POST', `/api/v3/ui/tool-accounts/${c.id}/suspended`, { suspended: m.next });
    refreshPlans();
  }, loadSubscriptions));
  return b;
}

/** The owner's choices on an account: its position, "ZDR yes / no", "supervised". */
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
    accountPosition(c, msg),
    h('span', { class: 'cp-mark-group', role: 'group', 'aria-label': marks.zdrTip, title: marks.zdrTip },
      h('span', { class: 'cp-mark-name', text: 'ZDR' }), marks.zdr.map(button)),
    button(marks.supervised));
}

/**
 * The card of an account: provider, label, plan, identity, suspend toggle, position, data marks,
 * windows as large gauges, machines consuming it, attachments.
 */
function cardAccount(c, all) {
  const choiceMsg = h('div', { class: 'inv-msg', role: 'status' });
  const nonOff = c.quotas.some((q) => !q.official);
  // A single "measured … ago" line per account (not one per quota window): the oldest
  // measure, and the machine that took it.
  const marker = c.quotas.reduce((m, q) => (!m || q.measured_at < m.measured_at ? q : m), null);
  const readable = c.quota_readable && c.quota_readable.state === 'yes';
  const machineEntry = (p, i) => [i ? ', ' : '', h('b', { text: p.machine }),
    p.tools.length ? h('span', { class: 'faint', text: ` (${p.tools.map(toolName).join(', ')})` }) : null,
    p.state !== 'confirmed' ? h('span', { class: 'faint', text: ` — ${machineState(p.state)}` }) : null,
    p.error ? h('span', { class: 'warn-line', title: p.error, text: tp('machines.poste_failed') }) : null];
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
  return h('article', { class: `card cp${c.suspended === true ? ' is-suspended' : ''}` },
    h('div', { class: 'cp-t' },
      h('span', { class: 'cp-logo', 'aria-hidden': 'true', text: (c.provider_label || '?').slice(0, 1).toLocaleUpperCase('fr') }),
      h('b', { class: 'cp-name', text: `${c.provider_label} · ${c.label}` }),
      h('span', { class: 'cp-tags' },
        tag(`${c.plan ? `${c.plan} · ` : ''}${c.type === 'api' ? 'API' : tp('machines.subscription')}`),
        accountIdentity(c),
        // The label itself says what it is (readable without hover, so also on mobile); the
        // detail stays in a tooltip.
        nonOff ? tag(tp('machines.unofficial_measure'), 'nonoff', tp('machines.unofficial_measure_tip')) : null,
        suspendButton(c, choiceMsg)),
      marker ? h('span', { class: 'cp-age',
        title: tp('machines.quota_reliability_at', { fiabilite: reliability(marker.reliability), quand: when(marker.measured_at) }),
        text: `${marker.machine ? `${marker.machine} · ` : ''}${tp('machines.measured', { ago: ago(marker.measured_at) })}` }) : null),
    accountMarks(c, choiceMsg),
    choiceMsg,
    quotasView,
    !readable ? h('div', { class: 'agent-meta warn-line', text: tp('machines.quota_unreadable', {
      raison: (c.quota_readable && c.quota_readable.reason) || tp('machines.reason_unknown'),
      suite: marker ? tp('machines.quota_last_real', { quand: when(marker.measured_at) }) : '' }) }) : null,
    c.machines.length ? h('div', { class: 'cp-by' }, ...consumers)
      : h('div', { class: 'cp-by faint', text: tp('machines.account_unused') }),
    attachment(c, all));
}

/**
 * The screen: a card per tool account of the owner. `opts`: the options of `api`
 * (`{delaiMs}`, the timeout of a poll), carried by the 20 s tick only.
 */
export async function loadSubscriptions(opts) {
  const el = $('#view-abonnements');
  let data;
  try {
    data = await api('GET', '/api/v3/machines', undefined, opts);
  } catch (e) {
    if (missedTick(e)) return; // a missed tick: the view stays, the next one starts again
    if (e.status !== 401) clear(el).appendChild(errorBox(e));
    return;
  }
  const accounts = data.tool_accounts || [];
  el.replaceChildren(h('div', { class: 'machines-page' },
    h('div', { class: 'machines-title' },
      h('div', null, h('h1', { text: tp('nav.abonnements') }),
        h('p', { text: subscriptionsSubtitle({ comptes: accounts.length,
          fournisseurs: new Set(accounts.map((c) => c.provider)).size }) })),
      h('span', { class: 'machines-update', text: stamp() })),
    accounts.length ? h('div', { class: 'accounts-cards' }, accounts.map((c) => cardAccount(c, accounts)))
      : h('div', { class: 'empty', text: tp('abonnements.none') })));
}
