// typecheck-ceiling: 2
/*
 * Odea v2 — thread-rail.js:
 * Right column / mobile drawer of an open thread: rail open/close/scroll helpers, phone
 * identity block, goal card, wake-ups banner/pill/card, details & life log (`threadFacts`),
 * business decisions block (`decisionsBlock`), and gateway guests badge.
 *
 * Native ES module, no build tool; imports thread-prefs.js only.
 */

import { $, ago, all, api, clear, DECISION_KIND, errorBox, h, humanAgent, navigate,
  sessionNameEl, tag, when } from './core.js';
import { accessLabel } from './access-pure.js';
import { canConfirmGoal, goalStaleLine } from './goal-pure.js';
import { t as tr } from './i18n.js';
import { tn, tp } from './i18n-pure.js';
import { guestsLabel, isHidden, splitThreadDecisions, visibilityLine } from './one-to-one-thread-pure.js';
import { clockIcon, threadPill, wakeupsBanner } from './wakeups-display.js';
import { dateTime, sortActiveWakeups } from './wakeups-display-pure.js';
import { cardSummary, setBy, terminatedLine, wakeupLine, wakeupsSig } from './wakeups-pure.js';
import { formWakeup } from './wakeups-ui.js';
import { ic, isTeamThread, teamScopeLabel, threadEssence, threadTagsHead } from './thread-prefs.js';

const SHEET_IN_RAIL = '(max-width: 1199px)';
export function sheetInRail() { return matchMedia(SHEET_IN_RAIL).matches; }
export function onPhone() { return matchMedia('(max-width: 640px)').matches; }

export function person(p, extra) {
  return h('span', null, sessionNameEl(p), extra || null);
}

export function agentInline(a) {
  return a ? sessionNameEl(a) : 'Odea';
}

export function openRail(rail) {
  if (rail.classList.contains('ouvert')) return;
  rail.classList.add('ouvert');
  if (rail.__voile) rail.__voile.hidden = false;
  const close = $('.rail-close', rail);
  if (close) close.focus({ preventScroll: true });
}

export function closeRail(rail, renderFocus) {
  if (!rail || !rail.classList.contains('ouvert')) return;
  rail.classList.remove('ouvert');
  if (rail.__voile) rail.__voile.hidden = true;
  if (renderFocus && rail.__menuBtn && rail.__menuBtn.isConnected) rail.__menuBtn.focus();
}

export function showAtRail(rail, sel) {
  if (sheetInRail()) openRail(rail);
  const card = $(sel, rail);
  if (!card) return;
  requestAnimationFrame(() => {
    rail.scrollTo({ top: rail.scrollTop + card.getBoundingClientRect().top - rail.getBoundingClientRect().top - 8,
      behavior: 'smooth' });
    card.classList.add('targeted');
    setTimeout(() => card.classList.remove('targeted'), 1400);
  });
}

/** At the top of the mobile "Le fil" drawer: title, tags, activity, and visibility. */
export function railIdent(t, rail, openTeam) {
  const tags = threadTagsHead(t);
  return h('div', { class: 'rail-ident' },
    h('h2', { class: 'rail-ident-title', text: t.subject }),
    h('div', { class: 'rail-ident-under' }, tags, h('span', { class: 'rail-ident-act', text: threadEssence(t) })),
    isHidden(t) ? h('p', { class: 'rail-ident-vis' }, h('span', { text: visibilityLine(t) }),
      openTeam ? h('button', { class: 'link', type: 'button', text: openTeam.bouton.textContent,
        onclick: () => { closeRail(rail); openTeam.bouton.click(); } }) : null) : null);
}

/** The goal card at the top of the right column, compact. */
export function goalCard(t, putDown) {
  if (!t.goal && !putDown) return null;
  if (putDown) {
    const label = t.goal ? '✎' : '+ ' + tp('fil.set');
    if (putDown.textContent !== label) putDown.textContent = label;
    putDown.classList.toggle('icon-alone', Boolean(t.goal));
  }
  const card = h('div', { class: 'card thread-goal' });
  const status = h('div', { class: 'goal-confirm-status' });
  let confirmBtn = null;
  if (putDown && canConfirmGoal(t)) {
    confirmBtn = h('button', {
      class: 'chip goal-confirm-btn',
      type: 'button',
      text: tp('fil.goal_confirm'),
      title: tp('fil.goal_confirm_tip'),
    });
    confirmBtn.addEventListener('click', async () => {
      confirmBtn.disabled = true;
      clear(status);
      try {
        await api('POST', `/api/v3/admin/threads/${t.id}/goal/confirm`, {});
      } catch (e) {
        if (e.status !== 401) clear(status).appendChild(errorBox(e));
        confirmBtn.disabled = false;
      }
    });
  }
  const actions = (confirmBtn || putDown)
    ? h('span', { class: 'goal-actions' }, confirmBtn, putDown)
    : null;
  card.appendChild(h('div', { class: 'section-title' },
    h('span', { text: tr('threads.goal') }), actions));
  if (t.goal) card.appendChild(h('p', { class: 'goal-text', text: t.goal }));
  const staleLine = goalStaleLine(t, tp);
  if (staleLine) card.appendChild(h('p', { class: 'sub goal-stale-line', text: staleLine }));
  if (confirmBtn) card.appendChild(status);
  return card;
}

const PREVIEW_WAKEUPS = 2;
const expandedAllWakeups = new Set();

function showWakeups(rail) {
  const card = $('.thread-wakeups', rail);
  if (!card) return;
  card.open = true;
  showAtRail(rail, '.thread-wakeups');
}

export function wakeupBannerOf(t, rail) {
  return wakeupsBanner(t.wakeups, () => showWakeups(rail));
}

export function wakeupPillOf(t, rail) {
  return threadPill(t.wakeups, () => showWakeups(rail));
}

function activeWakeup(t, r) {
  const status = h('div', { class: 'reveil-stat' });
  const withdraw = h('button', { class: 'chip ghost wakeup-withdraw', type: 'button', text: tp('fil.remove_btn'),
    title: tp('fil.remove_wakeup_tip', { n: r.number }) });
  withdraw.addEventListener('click', async (ev) => {
    ev.stopPropagation();
    if (!withdraw.dataset.arme) {
      withdraw.dataset.arme = '1';
      withdraw.textContent = tp('fil.remove_question');
      withdraw.classList.add('danger');
      return;
    }
    withdraw.disabled = true;
    try {
      await api('DELETE', `/api/v3/ui/threads/${t.id}/wakeups/${r.number}`);
      withdraw.textContent = tp('fil.removed');
    } catch (e) {
      withdraw.disabled = false;
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
    }
  });
  const dueDate = (r.next_at && dateTime(r.next_at)) || r.next_label || `#${r.number}`;
  const shortCadence = r.cadence ? (/^une fois\b/i.test(r.cadence) ? tp('fil.once') : r.cadence) : '';
  const hoverInfo = [`#${r.number} · ${r.body}`, wakeupLine(r), setBy(r)].filter(Boolean).join('\n');
  const txtEl = h('div', { class: 'wakeup-text-short', text: r.body, title: hoverInfo });
  txtEl.addEventListener('click', () => txtEl.classList.toggle('deplie'));
  return h('div', { class: 'reveil wakeup-compact', dataset: { n: r.number }, title: hoverInfo },
    h('div', { class: 'wakeup-compact-h' },
      h('span', { class: 'wakeup-when-badge', text: dueDate }),
      shortCadence ? h('span', { class: 'wakeup-cadence-short', text: shortCadence }) : null,
      h('span', { class: 'pt-fill' }),
      withdraw),
    txtEl,
    status);
}

export function updateWakeups(card, t) {
  const expandedAll = expandedAllWakeups.has(t.id);
  const sig = `${expandedAll ? '1' : '0'}|${wakeupsSig(t.wakeups, t.ended_wakeups)}`;
  if (card.dataset.sig === sig) return;
  card.dataset.sig = sig;
  const activeOnes = sortActiveWakeups(t.wakeups || []);
  const terminatedOnes = t.ended_wakeups || [];
  card.classList.toggle('vide', !activeOnes.length && !terminatedOnes.length);
  $('.sub', card).textContent = (!activeOnes.length && !terminatedOnes.length) ? tr('threads.no_wakeup') : cardSummary(activeOnes, terminatedOnes);
  const list = clear($('.wakeups-list', card));
  const visible = expandedAll ? activeOnes : activeOnes.slice(0, PREVIEW_WAKEUPS);
  for (const r of visible) list.appendChild(activeWakeup(t, r));
  if (activeOnes.length > PREVIEW_WAKEUPS) {
    const remainder = activeOnes.length - PREVIEW_WAKEUPS;
    list.appendChild(h('button', {
      class: 'wakeup-more-btn', type: 'button',
      text: expandedAll ? tp('fil.collapse_list') : tp('fil.see_next', { n: remainder, suivants: tn('fil.n_next', remainder) }),
      onclick: () => {
        if (expandedAllWakeups.has(t.id)) expandedAllWakeups.delete(t.id);
        else expandedAllWakeups.add(t.id);
        card.dataset.sig = '';
        updateWakeups(card, t);
      },
    }));
  }
  if (terminatedOnes.length) {
    list.appendChild(h('details', { class: 'wakeups-done' },
      h('summary', { text: tp('fil.done_24h', { n: terminatedOnes.length }) }),
      terminatedOnes.map((r) => h('div', { class: 'reveil finished', dataset: { n: r.number } },
        h('div', { class: 'wakeup-head' },
          h('span', { class: 'wakeup-text' }, clockIcon(),
            h('span', { text: ` ${r.number} · ${r.body}` }))),
        h('div', { class: 'meta', text: terminatedLine(r) }),
        setBy(r) ? h('div', { class: 'meta', text: setBy(r) }) : null))));
  }
}

export function cardWakeups(t) {
  const form = t.state === 'open' ? formWakeup(t) : null;
  const card = h('details', { class: 'ligne thread-wakeups',
    open: (t.wakeups || []).length ? true : null },
  h('summary', null, clockIcon(), h('span', { class: 'line-t', text: tr('threads.wakeups') }),
    h('span', { class: 'sub' }), form ? form.boutonTete : null));
  if (form) {
    form.boutonTete.addEventListener('click', (ev) => {
      ev.preventDefault();
      ev.stopPropagation();
      const open = form.panneau.hidden || !card.open;
      if (open) card.open = true;
      form.montrer(open);
    });
  }
  const body = h('div', { class: 'line-body' });
  if (form) body.appendChild(form.panneau);
  body.appendChild(h('div', { class: 'wakeups-list' }));
  card.appendChild(body);
  updateWakeups(card, t);
  return card;
}

/** Detail and life log of the thread, folded at the bottom of the right column. */
export function threadFacts(t) {
  const dl = h('dl', { class: 'kv' });
  const row = (k, ...v) => { dl.append(h('dt', { text: k }), h('dd', null, ...v)); };
  row(tp('fil.created'), t.created_by ? person(t.created_by) : '—', ` · ${when(t.created_at)}`);
  row(tp('fil.activity'), `${when(t.last_activity_at)} (${ago(t.last_activity_at)})`);
  const acc = accessLabel(t);
  const scopeOrAcc = isTeamThread(t)
    ? teamScopeLabel(t)
    : (acc ? (t.access === 'free' ? tr('threads.tag_open_access') : tr('threads.tag_invite_access')) : null);
  if (scopeOrAcc) row(tp('fil.access'), scopeOrAcc);
  const m = t.mandate || {};
  if (m.holder) {
    dl.append(
      h('dt', { text: tp('fil.pilotage'), title: tp('fil.mandate') }),
      h('dd', null, m.mode === 'fixed' ? tp('fil.fixed_on') : tp('fil.held_by'), person(m.holder),
        m.since ? tp('fil.since', { quand: when(m.since) }) : ''));
  }
  if (t.human_quote) row(t.human_name || tp('fil.human'), h('q', { text: t.human_quote }));
  if (t.state !== 'open' && t.closed_at) {
    row(tp('fil.closed'), `${when(t.closed_at)} · `,
      t.closed_reason === 'cold' ? tp('fil.closed_cold') :
        t.closed_reason === 'no_agent' ? tp('fil.closed_no_agent') :
        t.closed_reason === 'operator'
          ? [tp('fil.closed_by_operator_word'), t.conclusion ? ` : ${tp('ev.quoted', { texte: t.conclusion })}` : '']
          : [t.closed_by ? person(t.closed_by) : '—', t.conclusion ? ` : ${tp('ev.quoted', { texte: t.conclusion })}` : '']);
  }
  if (t.archived_at) row(tp('fil.archived'), when(t.archived_at));
  if (t.refers_to) row(tp('fil.follows'), h('button', { class: 'link', type: 'button', text: tp('ev.thread_n', { n: t.refers_to }),
    onclick: () => { navigate(`/threads/${t.refers_to}`); } }));

  const { historique: historyList } = splitThreadDecisions(t.decisions);
  const journal = historyList.length ? h('div', { class: 'facts-journal' },
    h('div', { class: 'facts-journal-t', text: tp('fil.journal_of', { n: historyList.length }) }),
    historyList.map((d) => h('div', { class: 'facts-journal-i' },
      h('span', { class: 'facts-journal-m', text: `${DECISION_KIND[d.kind] || d.kind} · ${when(d.created_at)}` }),
      h('span', { text: d.text })))) : null;

  const subSummary = [scopeOrAcc, `#${t.id}`].filter(Boolean).join(' · ');
  return h('details', { class: 'ligne thread-facts' },
    h('summary', null, ic('info'), h('span', { class: 'line-t', text: tr('threads.details') }),
      h('span', { class: 'sub', text: subSummary })),
    h('div', { class: 'line-body' }, dl, journal));
}

function decisionAuthor(d, people) {
  const same = d.author && people ? people.get(d.author) : null;
  if (!same || !same.length) return null;
  const who = (d.session_id != null && same.find((p) => p.session_id === d.session_id))
    || same.find((p) => p.session_id == null)
    || (d.session_id == null && same.length === 1 ? same[0] : null);
  if (who) return who;
  const bare = Object.assign({}, same[0]);
  delete bare.session_id;
  delete bare.session_code;
  delete bare.session_role;
  return bare;
}

function decisionLine(d, people, human) {
  const who = decisionAuthor(d, people);
  return h('div', { class: 'decision' },
    h('div', { text: d.text }),
    h('div', { class: 'meta' },
      d.said_by_human ? tag(tp('fil.said_by', { qui: (d.said_by && d.said_by.name) || human || tp('fil.the_human') }),
        tp('fil.human')) : null,
      who ? sessionNameEl(who) : h('span', { text: d.author ? humanAgent(d.author) : 'Odea', title: d.author || '' }),
      h('span', { text: when(d.created_at) }),
      d.message_id ? h('span', { text: `message #${d.message_id}` }) : null));
}

/** Real business decisions (`kind === 'decision'`), separate from the life log. */
export function decisionsBlock(t) {
  const { decisions: real } = splitThreadDecisions(t.decisions);
  const aMore = (t.decisions_total || 0) > (t.decisions || []).length;
  if (!real.length && !aMore) return null;
  const people = new Map();
  (t.participants || []).forEach((p) => {
    if (!people.has(p.handle)) people.set(p.handle, []);
    people.get(p.handle).push(p);
  });
  const box = h('div', { class: 'line-body' });
  const subTxt = real.length ? String(real.length) : tp('fil.browse');
  const wrap = h('details', { class: 'ligne thread-decisions' },
    h('summary', null, ic('balance'), h('span', { class: 'line-t', text: tp('fil.decisions') }),
      h('span', { class: 'sub', text: subTxt })), box);
  if (!real.length) {
    box.appendChild(h('div', { class: 'faint', text: tp('fil.no_recent_decision') }));
  } else {
    real.forEach((d) => box.appendChild(decisionLine(d, people, t.human_name)));
  }
  if (aMore) {
    const more = h('button', { class: 'load-more', type: 'button',
      text: tp('fil.load_history'),
      onclick: async () => {
        more.disabled = true;
        try {
          const data = await all(`/api/v3/threads/${t.id}/decisions`);
          const { decisions: allTrue } = splitThreadDecisions(data.items);
          clear(box);
          if (!allTrue.length) box.appendChild(h('div', { class: 'faint', text: tp('fil.no_decision') }));
          else allTrue.forEach((d) => box.appendChild(decisionLine(d, people, t.human_name)));
          $('.sub', wrap).textContent = String(allTrue.length);
        } catch (e) {
          more.disabled = false;
          if (e.status !== 401) box.appendChild(errorBox(e));
        }
      } });
    box.insertBefore(more, box.firstChild);
  }
  return wrap;
}

/** The badge of guests by code in the thread header. */
export function guestsBadge(t, gateway) {
  const l = guestsLabel(t.guests);
  if (!l) return null;
  return h('button', {
    type: 'button',
    class: `th-guests${l.entres ? ' entered' : ''}`,
    title: l.title,
    onclick: () => {
      if (gateway && gateway.bouton) gateway.bouton.click();
    },
  },
  h('span', { class: 'th-invites-ic', 'aria-hidden': 'true', text: '⚠' }), h('span', { text: l.texte }));
}
