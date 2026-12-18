/*
 * Odea v2 — the user's interface, network-tips.js:
 * the hover tooltip of the Network view (node or line): sessions, threads, humans, links.
 * Owner of the tooltip element; one tooltip at a time.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, ago, agoView, appendAll, clear, doSessionName, h, sessionAddress, sessionState, statePill, textPresence, toolLabel } from './core.js';
import { armedWakeup, livelinessState, sessionFactsText } from './network-pure.js';
import { clockIcon } from './wakeups-display.js';
import { fmtNum, periodLabel, threadLiveliness } from './network.js';
import { formatAgentAddress } from './agent-address-pure.js';
import { graph } from './network-graph.js';
import { humLabel } from './network-names.js';
import { humanDrawnThreads, recentMin, relayedText, sessionDrawnThreads } from './network-facts.js';
import { humanLastMessageText, humanPresenceLine } from './human-presence-pure.js';
import { localizeServerText, tn, tp } from './i18n-pure.js';
import { sessionAnswerLine } from './session-answer-pure.js';
import { teamLabel, who } from './share-pure.js';
import { wakeupTip } from './wakeups-display-pure.js';

// -- hover tooltip (node or line) --------------------------------------

function showTip(kids) {
  const tip = $('#gtip');
  tip.hidden = false;
  clear(tip);
  appendAll(tip, kids);
}

export function hideTip() { $('#gtip').hidden = true; }

/** The tooltip near point (cx, cy), within the graph frame. */
export function placeTip(cx, cy) {
  const wrap = $('#graph-wrap');
  const tip = $('#gtip');
  const r = wrap.getBoundingClientRect();
  let x = cx - r.left + 16, y = cy - r.top + 16;
  const tw = tip.offsetWidth || 220, th = tip.offsetHeight || 80;
  if (x + tw > r.width - 8) x = cx - r.left - tw - 14;
  if (y + th > r.height - 8) y = cy - r.top - th - 14;
  tip.style.left = `${Math.max(6, x)}px`;
  tip.style.top = `${Math.max(6, y)}px`;
}

export function showTipNode(n, inFinger = false) {
  if (n.fil) {
    const t = n.fil;
    // the graph name before the participant code, which alone says nothing; code alone if
    // the session is no longer in the window.
    const shares = (t.sessions || []).map((p) => {
      const v = graph.byCode.get(p.code);
      return h('span', {
        text: `${v ? doSessionName(v.s) : p.code} — ${tn('net.n_msgs', p.messages)}` });
    });
    const V = threadLiveliness(t);
    const state = livelinessState(V);
    const LABEL = { actif: tp('net.th_active'), pause: tp('ss.paused'), eteint: tp('net.th_idle') };
    return showTip([
      h('div', { class: 'tt-name', text: t.subject }),
      armedWakeup(t) ? h('div', { class: 'tt-wakeup' }, clockIcon(), wakeupTip(armedWakeup(t))) : null,
      h('div', { class: 'tt-ident',
        text: t.sharing ? tp('net.tip_team_thread', { eq: teamLabel(t.sharing) })
          + (t.sharing.visibility === 'participants' ? tp('net.tip_1to1_liaisons') : '') + ` · #${t.id}`
          : tp('net.tip_personal_thread', { id: t.id }) }),
      h('div', { class: 'tt-state' },
        h('span', { class: 'st ' + (state === 'actif' ? 'frais' : state === 'pause' ? 'tiede' : 'froid'),
                    text: LABEL[state] + (t.state !== 'open' ? tp('net.th_closed_part') : '') }),
        tp('net.liveliness_part', { pct: Math.round(V * 100) }),
        ` · ${tp('net.msgs_total', { n: fmtNum(t.messages_total) })} · ${tp('net.tip_last_ago', { ago: ago(t.last_activity_at) })}`),
      shares.length ? h('div', { class: 'tt-sess' }, shares) : null,
      (t.humans || []).length ? h('div', { class: 'tt-sess' },
        t.humans.map((x) => h('span', {
          text: `${x.name} · ${x.guest ? tp('net.guest') : tp('net.human_one')} — ${tn('net.n_msgs', x.messages)}` }))) : null,
      (t.external || []).length ? h('div', { class: 'tt-sess' },
        t.external.map((x) => h('span', {
          text: `${who(x)} · ${tp('net.external')} — ${tn('net.n_msgs', x.messages)}` }))) : null,
      h('div', { class: 'tt-facts',
        text: tp('net.msgs_on_period', { msgs: tn('net.n_msgs', t.messages), periode: periodLabel() })
          + (t.recent ? ` (${tp('net.n_in_min', { n: t.recent, min: recentMin() })})` : '')
          + tp('net.tip_click_dblclick') }),
    ]);
  }
  // A human: the graph label, handle and machine, then their volumes: never a session state
  // or pulse.
  if (n.humain && n.invite) {
    // a code gateway guest
    const x = n.humain;
    const t = (graph.nodes.get('t:' + x.thread_id) || {}).fil;
    return showTip([
      h('div', { class: 'tt-name', text: `${x.display_name || humLabel(x)} · ${tp('net.guest')}` }),
      h('div', { class: 'tt-state', text: tp('net.tip_guest_state')
        + (x.active ? '' : tp('net.tip_guest_closed')) }),
      h('div', { class: 'tt-ident', text: t ? tp('net.tip_thread_subj', { id: x.thread_id, sujet: t.subject }) : tp('net.tip_thread_id', { id: x.thread_id }) }),
      h('div', { class: 'tt-facts', text: tp('net.msgs_on_period', { msgs: tn('net.n_msgs', x.messages || 0), periode: periodLabel() }) }),
    ]);
  }
  if (n.humain && n.teammate) {
    const x = n.humain;
    const teamNames = (n.teams || []).map((t) => teamLabel({ team: t })).filter(Boolean).join(', ');
    const presLine = humanPresenceLine(n.presence);
    const lastMsgText = humanLastMessageText(n.last_message_at, n.last_message_since_s, { includeEmpty: true });
    return showTip([
      h('div', { class: 'tt-name', text: x.display_name || humLabel(x) }),
      h('div', { class: 'tt-ident', text: tp('net.teammate_tip', { name: x.display_name || x.name }) }),
      teamNames ? h('div', { class: 'tt-state', text: teamNames }) : null,
      presLine ? h('div', { class: `tt-state tt-presence tt-presence-${presLine.etat}`, text: presLine.texte }) : null,
      lastMsgText ? h('div', { class: 'tt-facts', text: lastMsgText }) : null,
    ]);
  }
  if (n.humain) {
    const x = n.humain;
    const threads = humanDrawnThreads(x);
    return showTip([
      h('div', { class: 'tt-name', text: humLabel(x) }),
      h('div', { class: 'tt-ident', text: tp('net.tip_human_ident', { handle: x.handle, machine: x.machine }) }),
      h('div', { class: 'tt-state', text: tp('net.tip_human_state') }),
      h('div', { class: 'tt-facts',
        text: `${tp('net.msgs_on_period', { msgs: tn('net.n_msgs', x.messages || 0), periode: periodLabel() })} · ${tn('net.n_threads', threads)}` }),
    ]);
  }
  // A ball = a session of the period: its name (role else code) and repository, its address
  // `handle#code` and tool, its drawn state, declared presence, context gauge, what would
  // prevent waking it; then the gesture.
  const s = n.sess;
  // a "N ended" ball (long period): its repository, volumes, and where to find each.
  if (s.agrege) {
    return showTip([
      h('div', { class: 'tt-name', text: tn('net.tip_agg_title', s.agrege.n) }),
      h('div', { class: 'tt-ident', text: s.repo ? tp('net.tip_repo', { repo: s.repo }) : tp('ss.no_repo') }),
      h('div', { class: 'tt-state', text: tp('net.tip_agg_state') }),
      h('div', { class: 'tt-facts',
        text: `${tp('net.msgs_on_period', { msgs: tn('net.n_msgs', s.messages), periode: periodLabel() })} · ${tn('net.tip_drawn_threads', sessionDrawnThreads(s))}`
          + tp('net.tip_click_sessions') }),
    ]);
  }
  // an individual session has its card (opened on hover, it says everything the tooltip
  // said): with a mouse, no duplicate tooltip. With a finger there is no hover, hence no
  // open card: the tooltip stays.
  if (!inFinger) { hideTip(); return; }
  showTip([h('div', { class: 'tt-name', text: doSessionName(s) }), ...detailsSession(s)]);
}

/**
 * the body of a session: address and tool, liaison, state and presence, waiting, warning,
 * handoff, period facts. Built for the `.gl-plus` block of the open card and for the touch
 * tooltip.
 */
export function detailsSession(s) {
  const view = agoView(s);
  const state = sessionState(s);
  return [
    h('div', { class: 'tt-ident', text: formatAgentAddress(s, { shortModel: false }) || [sessionAddress(s), toolLabel(s)].filter(Boolean).join(' · ') }),
    // the session holds an availability.
    (s.liaisons || []).length ? h('div', { class: 'tt-ident',
      text: tp('net.liaison_prefix', { eq: s.liaisons.map((t) => teamLabel({ team: t })).join(', ') }) }) : null,
    h('div', { class: 'tt-state' }, statePill(state),
      textPresence(s) ? ` · ${textPresence(s)}` : '',
      view && s.state !== 'ended' ? ` · ${view}` : ''),
    // one state, its reason: a session that will not answer for now says why (#895).
    sessionAnswerLine(s.answer) ? h('div', { class: 'tt-ident', text: sessionAnswerLine(s.answer) }) : null,
    // what can be expected from the tool, in plain words.
    s.waiting ? h('div', { class: 'tt-waiting', text: s.waiting }) : null,
    s.warning ? h('div', { class: 'tt-warn', text: localizeServerText(s.warning) }) : null,
    // the discreet trace of a handoff chain.
    s.handed_off ? h('div', { class: 'tt-ident', text: relayedText(s) }) : null,
    h('div', { class: 'tt-facts', text: sessionFactsText(s, periodLabel(), recentMin(), sessionDrawnThreads(s)) }),
  ];
}

export function showTipLink(l) {
  const A = l.source;
  const who = A.sess ? doSessionName(A.sess)
    : A.humain ? humLabel(A.humain) : String(A.id);
  showTip([
    h('div', { class: 'tt-name', text: tp('net.tip_link_spoke', { qui: who, id: l.__tid }) }),
    h('div', { class: 'tt-ident',
      text: l.membre ? tp('net.tip_link_member', { periode: periodLabel() })
        : tp('net.msgs_on_period', { msgs: tn('net.n_msgs', l.msgs || 0), periode: periodLabel() })
          + (l.recents ? ` (${tp('net.n_in_min', { n: l.recents, min: recentMin() })})` : '')
          + tp('net.tip_link_membership') }),
    h('div', { class: 'tt-facts', text: tp('net.tip_click_thread') }),
  ]);
}
