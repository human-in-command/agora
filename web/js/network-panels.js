// typecheck-ceiling: 1
/*
 * Odea v2 — the user's interface, network-panels.js:
 * right drawer panels, sharing cockpit (Layers / Shared threads), thread and session detail
 * sheets, thread state diamond, and the sessions presence table drawer.
 *
 * Imports `network-palette.js` and `network-timeline.js`; never imports `network.js`,
 * `network-scene.js` or `network-monitor.js`.
 */

import { localizeServerText, tn, tp } from './i18n-pure.js';
import {
  $, sessionAddress, ageS, ago, agoView, all, appendAll, modelBadge, clear, errorBox,
  ORDER_STATE, SESSION_STATE, sessionState, h, lifeAgeS, now, navigate, identText,
  doSessionName, statePill, statePoint, textPresence, THREAD_STATE, toolName, when,
} from './core.js';
import { measuresText } from './participants.js';
import { networkWakeupPictogram } from './wakeups-display.js';
import { wakeupTip } from './wakeups-display-pure.js';
import { blockedText } from './core-pure.js';
import { hasActiveSharing, sharedThreadsList, teamLabel, who } from './share-pure.js';
import { cockpitHandleSummary, selectCockpitTab, toggleCockpit, writeCockpitTab } from './network-cockpit-pure.js';
import { livelinessState, listedSessions, replaySlice } from './network-pure.js';
import { formatAgentAddress } from './agent-address-pure.js';
import {
  threadAAddStrip, handoffNoteStrip, handoffStrip, renameStrip, terminateStrip, menuButton,
  endEffect, openThreads, sessionItems, readSessions, forgetSessions, endText,
} from './session-actions.js';
import { agentColor, fmtNum } from './network-palette.js';
import { replayCut } from './network-timeline.js';
import { hibernatedBadge, showsHibernatedBadge } from './warm-hibernate-pure.js';
import { sessionAnswerLine } from './session-answer-pure.js';

const NS_SVG = 'http://www.w3.org/2000/svg';

// -- shared activity -----------------------------------------------------------------------

/** "Team" (or "1-1") before the subject of a shared thread; null otherwise. */
function sharingMark(t) {
  if (!t.sharing) return null;
  const one = t.sharing.visibility === 'participants';
  return h('span', { class: 'tscope' + (one ? ' cache' : ''), text: one ? '1-1' : tp('threads.tag_team'),
    title: tp('net.shared_thread_tip', { eq: teamLabel(t.sharing) }) + (one ? tp('net.shared_1to1_tip') : '') });
}

/**
 * "liaison · Essai › Recette": the hover line of a session holding an availability; ''
 * otherwise.
 */
function liaisonText(s) {
  return (s.liaisons || []).length ? `\n${tp('net.liaison_prefix', { eq: s.liaisons.map((t) => teamLabel({ team: t })).join(', ') })}` : '';
}

function layersGlyph() {
  const svg = document.createElementNS(NS_SVG, 'svg');
  svg.setAttribute('class', 'ov-cockpit-ic');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '1.9');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('aria-hidden', 'true');
  const poly = document.createElementNS(NS_SVG, 'polygon');
  poly.setAttribute('points', '12 3 21 8 12 13 3 8 12 3');
  const l1 = document.createElementNS(NS_SVG, 'polyline');
  l1.setAttribute('points', '3 12.5 12 17.5 21 12.5');
  const l2 = document.createElementNS(NS_SVG, 'polyline');
  l2.setAttribute('points', '3 17 12 22 21 17');
  svg.append(poly, l1, l2);
  return svg;
}

/**
 * Right-hand collapsible sharing cockpit (Layers / Shared threads): rendered ONLY when
 * `hasActiveSharing(ov)` is true so solo users keep an uncluttered Network view.
 */
export function renderSharingDock(ov, ctx) {
  const dock = $('#ov-sharing-dock');
  if (!dock) return;
  if (!hasActiveSharing(ov)) {
    dock.hidden = true;
    delete dock.dataset.open;
    clear(dock);
    return;
  }
  const cockpitState = ctx.getCockpitState();
  const networkLayers = ctx.getNetworkLayers();
  dock.hidden = false;
  dock.dataset.open = cockpitState.open ? 'true' : 'false';
  dock.setAttribute('aria-label', tp('net.cockpit_aria'));

  const sharedThreads = sharedThreadsList(ov);
  const summary = cockpitHandleSummary(networkLayers, sharedThreads.length);

  const handle = h('button', {
    class: 'ov-cockpit-handle',
    type: 'button',
    hidden: cockpitState.open,
    'aria-expanded': cockpitState.open ? 'true' : 'false',
    'aria-controls': 'ov-cockpit-panel',
    'aria-label': tp('net.cockpit_open_tip'),
    title: tp('net.cockpit_open_tip'),
    onclick: () => {
      ctx.setCockpitState(toggleCockpit(ctx.getCockpitState()));
      renderSharingDock(ctx.filteredOverview(), ctx);
      const closeBtn = $('#ov-sharing-dock .ov-cockpit-collapse');
      if (closeBtn) closeBtn.focus();
    },
  },
    h('span', { class: 'ov-cockpit-chev', 'aria-hidden': 'true', text: '‹' }),
    layersGlyph(),
    summary.sharedCount > 0 ? h('span', { class: 'ov-cockpit-count', text: String(summary.sharedCount) }) : null,
    summary.filteredLayers > 0 ? h('span', { class: 'ov-cockpit-dot', 'aria-hidden': 'true' }) : null);

  const layerRow = (key, label, cls) => {
    const input = h('input', {
      type: 'checkbox',
      class: 'ov-layer-input',
      onchange: (ev) => ctx.setNetworkLayer(key, ev.target.checked),
    });
    input.checked = Boolean(networkLayers[key]);
    return h('label', { class: 'ov-layer-row' + (cls ? ` ${cls}` : '') },
      h('span', { class: 'ov-layer-lbl', text: label }),
      input,
      h('span', { class: 'ov-switch', 'aria-hidden': 'true' }));
  };
  const layersBody = h('div', { class: 'ov-layers-list' },
    layerRow('projects', tp('net.layer_projects')),
    layerRow('teams', tp('net.layer_teams'), 'is-team'),
    layerRow('organization', tp('net.layer_org'), 'is-org'),
    layerRow('sharedOnly', tp('net.layer_shared_only')));

  const threadsBody = sharedThreads.length
    ? h('div', { class: 'ov-st-list' }, sharedThreads.map((th) => {
      const isOneToOne = th.visibility === 'participants';
      return h('button', {
        class: 'ov-st-row',
        type: 'button',
        title: th.teamLabel ? `${th.subject} · ${th.teamLabel}` : th.subject,
        onclick: () => navigate(`/threads/${th.id}`),
        onmouseenter: () => ctx.hlThread(th.id),
        onmouseleave: () => ctx.hlThread(null),
      },
        h('span', { class: 'ov-st-icon', 'aria-hidden': 'true' }),
        h('span', { class: 'ov-st-subj', text: th.subject }),
        h('span', { class: 'ov-st-badge' + (isOneToOne ? ' is-private' : ''),
          text: isOneToOne ? '1-1' : tp('threads.tag_team') }));
    }))
    : h('div', { class: 'ov-st-empty', text: tp('net.shared_threads_empty') });

  const makeTab = (id, label, extras = []) => {
    const active = cockpitState.tab === id;
    return h('button', {
      class: 'ov-cockpit-tab' + (active ? ' on' : ''),
      type: 'button',
      role: 'tab',
      'aria-selected': active ? 'true' : 'false',
      dataset: { tab: id },
      onclick: () => {
        const nextState = selectCockpitTab(ctx.getCockpitState(), id);
        ctx.setCockpitState(nextState);
        writeCockpitTab(typeof localStorage === 'undefined' ? null : localStorage, nextState.tab);
        renderSharingDock(ctx.filteredOverview(), ctx);
      },
    }, label, ...extras);
  };

  const tabs = h('div', { class: 'ov-cockpit-tabs', role: 'tablist', 'aria-label': tp('net.cockpit_aria') },
    makeTab('layers', tp('net.layers_title'),
      summary.filteredLayers > 0 ? [h('span', { class: 'ov-cockpit-dot', 'aria-hidden': 'true' })] : []),
    makeTab('shared', tp('net.cockpit_tab_shared'),
      summary.sharedCount > 0
        ? [h('span', { class: 'ov-cockpit-tab-count', text: `· ${summary.sharedCount}` })] : []));

  const collapseBtn = h('button', {
    class: 'ov-cockpit-collapse',
    type: 'button',
    'aria-label': tp('net.cockpit_close_tip'),
    title: tp('net.cockpit_close_tip'),
    text: '›',
    onclick: () => ctx.collapseSharingCockpit(true),
  });

  const panel = h('section', {
    class: 'ov-share-card ov-cockpit-panel',
    id: 'ov-cockpit-panel',
    hidden: !cockpitState.open,
    onkeydown: (ev) => {
      if (ev.key === 'Escape') {
        ev.stopPropagation();
        ctx.collapseSharingCockpit(true);
      }
    },
  },
    collapseBtn,
    tabs,
    h('div', { class: 'ov-cockpit-body', role: 'tabpanel' },
      cockpitState.tab === 'shared' ? threadsBody : layersBody));

  appendAll(clear(dock), [handle, panel]);
}

/**
 * The Sessions panel: a 28 px line per session speaking (or listening) over the period, bar
 * at maximum, silent ones at the bottom without bar. Humans have their own line on top.
 */
export function renderOvSessions(w, ctx) {
  clear($('#ov-sess-sub')).append(tp('net.msgs_period_sub', { periode: ctx.periodLabel() }));
  const list = $('#ov-sess-list');
  clear(list);
  const humans = w.humans || [];
  const { sessions, cachees: hidden } = listedSessions(w, replaySlice(w, replayCut(), now()), ctx.getShowTerminated());
  const filter = ctx.terminatedFilter(hidden, sessions.some((s) => s.state === 'ended'), 'link ov-ended');
  if (filter) list.appendChild(filter);
  if (!sessions.length && !humans.length) {
    list.appendChild(h('div', { class: 'empty',
      text: tp('net.no_sess_period') }));
    return;
  }
  const max = Math.max(1, ...sessions.map((s) => s.messages),
                       ...humans.map((x) => x.messages || 0));
  for (const x of humans) {
    const threads = (x.threads || []).length;
    const nf = tn('net.n_threads', threads);
    list.appendChild(h('div', {
      class: 'ov-srow humain', dataset: { hum: x.handle },
      title: `${tp('net.human_handle_tip', { handle: x.handle })}\n` +
             `${tp('net.msgs_on_period', { msgs: tn('net.n_msgs', x.messages || 0), periode: ctx.periodLabel() })} · ${nf}` +
             (x.recent ? `\n${ctx.recentsText(x.recent)}` : ''),
      onmouseenter: () => ctx.humanHl(x.handle), onmouseleave: () => ctx.humanHl(null),
    },
      h('span', { class: 'hm-glyph', 'aria-hidden': 'true', text: '⊙' }),
      h('span', { class: 'nm' },
        h('span', { class: 'rp human-name', text: ctx.humLabel(x) }),
        ctx.recentsMark(x.recent)),
      h('span', { class: 'vbar' },
        h('i', { style: `width:${Math.round(((x.messages || 0) / max) * 100)}%` })),
      h('span', { class: 'n', text: String(x.messages || 0) }),
      h('span', { class: 'f', text: nf })));
  }
  for (const s of sessions) {
    const nf = tn('net.n_threads', s.threads.length);
    list.appendChild(h('div', {
      class: 'ov-srow clic', dataset: { code: s.code },
      onclick: () => ctx.openOvSessionSheet(s.session_id),
      title: `${formatAgentAddress(s, { shortModel: false }) || sessionAddress(s)} — ${showsHibernatedBadge(s) ? hibernatedBadge(s).tip : SESSION_STATE[sessionState(s)]}` + liaisonText(s) +
             (sessionAnswerLine(s.answer) ? `\n${sessionAnswerLine(s.answer)}` : '') +
             (blockedText(s) ? `\n${blockedText(s)}` : '') +
             (textPresence(s) ? `\n${textPresence(s)}` : '') +
             (s.metrics ? `\n${measuresText(s.metrics)}` : '') +
             (s.warning ? `\n${localizeServerText(s.warning)}` : '') +
             (s.handed_off ? `\n${ctx.relayedText(s)}` : '') +
             `\n${tp('net.msgs_on_period', { msgs: tn('net.n_msgs', s.messages), periode: ctx.periodLabel() })} · ${nf}` +
             (s.recent ? `\n${ctx.recentsText(s.recent)}` : ''),
      onmouseenter: () => ctx.hlSession(s.code), onmouseleave: () => ctx.hlSession(null),
    },
      statePoint(showsHibernatedBadge(s) ? 'hibernated' : sessionState(s)),
      h('span', { class: 'nm' },
        h('span', { class: 'cl', style: `background:${agentColor(s)}`, 'aria-hidden': 'true' }),
        h('span', { class: 'rp', text: doSessionName(s) }),
        ctx.recentsMark(s.recent)),
      h('span', { class: 'vbar' },
        h('i', { style: `width:${Math.round((s.messages / max) * 100)}%` })),
      h('span', { class: 'n', text: String(s.messages) }),
      h('span', { class: 'f', text: nf })));
  }
}

/**
 * The state diamond of a thread: active, paused, off; dotted if closed.
 */
export function threadDiamond(t, thr, V = null) {
  let state;
  if (V !== null && V !== undefined) state = livelinessState(V);
  else {
    const act = (thr && thr.thread_active_min != null) ? thr.thread_active_min * 60 : 1800;
    const idle = (thr && thr.thread_idle_min != null) ? thr.thread_idle_min * 60 : 21600;
    const age = ageS(t.last_activity_at);
    state = age === null ? 'eteint' : age <= act ? 'actif' : age <= idle ? 'pause' : 'eteint';
  }
  const LABEL = { actif: tp('net.th_active'), pause: tp('ss.paused'), eteint: tp('net.th_idle') };
  const closed = t.state !== 'open';
  return h('span', {
    class: 'dz ' + (state === 'eteint' ? '' : state) + (closed ? ' clos' : ''),
    'aria-hidden': 'true', title: `${LABEL[state]}${closed ? tp('net.th_closed_part') : ''}`
      + (V !== null && V !== undefined ? tp('net.liveliness_part', { pct: Math.round(V * 100) }) : '')
      + ` · ${tp('net.last_msg_ago', { ago: ago(t.last_activity_at) })}` });
}

/**
 * The Threads panel: only threads that spoke over the period, two lines per thread; the
 * click shows the sheet there (like a click in the scene).
 */
export function renderOvThreads(w, ctx) {
  const panel = $('#ov-threads-panel');
  clear(panel);
  const threadList = w.threads || [];
  const ovSessSel = ctx.getOvSessSel();
  if (ovSessSel !== null) {
    const s = (w.sessions || []).find((x) => x.session_id === ovSessSel);
    if (s) { panel.appendChild(sheetSession(s, ctx)); return; }
    ctx.clearSessSel();
  }
  const ovThreadSel = ctx.getOvThreadSel();
  if (ovThreadSel !== null) {
    const t = threadList.find((x) => x.id === ovThreadSel);
    if (t) { panel.appendChild(sheetThread(t, w, ctx)); return; }
    ctx.clearThreadSel();
  }
  panel.appendChild(h('div', { class: 'panel-title' }, tp('nav.threads'),
    h('span', { class: 'sub', text: tp('net.msgs_period_sub', { periode: ctx.periodLabel() }) })));
  const body = h('div', { class: 'panel-body' });
  panel.appendChild(body);
  if (!threadList.length) {
    body.appendChild(h('div', { class: 'empty',
      text: tp('net.no_thread_period', { periode: ctx.periodLabel() }) }));
    return;
  }
  const max = Math.max(1, ...threadList.map((t) => t.messages));
  const thr = w.thresholds || {};
  const byCode = new Map((w.sessions || []).map((x) => [x.code, x]));
  const sessName = (x) => { const s2 = byCode.get(x.code); return s2 ? doSessionName(s2) : x.code; };
  for (const t of threadList) {
    body.appendChild(h('button', {
      class: 'ov-trow', type: 'button', dataset: { id: String(t.id) },
      title: `${t.subject} · ${tp('net.msgs_total', { n: t.messages_total })}` +
             (t.recent ? ` · ${ctx.recentsText(t.recent)}` : '') + tp('net.click_card'),
      onclick: () => ctx.openOvSheet(t.id),
      onmouseenter: () => ctx.hlThread(t.id), onmouseleave: () => ctx.hlThread(null),
    },
      h('div', { class: 'ov-tl1' },
        threadDiamond(t, thr, ctx.threadLiveliness(t, w)),
        sharingMark(t),
        h('span', { class: 'ov-tsubj', text: t.subject }),
        networkWakeupPictogram(t.next_wakeup),
        t.recent ? h('span', { class: 'faint', text: ctx.recentsText(t.recent) }) : null,
        h('span', { class: 'ov-tn', text: String(t.messages) })),
      h('div', { class: 'ov-tl2' },
        h('span', { class: 'vbar' },
          h('i', { style: `width:${Math.round((t.messages / max) * 100)}%` })),
        h('span', { class: 'ov-twho',
          title: t.sessions.map((x) => `${sessName(x)} · ${tn('net.n_msgs', x.messages)}`)
            .concat((t.humans || []).map((x) => `${ctx.humLabel(x)} · ${tn('net.n_msgs', x.messages)}`))
            .concat((t.external || []).map((x) => `${who(x)} · ${tp('net.external')} · ${tn('net.n_msgs', x.messages)}`))
            .join('\n'),
          text: (t.humans || []).map(ctx.humLabel)
            .concat(t.sessions.map(sessName), (t.external || []).map(who)).join(' · ') }))));
  }
}

/** The sheet of a thread inside the right drawer. */
function sheetThread(t, w, ctx) {
  const byCode = new Map((w.sessions || []).map((s) => [s.code, s]));
  const sessName = (code) => {
    const s = byCode.get(code);
    return s ? doSessionName(s) : code;
  };
  const body = h('div', { class: 'ov-fbody' });
  body.appendChild(h('div', { class: 'ov-h', text: tp('net.who_spoke') }));
  for (const x of t.humans || []) {
    body.appendChild(h('div', {
      class: 'ov-fwho humain', title: tp('net.human_handle_tip', { handle: x.handle }),
    },
      h('span', { class: 'hm-glyph', 'aria-hidden': 'true', text: '⊙' }),
      h('span', { text: `${x.name} · ${tp('net.human_one')}` }),
      h('span', { class: 'n', text: tn('net.n_msgs', x.messages)
        + (x.recent ? ` · ${ctx.recentsText(x.recent)}` : '') })));
  }
  for (const x of t.sessions || []) {
    const s = byCode.get(x.code);
    body.appendChild(h('div', {
      class: 'ov-fwho',
      title: s ? `${formatAgentAddress(s, { shortModel: false }) || sessionAddress(s)} — ${SESSION_STATE[sessionState(s)]}` : x.code,
    },
      statePoint(s ? sessionState(s) : 'injoignable'),
      s ? h('span', { class: 'cl', style: `background:${agentColor(s)}`, 'aria-hidden': 'true' }) : null,
      h('span', { text: sessName(x.code) }),
      h('span', { class: 'n', text: tn('net.n_msgs', x.messages)
        + (x.recent ? ` · ${ctx.recentsText(x.recent)}` : '') })));
  }
  for (const x of t.external || []) {
    body.appendChild(h('div', { class: 'ov-fwho externe', title: tp('net.external_tip') },
      h('span', { class: 'hm-glyph', 'aria-hidden': 'true', text: '◇' }),
      h('span', { text: `${who(x)} · ${tp('net.external')}` }),
      h('span', { class: 'n', text: tn('net.n_msgs', x.messages) })));
  }
  body.appendChild(h('div', { class: 'ov-h', text: tp('net.last_msgs') }));
  for (const m of t.last3 || []) {
    body.appendChild(h('div', { class: 'ov-msg' },
      h('div', { class: 'mm' },
        m.author_code ? `${sessName(m.author_code)} · `
          : m.author_name ? `${m.author_name} · ` : '', when(m.created_at)),
      h('div', { class: 'mt', text: m.summary || m.excerpt || '—' })));
  }
  return h('div', { class: 'ov-sheet' },
    h('div', { class: 'ov-fhead' },
      h('button', { class: 'ov-back', type: 'button', text: tp('net.back_threads'), onclick: () => ctx.doOpenDrawer('fils') }),
      h('div', { class: 'ov-fsub', text: t.subject }),
      h('div', { class: 'ov-fmeta' },
        t.sharing ? h('span', { class: 'ov-fshare' }, sharingMark(t), ` ${teamLabel(t.sharing)}`) : null,
        h('span', null, THREAD_STATE[t.state] || t.state),
        t.next_wakeup ? h('span', { class: 'ov-fmeta-wakeup' }, networkWakeupPictogram(t.next_wakeup),
          ` ${wakeupTip(t.next_wakeup)}`) : null,
        h('span', null, tp('net.last_msg_ago', { ago: ago(t.last_activity_at) })),
        h('span', null,
          `${tp('net.msgs_on_period', { msgs: tn('net.n_msgs', t.messages), periode: ctx.periodLabel() })} · ${tp('net.n_total', { n: fmtNum(t.messages_total) })}`),
        t.recent ? h('span', null, ctx.recentsText(t.recent)) : null)),
    body,
    h('div', { class: 'ov-ffoot' },
      h('button', { class: 'ov-open', type: 'button', text: tp('net.open_thread_btn'),
        onclick: () => { navigate(`/threads/${t.id}`); } })));
}

const SOURCE_LAST = {
  get turn() { return tp('ss.src_turn'); },
  get message() { return tp('ss.src_message'); },
  get start() { return tp('net.src_started'); },
};

function sheetSession(s, ctx) {
  const ovSessUi = ctx.getOvSessUi();
  const stripSheet = ctx.getStripSheet();
  const ui = ovSessUi && ovSessUi.id === s.session_id ? ovSessUi : null;
  const state = sessionState(s);
  const kv = (k, v, cls) => h('div', { class: 'ov-kv' + (cls ? ' ' + cls : '') },
    h('span', { class: 'k', text: k }), h('span', { class: 'v' }, v));
  const fo = ui ? openThreads(ui) : [];
  const e = ui ? endEffect(ui) : null;
  const after = () => { forgetSessions(); ctx.openOvSessionSheet(s.session_id); };
  const close = () => { ctx.setStripSheet(null); ctx.redrawThreadsPanel(); };
  const putDown = (el) => { ctx.setStripSheet({ sid: s.session_id, el }); ctx.redrawThreadsPanel(); el.focusGeste(); };
  const actionView = ui || { id: s.session_id, handle: s.agent_handle, code: s.code, role: s.role };
  const menu = menuButton(doSessionName(s), async () => {
    let u = ui;
    try { u = (await readSessions()).parId.get(s.session_id) || null; } catch (err) { u = ui; }
    return { titre: tp('ss.menu_open', { nom: doSessionName(s) }), items: sessionItems(u, {
      code: s.code,
      ouvrirFil: () => ctx.oneProposeForOne(s),
      ajouterAFil: u ? () => putDown(threadAAddStrip(u, { fermer: close, apres: after })) : null,
      renommer: s.code ? () => putDown(renameStrip(u || actionView, { fermer: close, apres: after })) : null,
      relayer: u ? () => putDown(handoffStrip(u, { fermer: close, apres: after })) : null,
      passation: u && (u.handoff || u.relais) ? () => putDown(handoffNoteStrip(u, { fermer: close })) : null,
      terminer: () => putDown(terminateStrip([u], { fermer: close, apres: after })),
    }) };
  });
  const body = h('div', { class: 'ov-fbody' },
    kv(tp('net.kv_address'), formatAgentAddress(s, { shortModel: false }) || sessionAddress(s)),
    kv(tp('net.kv_state'), h('div', null, statePill(state),
      sessionAnswerLine(s.answer) ? h('div', { class: 'vu ss-blocked', text: sessionAnswerLine(s.answer) }) : null)),
    blockedText(s) ? kv(tp('net.kv_delivery'), blockedText(s).replace(/^(livraison |delivery )/i, ''), 'bloque') : null,
    kv(tp('net.kv_host'), formatAgentAddress(s, { includeModel: false, includeId: false }) || [s.machine || '—', toolName(s.agent_type)].filter(Boolean).join(' · ')),
    (s.liaisons || []).length ? kv(tp('net.kv_liaison'), s.liaisons.map((t) => teamLabel({ team: t })).join(', ')) : null,
    (s.model || s.level || (ui && ui.level))
      ? kv(tp('net.kv_model'), modelBadge(s.model, s.effort, { requested_level: s.requested_level, level: s.level || (ui && ui.level) }))
      : (s.session_id ? kv(tp('net.kv_model'), tp('net.unknown')) : null),
    s.handed_off ? kv(tp('net.kv_handoff'), h('span', {
      title: (s.handoff_codes || []).length
        ? tp('net.prev_sessions_tip', { codes: s.handoff_codes.join(', ') }) : '',
      text: ctx.relayedText(s) })) : null,
    kv(tp('net.kv_origin'), ui ? (ui.origin && ui.origin.agora ? tp('net.launched_by_agora') : tp('ss.origin_external')) : '…'),
    ui && ui.last_activity && ui.last_activity.at
      ? kv(SOURCE_LAST[ui.last_activity.source] || tp('net.src_started'), ago(ui.last_activity.at))
      : kv(tp('net.kv_activity'), '…'),
    kv(tp('net.kv_threads'), ui ? (fo.length ? h('span', { class: 'ov-kv-threads' }, fo.map((f) => h('button', {
      class: 'link', type: 'button', text: `#${f.id} ${f.subject}`,
      onclick: () => { navigate(`/threads/${f.id}`); } }))) : tp('ss.no_open_thread')) : '…'),
    kv(tp('net.kv_end'), e ? endText(e) : '…', e ? `fin ${e.mode}` : ''),
    e && e.active ? h('button', { class: 'btn danger ov-send', type: 'button', text: tp('ss.end_btn'),
      'aria-label': tp('ss.end_aria', { nom: doSessionName(s) }), disabled: !!(stripSheet && stripSheet.sid === s.session_id),
      onclick: () => putDown(terminateStrip([ui], { fermer: close, apres: after })) }) : null,
    stripSheet && stripSheet.sid === s.session_id ? stripSheet.el : null);
  return h('div', { class: 'ov-sheet ov-ssheet', dataset: { sid: String(s.session_id) } },
    h('div', { class: 'ov-fhead' },
      h('button', { class: 'ov-back', type: 'button', text: tp('net.back_threads'), onclick: () => ctx.doOpenDrawer('fils') }),
      h('div', { class: 'ov-ftitle' },
        statePoint(state),
        h('span', { class: 'cl', style: `background:${agentColor(s)}`, 'aria-hidden': 'true' }),
        h('span', { class: 'ov-fsub', text: doSessionName(s) }), menu),
      h('div', { class: 'ov-fmeta' },
        h('span', null, tp('ss.session_n', { id: s.session_id })),
        h('span', null, tp('net.msgs_on_period', { msgs: tn('net.n_msgs', s.messages || 0), periode: ctx.periodLabel() })),
        s.recent ? h('span', null, ctx.recentsText(s.recent)) : null)),
    body);
}

// -- the sessions drawer (the watch table, over the column) --------------------------------

export async function loadSessionsPane(notePulseClock) {
  const body = $('#net-sessions-body');
  let pulse;
  try {
    pulse = await all('/api/v3/pulse');
  } catch (e) {
    if (e.status !== 401) clear(body).appendChild(errorBox(e));
    return;
  }
  notePulseClock(pulse.page);
  const rawLines = [];
  for (const a of pulse.items) for (const s of a.sessions) rawLines.push({ a, s });
  clear(body);
  body.appendChild(h('p', { class: 'faint',
    text: tp('net.drawer_intro', { sessions: tn('ss.n_sessions', rawLines.length) }) }));
  body.appendChild(presenceTable(rawLines, pulse.complete));
}

function presenceTable(lines, complete) {
  if (!lines.length) {
    return h('div', { class: 'empty',
      text: tp('net.no_sessions_yet') });
  }
  const stateRank = (s) => (showsHibernatedBadge(s) ? 1.5 : ORDER_STATE[sessionState(s)]);
  const rowList = lines.slice()
    .sort((x, y) => (stateRank(x.s) - stateRank(y.s)) ||
                    (lifeAgeS(x.s) - lifeAgeS(y.s)));
  return h('div', null,
    !complete ? h('p', { class: 'error-line', text: tp('net.list_truncated_2000') }) : null,
    h('table', { class: 'presence' },
      h('thead', null, h('tr', null,
        h('th', { scope: 'col', text: tp('ss.col_state') }),
        h('th', { scope: 'col', text: tp('ss.col_session') }))),
      h('tbody', null, rowList.map(({ a, s }) => presenceRow(a, s)))));
}

function presenceRow(a, s) {
  const hib = showsHibernatedBadge(s) ? hibernatedBadge(s) : null;
  const answer = sessionAnswerLine(s.answer);
  const view = hib ? null : agoView(s);
  const sess = Object.assign({ agent_handle: a.handle, machine: a.machine, agent_type: a.agent_type }, s);
  const tips = [
    tp('ss.session_n', { id: s.session_id }),
    tn('net.threads_listened', s.threads_listened),
    tp('net.since_when', { quand: when(s.started_at) }),
    s.last_read_at ? tp('net.last_read_when', { quand: when(s.last_read_at) }) : null,
    s.relaunch_of ? (s.relaunch_of_code
      ? tp('net.relaunch_code', { code: s.relaunch_of_code, id: s.relaunch_of })
      : tp('net.relaunch_id', { id: s.relaunch_of })) : null,
  ].filter(Boolean).join(' · ');
  return h('tr', { title: `${formatAgentAddress(sess, { shortModel: false }) || `${sessionAddress(sess)} · ${identText(a)}`}\n${tips}` },
    h('td', { class: 'st-td' },
      hib ? h('span', { class: 'ss-hib-badge', title: hib.tip, text: hib.text }) : statePill(sessionState(s)),
      answer ? h('div', { class: 'vu ss-blocked', text: answer }) : null,
      view ? h('div', { class: 'vu', text: view }) : null,
      blockedText(s) ? h('div', { class: 'vu ss-blocked', text: blockedText(s) }) : null),
    h('td', { class: 'sess' }, h('span', { class: 'sess-name', text: doSessionName(sess) }),
      textPresence(s) ? h('div', { class: 'vu', text: textPresence(s) }) : null));
}
