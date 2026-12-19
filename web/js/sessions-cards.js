/*
 * Odea v2 — sessions-cards.js:
 * the three-column overview ("At work", "On standby", "To clean up") and individual session
 * cards of the Sessions screen.
 *
 * Native ES module, no build tool; imported by sessions.js.
 */

import { tn, tp } from './i18n-pure.js';
import { ago, modelBadge, h, doSessionName, svgIcon, viewText } from './core.js';
import { formatAgentAddress } from './agent-address-pure.js';
import { threadAAddStrip, terminateStrip, menuButton, endEffect, openThreadWith } from './session-actions.js';
import { blockedText } from './core-pure.js';
import { sessionAnswerLine } from './session-answer-pure.js';
import { activityOf, activitySession } from './activity.js';
import { duration, kTokens, shortTool, stateText, tokensPerHourText, tokensTitle,
  totalTokensPerHour } from './activity-pure.js';
import { flattenByThread, cleanButton, shownState, selectionEffect, groupByRepo, groupByThread,
  limitTo, sessionUsageText, sessionUsageTitle } from './sessions-pure.js';
import { CAUSE, V2_STATE, allSlot, contextMarker, dotted, gauges, nameTitle, repo, ring,
  sessionSlot, tags, waitingLine } from './sessions-shared.js';

const ICONS = {
  nettoyer: 'M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13',
  travail: 'M3 12h4l3-7 4 14 3-7h4',
  veille: 'M12 3a9 9 0 1 0 9 9 7 7 0 0 1-9-9z',
};

function icon(name) {
  return svgIcon(ICONS[name], { viewBox: '0 0 24 24', className: 'ss-ic-svg' });
}

/**
 * Creates the three-column and session-card renderers bound to the Sessions screen controller.
 */
export function createSessionCards(ctx) {
  function columns(rank) {
    const total = kTokens(totalTokensPerHour(rank.travail.map((s) => activitySession(s.id)).filter(Boolean)));
    const of = {
      travail: () => column('travail', tp('ss.col_work'), [String(rank.travail.length), total ? `${total} tokens / h` : null]
        .filter(Boolean).join(' · '), tp('ss.stat_working_tip'), rank.travail, () => workBody(rank.travail)),
      veille: () => column('veille', tp('ss.col_idle'), String(rank.veille.length), tp('ss.col_idle_sub'),
        rank.veille, () => eveBody(rank.veille), h('div', { class: 'ss-col-actions' }, ctx.getSilentOnes().bouton)),
      nettoyer: () => column('nettoyer', tp('ss.col_end'), String(rank.nettoyer.length), tp('ss.col_end_sub'),
        rank.nettoyer.map((x) => x.s), () => cleanBody(rank.nettoyer), batchEnd(rank.nettoyer.map((x) => x.s))),
    };
    const oneColumn = ctx.getOneColumn();
    if (oneColumn) return h('div', { class: 'ss-cols is-one' }, of[oneColumn]());
    return h('div', { class: 'ss-cols' }, Object.values(of).map((f) => f()));
  }

  function column(id, title, n, tip, sessions, body, actionsList) {
    const { box } = allSlot(sessions, tp('ss.select_group', { titre: title }), ctx);
    return h('section', { class: `ss-col surface ${id}${sessions.length === 0 ? ' is-empty' : ''}`, 'aria-label': title },
      h('div', { class: 'ss-col-h', title: tip }, box, h('span', { class: 'ss-ic' }, icon(id)), h('h2', { text: title }),
        h('span', { class: 'ss-col-n', text: n }), sessions.length ? actionsList || null : null),
      sessions.length ? body() : h('div', { class: 'ss-empty', text: id === 'nettoyer' ? tp('ss.empty_end')
        : id === 'travail' ? tp('ss.empty_work') : tp('ss.empty_idle') }));
  }

  /** The first sessions of a column; all of them when it is the only one shown. */
  function limited(items, id) {
    return limitTo(items, ctx.columnMax(), !!ctx.getOneColumn() || ctx.expanded.has(id));
  }

  function othersMore(id, remainder) {
    if (ctx.getOneColumn()) return null;
    if (ctx.expanded.has(id)) {
      return h('button', { class: 'ss-more', type: 'button', text: tp('ss.collapse'), onclick: () => { ctx.expanded.delete(id); ctx.render(); } });
    }
    return remainder ? h('button', { class: 'ss-more', type: 'button', text: tn('ss.plus_more', remainder),
      onclick: () => { ctx.expanded.add(id); ctx.render(); } }) : null;
  }

  function cleanBody(items) {
    const { visibles: visible, reste: remainder } = limited(items, 'nettoyer');
    return h('div', { class: 'ss-col-l' },
      visible.map(({ s, raison: cause }) => card(s, {
        under: [h('b', { class: cause === 'injoignable' ? 'ss-cause w' : 'ss-cause', text: CAUSE[cause] }),
          formatAgentAddress(s, { includeMachine: ctx.getManyMachines(), includeId: false })
            || (ctx.getManyMachines() ? s.machine || tp('ss.no_host') : null),
          // "seen" = the last sign of life, as in Network.
          cause === 'injoignable' ? blockedText(s) || viewText(s) : null],
        end: oneEnd(s),
      })),
      othersMore('nettoyer', remainder));
  }

  /**
   * one card per session, in the order of the thread it writes in (or by context, if the sort
   * says so): name and tokens of the hour; repository · thread · tool; the machine's state, its
   * detail and since when; the share of the hour worked. Without measured activity, Odea's
   * state (mid-turn, busy, or the age of the last activity).
   */
  function workBody(sessions) {
    const setView = ctx.getSetView();
    const flat = flattenByThread(groupByThread(sessions, setView && setView.window ? setView.window.threads : null));
    if (ctx.getSortBy() === 'contexte') flat.sort((a, b) => sessions.indexOf(a.s) - sessions.indexOf(b.s));
    return h('div', { class: 'ss-col-l' }, flat.map(({ s, fil: thread }) => {
      const a = activitySession(s.id);
      const tokens = a ? tokensPerHourText(a) : null;
      return card(s, {
        figure: tokens && tokens !== '—' ? h('span', { class: 'ss-tokens', title: tokensTitle(a), text: tokens }) : null,
        under: [repo(s),
          thread ? h('a', { href: `/threads/${thread.id}`, title: `#${thread.id} ${thread.subject}`, text: thread.subject || tp('ss.thread_n', { id: thread.id }) }) : null,
          formatAgentAddress(s, { includeMachine: ctx.getManyMachines(), includeId: false })
            || shortTool(s.tool || s.agent_type || (a && a.tool))],
        state: workState(s),
      });
    }));
  }

  function workState(s) {
    const l = activityOf(s.id);
    if (l) {
      const next = [l.detail, l.depuisS != null ? tp('ss.for_dur', { d: duration(l.depuisS) }) : null].filter(Boolean);
      return h('div', { class: 'ss-act-e', title: stateText(l) },
        h('i', { class: `act-p ${l.etat}`, 'aria-hidden': 'true' }), h('b', { text: l.libelle }),
        next.length ? ` · ${next.join(' · ')}` : null);
    }
    const e = shownState(s);
    const act = s.last_activity || {};
    return h('div', { class: 'ss-act-e inconnue', title: tp('ss.state_agora_tip') },
      h('i', { class: 'act-p', 'aria-hidden': 'true' }),
      e === 'tour' || e === 'occupee' ? V2_STATE[e] : tp('ss.active_ago', { ago: act.at ? ago(act.at) : '—' }));
  }

  function eveBody(sessions) {
    // by repository, unless the sort says by context.
    const byContext = ctx.getSortBy() === 'contexte';
    const flat = byContext ? sessions.map((s) => ({ depot: null, s }))
      : groupByRepo(sessions).flatMap((g) => g.sessions.map((s) => ({ depot: g.depot, s })));
    const { visibles: visible, reste: remainder } = limited(flat, 'veille');
    const out = [];
    let current;
    for (const { depot: d, s } of visible) {
      if (!byContext && d !== current) { out.push(h('div', { class: 'ss-repo-t', text: d || tp('ss.no_repo') })); current = d; }
      const act = s.last_activity || {};
      out.push(card(s, { under: [byContext ? repo(s) : null,
        formatAgentAddress(s, { includeMachine: ctx.getManyMachines(), includeId: false })
          || (ctx.getManyMachines() ? s.machine : null),
        act.at ? ago(act.at) : '—'] }));
    }
    return h('div', { class: 'ss-col-l' }, out, othersMore('veille', remainder));
  }

  /**
   * A session as a card: box, ring, name and grey line, ⋯ menu; below, its state, its
   * exceptions as tags, its model and gauges, its actions. What is not measured is not shown.
   */
  function card(s, { under, figure = null, state = null, end = null }) {
    // Cumulative tokens and estimated API cost, kept apart from the per-hour figure.
    const usageText = sessionUsageText(s);
    const usage = usageText ? h('span', { class: 'ss-tokens ss-usage', title: sessionUsageTitle(s), text: usageText }) : null;
    return h('div', { class: `ss-s st-${shownState(s)}` + (ctx.selected.has(s.id) ? ' sel' : '') + (ctx.checkable(s) ? '' : ' fige'),
      dataset: { id: String(s.id) } },
    sessionSlot(s, ctx),
    ring(s),
    h('div', { class: 'ss-s-t' },
      h('div', { class: 'ss-s-h' }, h('b', { class: 'ss-name', title: nameTitle(s) }, doSessionName(s), contextMarker(s)), figure || usage),
      h('small', {}, dotted(under))),
    menuButton(doSessionName(s), () => ctx.actionsList(s)),
    h('div', { class: 'ss-s-b' },
      state,
      sessionAnswerLine(s.answer) ? h('div', { class: 'ss-blocked', text: sessionAnswerLine(s.answer) }) : null,
      waitingLine(s),
      tags(s, true, ctx.endRequested),
      h('div', { class: 'ss-meta' }, gauges(s)),
      h('div', { class: 'ss-foot' }, quickActions(s), modelBadge(s.model, s.effort, s), end)));
  }

  function quickActions(s) {
    if (!s || s.ended_at || shownState(s) === 'injoignable') return null;
    return h('div', { class: 'ss-actions-quick' },
      h('button', {
        type: 'button', class: 'ss-action-link',
        text: tp('ss.quick_new_thread'),
        title: tp('ss.quick_new_tip', { nom: doSessionName(s) }),
        onclick: () => /** @type {(s: Parameters<typeof openThreadWith>[0], open?: unknown, opts?: unknown) => Promise<void>} */ (openThreadWith)(s, ctx.openStrip, { fermer: ctx.closeStrip }),
      }),
      h('button', {
        type: 'button', class: 'ss-action-link',
        text: tp('ss.quick_add_thread'),
        title: tp('ss.quick_add_tip', { nom: doSessionName(s) }),
        onclick: () => ctx.openStrip(threadAAddStrip(s, { fermer: ctx.closeStrip, apres: ctx.reread })),
      }));
  }

  // -- end from To clean up ("End" on one card: phones only, CSS) --

  /**
   * "End the N" of the group: the strip of all sessions of the group (the effect of each),
   * only the endable ones leave.
   */
  function batchEnd(sessions) {
    if (!sessions.length) return null;
    const b = cleanButton(sessions.map((s) => endEffect(s).mode));
    return h('div', { class: 'ss-col-actions ss-end-batch' },
      h('button', { class: 'btn danger ss-end-batch-b', type: 'button', text: b.libelle,
        disabled: !!ctx.getStripEl() || b.desactive,
        title: b.desactive ? tp('ss.group_none_endable') : null,
        onclick: () => ctx.openStrip(terminateStrip(sessions, { fermer: ctx.closeStrip, apres: ctx.afterEnd,
          complement: selectionEffect(sessions.map((s) => endEffect(s).mode)) + '.' })) }));
  }

  /** "End" on the card of a session to clean up that can be. */
  function oneEnd(s) {
    if (!endEffect(s).actif || ctx.endRequested(s)) return null;
    return h('button', { class: 'btn danger ss-end-one', type: 'button', text: tp('ss.end_btn'),
      'aria-label': tp('ss.end_aria', { nom: doSessionName(s) }), disabled: !!ctx.getStripEl(),
      onclick: () => ctx.openStrip(terminateStrip([s], { fermer: ctx.closeStrip, apres: ctx.afterEnd })) });
  }

  return { columns };
}
