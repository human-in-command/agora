/*
 * Odea v2 — the user's interface, for-you-questions.js:
 * question form (`ptQuestion`, `ptSend`), message posting helper (`ptPost`, `PROGRESS_CHECK`),
 * and the "Your threads" cards section (`ptThread`, `threadsCards`, `ptThreadsReplies`) with
 * inline composer, preset shortcuts, and working/background indicators.
 *
 * Imports `for-you-shared.js`; never imports `for-you.js` or sibling `for-you-*.js` modules.
 */

import { $, $$, sessionAddress, ago, api, clear, errorBox, h, navigate, doSessionName,
  now } from './core.js';
import { lengthWarning, forPicker, presetsBus, loadPresets } from './composer.js';
import { MESSAGE_MAX, messageLimitErrorText, messageTooLong } from './message-length-pure.js';
import { presetsPanel } from './presets-ui.js';
import { PROGRESS_CHECK, placePresets } from './shortcuts-pure.js';
import { threadDraft, sectionHeader, unreadThread, keepThread, waitingLine, markRead, newPill, pin,
  foldedSection } from './thread.js';
import { classifyThreads } from './thread-sections-pure.js';
import { openNewThread } from './participants.js';
import { previewDepartureEl, refNodes, rememberRefs, renderText } from './messages.js';
import { departureOf } from './departure-pure.js';
import { tn, tp } from './i18n-pure.js';
import { compareKeys, threadSignature, RESTARTS, questionAuthor as questionCardAuthor,
  readableExcerpt, forYouThreadWorking, forYouThreadBackgroundJob,
  forYouThreadTakesPart } from './for-you-pure.js';
import { threadHasWorking, threadWorkingState, threadHasBackgroundJob, threadBackgroundJobState } from './activity.js';
import { workingDiamondLabel, backgroundJobLabel } from './activity-pure.js';
import { forYouPill } from './wakeups-display.js';
import { t } from './i18n.js';
import { stickAfterThreadResponse, pendingQuestionBelow } from './question-bubble-pure.js';
import {
  ptState, ptReadDraft, ptEraseDraft, ptSave, ptKey, ptRemaining, updateForYouBadge,
  forYouCorner, ageQuestion, excerptAge, authorHeader, authorSmall, doQuestionAuthor,
  questionAuthor, excerptAuthor,
} from './for-you-shared.js';

export { PROGRESS_CHECK };

/** The server refuses with 409 `already_resolved` a question answered or withdrawn since it was drawn (#709). */
function isAlreadyResolved(e) {
  return Boolean(e && e.status === 409 && e.body && e.body.error === 'already_resolved');
}

/** Dismisses a settled question card for good and moves to the next one. */
function dismissResolved(qEl) {
  const rid = Number(qEl.dataset.rid);
  ptState.callbacks.ptWithdrawnHere(rid);
  ptEraseDraft(rid);
  updateForYouBadge(ptRemaining());
  qEl.replaceWith(h('div', { class: 'pt-gone', text: tp('pt.resolved_q') }));
}

/**
 * A question settled elsewhere stays readable under a veil, without answer
 * controls, saying so and offering one click to dismiss it or to open its
 * thread on the question (#709).
 */
function veilResolved(qEl) {
  if (!qEl || qEl.classList.contains('pt-resolved')) return;
  qEl.classList.add('pt-resolved');
  for (const sel of ['.pt-qopts', '.pt-reply', '.pt-close-note', '.pt-qhead .pt-relance',
    '.pt-qhead .pt-close', '.pt-qstat']) {
    const el = $(sel, qEl);
    if (el) el.remove();
  }
  const rid = Number(qEl.dataset.rid);
  const tid = qEl.dataset.tid;
  qEl.appendChild(h('div', { class: 'pt-resolved-bar' },
    h('span', { class: 'pt-resolved-t', role: 'status', text: tp('pt.resolved_q') }),
    tid ? h('button', { class: 'btn small', type: 'button', text: tp('pt.see_thread'),
      onclick: () => navigate(`/threads/${tid}#m${rid}`) }) : null,
    h('button', { class: 'btn small primary', type: 'button', text: tp('pt.dismiss_q'),
      onclick: () => dismissResolved(qEl) })));
}

/**
 * Sends the answer of ONE question (one button per question). Returns 'ok', 'vide' (nothing
 * checked or written) or 'echec' (the error is shown in the question).
 */
async function ptSend(qEl, fixed = null) {
  const rid = Number(qEl.dataset.rid);
  if (ptState.done.has(rid) || ptState.inFlight.has(rid)) return 'vide';
  // `fixe` = the text of a follow-up button, without the checked boxes.
  const opts = fixed ? [] : $$('.pt-opt input', qEl).map((b, i) => (b.checked ? i : -1)).filter((i) => i >= 0);
  const text = fixed || $('.pt-text', qEl).value.trim();
  if (!opts.length && !text) return 'vide';
  ptState.inFlight.add(rid);
  qEl.classList.add('envoi');
  const body = { request_id: rid };
  if (opts.length) body.options = opts;
  if (text) body.body = text;
  try {
    await api('POST', '/api/v3/ui/answer', body);
  } catch (e) {
    ptState.inFlight.delete(rid);
    qEl.classList.remove('envoi');
    if (isAlreadyResolved(e)) veilResolved(qEl);
    else if (e.status !== 401) clear($('.pt-qstat', qEl)).appendChild(errorBox(e));
    return 'echec';
  }
  ptState.inFlight.delete(rid);
  const card = qEl.closest('.pt-card');
  if (card) card.classList.add('sent');
  // Direct answer in the thread (`.pt-q-fil`): immediately remove `.attend` from this card
  // and freeze scrolling if at least one unanswered question remains lower (or if the user
  // was reading higher up), so that neither `ResizeObserver` nor the answer message in
  // `followThread` scroll all the way down.
  const cardMsg = qEl.closest('.msg');
  const stream = qEl.closest('.thread-stream');
  if (cardMsg) cardMsg.classList.remove('attend');
  if (stream && cardMsg) {
    const repTop = cardMsg.getBoundingClientRect().top;
    const topsOthers = $$('.msg.attend', stream).map((el) => el.getBoundingClientRect().top);
    stream.__colle = stickAfterThreadResponse({
      etaitColle: stream.__colle !== false,
      questionPlusBas: pendingQuestionBelow(repTop, topsOthers),
    });
    if (!stream.__colle) stream.__reponseQuestion = Date.now();
  }
  ptState.callbacks.ptWithdrawnHere(rid);
  ptEraseDraft(rid);
  qEl.replaceWith(h('div', { class: 'pt-gone', text: tp('pt.reply_sent') }));
  updateForYouBadge(ptRemaining());
  return 'ok';
}

/**
 * A question: the question highlighted, who asks it and since when, the options as large
 * buttons (multiple choice, the recommended one put forward), free text, "Send" for it
 * alone. Draft restored, saved while typing, erased on success. `reglages` (the "For You"
 * card): `placeholder` and `rows` of the free text.
 */
export function ptQuestion(q, settings = {}) {
  const rid = q.request_id;
  const draft = ptReadDraft(rid) || { o: [], t: '' };
  const qstat = h('div', { class: 'pt-qstat', role: 'alert' });
  const body = h('div', { class: 'pt-qopts' });

  if (q.options && q.options.length) {
    const valides = (draft.o || []).filter((i) => i >= 0 && i < q.options.length);
    q.options.forEach((label, i) => {
      const input = h('input', { type: 'checkbox' });
      input.checked = valides.includes(i);
      input.addEventListener('change', () => ptSave(rid, block));
      body.appendChild(h('label', { class: 'pt-opt' + (q.recommended === i ? ' reco' : ''),
        title: q.recommended === i ? tp('pt.agent_reco_tip') : null },
        input,
        h('span', { class: 'pt-letter', text: String.fromCharCode(65 + i) }),
        h('span', { class: 'pt-opt-t' }, refNodes(label, true)),
        q.recommended === i ? h('span', { class: 'pt-reco', text: t('pt.recommended') }) : null));
    });
  }

  // No more maxlength (it cut a paste without warning, and bounded at 8,000 a text the
  // server refused at 4,000): the same warning as the composer follows typing, at the same
  // cap as the server (message-length-pure.js, `apiv3.MessageMaxLen`).
  const text = h('textarea', { class: 'pt-text', rows: settings.rows || (q.options && q.options.length ? '1' : '3'),
    placeholder: settings.placeholder || (q.options && q.options.length ? t('pt.opt_placeholder')
      : t('pt.free_placeholder')) });
  text.value = draft.t || '';
  text.addEventListener('input', () => ptKey(rid, block));
  text.addEventListener('change', () => ptSave(rid, block));
  const textWarning = lengthWarning(text);

  const send = h('button', { class: 'btn primary', type: 'button', text: t('pt.send') });
  send.addEventListener('click', async () => {
    send.disabled = true;
    const r = await ptSend(block);
    send.disabled = false;
    // Answered from the Threads screen: the thread follows through the action signal, and
    // the answer appears there.
    if (r === 'vide') clear(qstat).appendChild(h('div', { class: 'faint',
      text: tp('pt.pick_or_write') }));
  });

  // Manual closing: one discreet click, no confirmation — a frequent gesture. The optional
  // note, visible under the card, goes along with the close when filled: its author sees
  // it as the withdrawal reason.
  const closeNote = h('input', { type: 'text', class: 'pt-close-note', autocomplete: 'off',
    placeholder: tp('pt.close_note_ph'), 'aria-label': tp('pt.close_note_ph'),
    maxlength: '200' });

  async function close() {
    const comment = closeNote.value.trim();
    const bouton = block.querySelector('.pt-close');
    if (bouton) bouton.disabled = true;
    try {
      await api('POST', `/api/v3/ui/question/${encodeURIComponent(rid)}/close`,
        comment ? { comment } : null);
    } catch (e) {
      if (isAlreadyResolved(e)) {
        // Already settled elsewhere: the close dismisses the card and moves
        // to the next one instead of failing (#709).
        ptState.callbacks.ptWithdrawnHere(rid);
        ptEraseDraft(rid);
        updateForYouBadge(ptRemaining());
        block.replaceWith(h('div', { class: 'pt-gone', text: tp('pt.resolved_q') }));
        return;
      }
      if (bouton) bouton.disabled = false;
      if (e.status !== 401) clear(qstat).appendChild(errorBox(e));
      return;
    }
    ptState.callbacks.ptWithdrawnHere(rid);
    ptEraseDraft(rid);
    updateForYouBadge(ptRemaining());
    block.replaceWith(h('div', { class: 'pt-gone', text: tp('pt.closed_q') }));
    // the next refresh confirms (the author is warned server side)
  }

  // `dansLeFil`: the controls alone, placed under the card of the question in the thread:
  // author and text are already there, only once.
  const thread = !!settings.dansLeFil;
  const block = h('div', { class: 'pt-q' + (q.late ? ' late' : '') + (thread ? ' pt-q-thread' : ''), dataset: { rid: String(rid) } },
    // The author as a header, before the question.
    thread ? null : authorHeader(doQuestionAuthor(q), questionCardAuthor(q),
      q.author_handle ? sessionAddress(questionAuthor(q)) : ''),
    // THE QUESTION ITSELF, highlighted (UX feedback).
    !thread && q.content ? h('div', { class: 'pt-qtext' }, renderText(q.content)) : null,
    h('div', { class: 'pt-qhead' },
      h('span', { class: 'pt-qmeta', text: ageQuestion(q) }),
      q.late ? h('span', { class: 'tag pt-late', text: tp('pt.late_tag') }) : null,
      h('span', { class: 'pt-fill' }),
      // Fixed-text follow-ups, the question closes as after "Send".
      RESTARTS.map((r, ri) => h('button', { class: 'chip ghost pt-relance', type: 'button',
        text: ri === 0 ? t('pt.relance_concise') : ri === 1 ? t('pt.relance_context') : r.libelle,
        title: r.texte, onclick: async (ev) => {
          const b = ev.currentTarget;
          b.disabled = true;
          await ptSend(block, r.texte);
          b.disabled = false;
        } })),
      h('button', { class: 'pt-close', type: 'button', text: t('pt.close_q'),
        title: tp('pt.close_q_tip'),
        onclick: close })),
    thread ? null : authorSmall(questionCardAuthor(q)),
    body,
    // Text and send on one line: several questions read at a glance.
    // The length warning follows, hidden while the text is under the cap.
    h('div', { class: 'pt-reply' }, text, send),
    textWarning,
    // The optional closing note, visible: no extra click when it stays empty.
    thread ? null : closeNote,
    qstat);
  if (q.thread_id != null) block.dataset.tid = String(q.thread_id);
  return block;
}

/**
 * Post a user message in a thread; returns true on success. The error shows in `statut`.
 * `docWatching`: the document the remark looks at. `pour`: the address of the thread session
 * (`handle#code`) or the handle of the agent that the message designates. Both are in the
 * body only when set.
 */
export async function ptPost(threadId, content, status, docWatching, forWhom, aAnswers, onError) {
  // The server bound is refused here, with the reason, rather than cut without warning; the
  // cap and the code-point count come from message-length-pure.js.
  const tooLong = messageTooLong(content, MESSAGE_MAX, 'pt.msg_too_long');
  if (tooLong.tooLong) {
    if (status) clear(status).appendChild(h('div', { class: 'error-line', role: 'alert',
      text: tooLong.text }));
    return false;
  }
  try {
    const body = { thread_id: threadId, content };
    if (docWatching != null) body.viewing_doc = docWatching;
    if (forWhom) body.for = forWhom;
    if (aAnswers) body.reply_to = aAnswers; // reply on an image
    const r = await api('POST', '/api/v3/ui/message', body);
    if (r) rememberRefs(r.refs, [content]);
    // The message just written is not news. The refresh signal leaves 80 ms later: the seen
    // marker is already set.
    const msg = r && r.message;
    const mid = msg && msg.id;
    if (mid) markRead(threadId, mid);
    // Returns the canonical `message` object (truthy for all existing callers `if (await
    // ptPost(...))`, and directly usable by the local-first composer of `thread.js` without
    // waiting for a poll tick!).
    return msg || true;
  } catch (e) {
    // The server may refuse a length the client cap did not predict: it names its own bound,
    // and the text stays with the caller. 403: not a participant, the error shows as is.
    const refusal = messageLimitErrorText(e, content, 'pt.msg_too_long');
    if (refusal) {
      if (status) clear(status).appendChild(h('div', { class: 'error-line', role: 'alert',
        text: refusal }));
    } else if (e.status !== 401 && status) clear(status).appendChild(errorBox(e));
    if (typeof onError === 'function') onError(e);
    return false;
  }
}

// A single subscriber for all cards (they are often replaced): a created, set or deleted
// preset redraws those on screen. Set at the first card, never at load: this module is in an
// import loop with composer.js.
let trackedPresets = false;
function followPresets() {
  if (trackedPresets) return;
  trackedPresets = true;
  presetsBus.abonner((items) => {
    for (const el of document.querySelectorAll('.pt-presets')) /** @type {HTMLElement & { dessiner: (items: unknown) => void }} */ (el).dessiner(items);
  });
}

/**
 * A thread of "For You": subject, goal, last message, freshness; "Where do things stand?"
 * in one click (wakes participants), "Write" for a free message ("To" also designates the
 * concerned agent); "+" posts a ready preset, and the menu leads to their management. The
 * action row is for a thread the user takes part in only. The whole card opens the thread,
 * except its action and writing zones.
 */
export function ptThread(f, narrow) {
  // No action row where the user does not take part in the thread: they join it from the
  // thread itself, as its page offers.
  const takesPart = forYouThreadTakesPart(f);
  const status = h('div', { role: 'status' });
  const ta = h('textarea', { class: 'pt-text', rows: '3',
    placeholder: tp('pt.message_ph') });
  ta.value = threadDraft(f.thread_id);
  ta.addEventListener('input', () => keepThread(f.thread_id, ta.value));
  const send = h('button', { class: 'btn primary', type: 'button', text: t('pt.send') });
  const warning = lengthWarning(ta);
  // "To:": whom the message is addressed to, a session of the thread, loaded at the first
  // click; remembered per thread.
  // In the composer, after "Write", no longer on the card.
  const forWhom = forPicker(f.thread_id);
  const forSel = forWhom.sel;
  const box = h('div', { class: 'pt-write', hidden: true }, ta, warning,
    h('div', { class: 'actions' }, forWhom, send));
  box.hidden = !ta.value; // a draft in progress stays open
  // Each action below keeps its click: it does not open the thread.
  box.addEventListener('click', (ev) => ev.stopPropagation());
  const write = h('button', { class: 'btn small', type: 'button', text: tp('pt.write') });
  write.addEventListener('click', (ev) => {
    ev.stopPropagation();
    box.hidden = !box.hidden;
    if (!box.hidden) ta.focus();
  });
  send.addEventListener('click', async (ev) => {
    ev.stopPropagation();
    const content = ta.value.trim();
    if (!content) { ta.focus(); return; }
    send.disabled = true;
    if (await ptPost(f.thread_id, content, status, null, forSel.value)) {
      clear(status).appendChild(h('div', { class: 'ok-line', text: tp('pt.sent') }));
      ta.value = '';
      keepThread(f.thread_id, '');
      warning.maj();
      box.hidden = true;
    }
    send.disabled = false;
  });
  const whereAt = h('button', { class: 'btn small', type: 'button', text: t('threads.status_prompt'),
    title: t('threads.status_prompt') });
  whereAt.addEventListener('click', async (ev) => {
    ev.stopPropagation();
    whereAt.disabled = true;
    if (await ptPost(f.thread_id, PROGRESS_CHECK, status)) {
      clear(status).appendChild(h('div', { class: 'ok-line', text: tp('pt.asked_in_thread') }));
    }
    whereAt.disabled = false;
  });
  // Presets set on "For You" have their button next to "Where do things stand?"; sending
  // follows the same path as the "+" menu.
  const buttons = h('span', { class: 'pt-presets' });
  buttons.dessiner = (items) => {
    clear(buttons);
    for (const it of placePresets(items, 'for_you')) {
      const b = h('button', { class: 'btn small pt-preset', type: 'button', text: it.libelle,
        title: it.libelle });
      b.addEventListener('click', async (ev) => {
        ev.stopPropagation();
        b.disabled = true;
        if (await ptPost(f.thread_id, it.contenu, status, null, forSel.value)) {
          clear(status).appendChild(h('div', { class: 'ok-line',
            text: tp('pt.preset_sent') }));
        }
        b.disabled = false;
      });
      buttons.appendChild(b);
    }
  };
  followPresets();
  if (takesPart) loadPresets().then(buttons.dessiner, () => { /* "+" says the error */ });
  // "+": the user's presets, common to all threads. The menu only shows titles; the content
  // leaves on click through the same path as "Write" (the "To" applies); "Manage…" replaces
  // the menu with the management panel, folded under the card.
  const more = h('button', { class: 'btn small pt-more', type: 'button', text: '+',
    'aria-label': tp('pt.presets_aria'), 'aria-haspopup': 'menu',
    title: tp('pt.presets_tip') });
  const pmenu = h('div', { class: 'pt-pmenu', role: 'menu', hidden: true,
    'aria-label': tp('pt.presets_aria') });
  pmenu.addEventListener('click', (ev) => ev.stopPropagation());
  async function sendPreset(p) {
    closePmenu();
    more.disabled = true;
    if (await ptPost(f.thread_id, p.content, status, null, forSel.value)) {
      clear(status).appendChild(h('div', { class: 'ok-line',
        text: tp('pt.preset_sent') }));
    }
    more.disabled = false;
  }
  function drawPmenu(items) {
    clear(pmenu);
    if (!items.length) {
      // empty list: the only item leads to creation
      pmenu.appendChild(h('button', { class: 'pt-pitem vide', type: 'button', role: 'menuitem',
        text: tp('pt.no_preset_manage'), onclick: openManagement }));
      return;
    }
    for (const p of items) {
      pmenu.appendChild(h('button', { class: 'pt-pitem', type: 'button', role: 'menuitem',
        text: p.title, title: tp('pt.send_preset_tip'),
        onclick: () => sendPreset(p) }));
    }
    pmenu.appendChild(h('button', { class: 'pt-pitem pt-manage', type: 'button', role: 'menuitem',
      text: tp('pt.manage_presets'), onclick: openManagement }));
  }
  let docClosing = null; // the document closes the open menu (click elsewhere, Escape)
  function closePmenu() {
    pmenu.hidden = true;
    if (docClosing) {
      document.removeEventListener('click', docClosing);
      document.removeEventListener('keydown', docClosing);
      docClosing = null;
    }
  }
  function openPmenu() {
    panelG.hidden = true; // the panel and the menu do not overlap
    clear(pmenu).appendChild(h('div', { class: 'pt-pcharg faint', text: tp('common.loading') }));
    pmenu.hidden = false;
    loadPresets().then(drawPmenu, (e) => {
      if (e.status !== 401) {
        clear(pmenu).appendChild(errorBox(e));
        pmenu.appendChild(h('button', { class: 'pt-pitem pt-manage', type: 'button',
          role: 'menuitem', text: tp('pt.manage_presets'), onclick: openManagement }));
      }
    });
    // set after this click round: otherwise the opening click would close the menu right
    // away
    setTimeout(() => {
      if (pmenu.hidden || docClosing) return;
      docClosing = (ev) => {
        if (ev.key === 'Escape' || (ev.type === 'click' && !pmenu.contains(ev.target))) closePmenu();
      };
      document.addEventListener('click', docClosing);
      document.addEventListener('keydown', docClosing);
    });
  }
  more.addEventListener('click', (ev) => {
    ev.stopPropagation();
    if (pmenu.hidden) openPmenu(); else closePmenu();
  });
  // The management panel (presets-ui.js, shared with the thread).
  const management = presetsPanel();
  const panelG = management.panel;
  function openManagement() { closePmenu(); management.ouvrir(); }
  const latest = (f.excerpts || [])[0];
  const departure = (f.excerpts || []).map(departureOf).find(Boolean) || null;
  // The whole card opens the thread. A text selection does not navigate, copy-paste stays
  // possible: it is measured at click, and at mousedown before it, since a click completing
  // it collapses it before the click event.
  const open = () => { navigate(`/threads/${f.thread_id}`); };
  const wInfo = forYouThreadWorking(f);
  const liveInfo = threadWorkingState(f.thread_id);
  const isWorking = threadHasWorking(null, f.thread_id, wInfo.active);
  const workLabel = (liveInfo ? workingDiamondLabel(liveInfo) : wInfo.label) || tp('act.thread_working');
  const bgInfo = forYouThreadBackgroundJob(f);
  const liveBg = threadBackgroundJobState(f.thread_id);
  const isBgJob = !isWorking && threadHasBackgroundJob(null, f.thread_id, bgInfo.active);
  const bgLabel = (liveBg ? backgroundJobLabel(liveBg) : bgInfo.label) || tp('act.thread_bg_job');
  let bottomAtSel = '';
  const card = h('div', { class: 'card pt-thread' + (narrow ? ' narrow' : '') + (isWorking ? ' is-working' : '') + (isBgJob ? ' is-bg-job' : ''), role: 'link', tabindex: 0,
    dataset: { tid: String(f.thread_id) } },
    h('button', { class: 'pt-fsub', type: 'button', title: tp('pt.open_thread'),
      onclick: (ev) => { ev.stopPropagation(); open(); } },
      h('span', { class: 'dz actif pt-work-dz', role: 'img', hidden: !isWorking,
        'aria-label': workLabel, title: workLabel }),
      h('span', { class: 'pt-bgjob-dots', role: 'img', hidden: !isBgJob,
        'aria-label': bgLabel, title: bgLabel },
        h('i'), h('i'), h('i')),
      h('span', { class: 'pt-fsubj', text: f.subject || tp('pt.thread_num', { id: f.thread_id }) }),
      newPill(f.thread_id, f, true),
      // The pill of the next active wake-up of the thread.
      forYouPill(f.next_wakeup),
      pin(f.thread_id, f),
      forYouCorner(f, h('span', { class: 'pt-fage', text: (f.suivi ? tp('pt.followed_prefix') : '') + ago(f.last_activity_at) }))),
    // A "Waiting" thread says what for and since when.
    waitingLine(f, 'pt-waiting'),
    f.goal ? h('div', { class: 'pt-goal' }, h('span', { class: 'k', text: tp('pt.goal') }), f.goal)
      : h('div', { class: 'pt-goal none', text: tp('pt.no_goal') }),
    // A voluntary departure among the last messages shows on the card (icon, session color,
    // reason).
    departure ? previewDepartureEl(departure, 'pt-depart') : null,
    latest && !departureOf(latest) ? h('div', { class: 'pt-x' },
      h('span', { class: 'pt-xh', title: sessionAddress(excerptAuthor(latest)) }, doSessionName(excerptAuthor(latest)),
        excerptAge(latest)),
      // The excerpt as plain text (no ** nor `, no agents' line).
      h('div', { class: 'pt-xt', text: readableExcerpt(latest.excerpt) || '—' })) : null,
    // The "Open thread" button is gone: the card opens. A thread the user does not take
    // part in (only followed, or between agents) has no action row. The presets menu lives
    // in the row: anchor of the floating panel, out of the flow.
    takesPart ? h('div', { class: 'pt-fact' }, whereAt, buttons, write, more, pmenu) : null,
    box, panelG, status);
  card.addEventListener('mousedown', () => { bottomAtSel = String(window.getSelection() || ''); });
  card.addEventListener('click', () => {
    const sel = String(window.getSelection() || '');
    if (sel || bottomAtSel) { bottomAtSel = ''; return; }
    open();
  });
  // Enter opens the focused card, only it: typing in the writing area stays typing.
  card.addEventListener('keydown', (ev) => {
    if (ev.target !== card || ev.key !== 'Enter') return;
    open();
  });
  card.__serverWorking = wInfo.active;
  card.__workingLabel = workLabel;
  card.__serverBgJob = bgInfo.active;
  card.__bgJobLabel = bgLabel;
  return card;
}

/**
 * The cards of the threads in `fils`, in the order given: those that did not move keep their
 * node. Returns a Map thread -> node.
 */
export function threadsCards(threads) {
  const wantedOnes = threads.map((f) => ({ cle: f.thread_id,
    sig: threadSignature(f, unreadThread(f.thread_id, f)) }));
  const before = new Map([...ptState.threadsEls].map(([tid, c]) => [tid, c.sig]));
  const d = compareKeys(before, wantedOnes);
  for (const tid of d.parties) ptState.threadsEls.delete(tid);
  const sigs = new Map(wantedOnes.map((v) => [v.cle, v.sig]));
  const out = new Map();
  for (const f of threads) {
    if (!d.gardees.includes(f.thread_id)) ptState.threadsEls.set(f.thread_id, { sig: sigs.get(f.thread_id), el: ptThread(f, false) });
    out.set(f.thread_id, ptState.threadsEls.get(f.thread_id).el);
  }
  return out;
}

/**
 * Threads under the decisions; "Your threads" is only a section title now, with its count:
 * the former header folded the whole list in one click and left an empty screen. Groups
 * (Pinned, My threads, Waiting, Background, Quiet) keep their own folding; the former
 * overall preference (`odea.pt-fils`) is no longer read: the screen starts unfolded.
 */
export function ptThreadsReplies(bottom, data) {
  const newOnes = data.threads.filter((f) => unreadThread(f.thread_id, f)).length;
  bottom.appendChild(h('div', { class: 'pt-threadshead titre' },
    h('span', { class: 'pt-filstete-t', text: t('pt.your_threads') }),
    h('span', { class: 'sub', text: tn('threads.count', data.threads.length) }),
    newOnes ? h('span', { class: 'pt-filsnv', text: tn('pt.threads_new', newOnes) }) : null,
    h('button', {
      class: 'btn primary small nf-button pt-nf-btn', type: 'button',
      text: tp('threads.new_btn'),
      title: tp('threads.new_title'),
      onclick: () => openNewThread(),
    })));
  const cards = threadsCards(data.threads);
  if (!data.threads.length) {
    bottom.appendChild(h('div', { class: 'empty', text: tp('pt.no_thread') }));
    return;
  }
  // the same arrangement as the thread column (drawSections): a thread the user does not
  // take part in, followed or between agents, goes under "Between agents"
  for (const s of classifyThreads(data.threads, { maintenantMs: now(), participe: forYouThreadTakesPart,
    nonLu: (f) => unreadThread(/** @type {{ thread_id?: number }} */ (f).thread_id, f) })) {
    bottom.appendChild(sectionHeader(s, 'pourtoi', () => ptState.callbacks.redrawThreads(true)));
    if (foldedSection(s, 'pourtoi')) continue;
    const grid = h('div', { class: 'pt-threads' });
    for (const f of s.items) grid.appendChild(cards.get(/** @type {{ thread_id?: number }} */ (f).thread_id));
    bottom.appendChild(grid);
  }
}
