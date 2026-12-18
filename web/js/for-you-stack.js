/*
 * Odea v2 — the user's interface, for-you-stack.js:
 * the "For You" decision card pile: top decision card, single/multi-choice option selection
 * and keyboard shortcuts, ghost cards, "Next up" / "Later" pills, swipe gestures on phones,
 * and stack advancement after an answer or close.
 *
 * Imports `for-you-shared.js`; never imports `for-you.js` or sibling `for-you-*.js` modules.
 */

import { $, $$, api, sessionAddress, clear, h, navigate, sessionStyle } from './core.js';
import { refNodes, refPlainText, renderText } from './messages.js';
import { tn, tp } from './i18n-pure.js';
import {
  cardAction, questionSignature, questionAuthor as questionCardAuthor, enterSends,
  afterWithdrawal, classifyGesture, currentItem, splitOption, keepAlive, selectionState,
  initials, bodyMode, stackOrder, later, progressValue, bringBackLate, CLICK_THRESHOLD,
  following, questionTitle,
} from './for-you-pure.js';
import { t } from './i18n.js';
import {
  PHONE, ptState, readLater, writeLater, forYouCorner, doIcon, shortAge, authorSmall,
  doQuestionAuthor, questionAuthor, goalOf, threadBut,
} from './for-you-shared.js';

/** The badge of an author: their initials, in the color of their session. */
function authorPill(q) {
  return h('span', { class: 'pt-av', 'aria-hidden': 'true', text: initials(doQuestionAuthor(q)),
    style: sessionStyle(q.author_session_code, q.author_repo) });
}

/**
 * Draws the pile: counts, progress, the top card (on phones, two ghost cards behind), its
 * actions, then the following ones summarized and the questions put later. Empty pile: the
 * end tick.
 */
export function drawStack(zone) {
  // The top card stays in place while its question has not changed (node, typed text, fold,
  // formulas); only another question enters.
  const beforeAbove = $('.pt-card.above', zone);
  const before = beforeAbove && !beforeAbove.classList.contains('sortie') && !beforeAbove.style.transform
    ? { rid: Number(beforeAbove.dataset.rid), sig: beforeAbove.dataset.sig } : null;
  const beforeActions = $('.pt-actions', zone);
  const data = ptState.data || { questions: [] };
  const aliveOnes = data.questions.filter((q) => !ptState.done.has(q.request_id));
  const allAlive = (data.all_questions || data.questions).filter((q) => !ptState.done.has(q.request_id));
  const laterIds = keepAlive(readLater(), allAlive.map((q) => q.request_id));
  if (ptState.data && !ptState.err) writeLater(laterIds);
  const { aTrancher: toDecide, tard: laterList } = stackOrder(aliveOnes, laterIds);
  ptState.order = toDecide.map((q) => q.request_id);
  ptState.current = currentItem(ptState.order, ptState.current);
  const here = toDecide.find((q) => q.request_id === ptState.current) || null;
  const facts = ptState.done.size;
  const sig = here ? questionSignature(here, goalOf(here.thread_id)) : null;
  const action = cardAction(before, here ? { rid: here.request_id, sig } : null);
  if (action === 'garder') { beforeAbove.remove(); if (beforeActions) beforeActions.remove(); }
  clear(zone);

  if (toDecide.length || laterList.length || facts) {
    const pill = (text, n, on) => h('span', { class: 'pt-pill-line' + (on ? ' on' : '') }, text, h('b', { text: String(n) }));
    // On phones, "Later N" is a button that puts these questions back into the pile (the
    // desktop pill row is hidden there); on desktop, the pill stays a count, the button does
    // not show.
    zone.appendChild(h('div', { class: 'pt-stacks' },
      pill(t('pt.to_decide'), toDecide.length, true),
      laterList.length ? [h('span', { class: 'pt-pill-line pt-pill-account' }, t('pt.later'), h('b', { text: String(laterList.length) })),
        h('button', { class: 'pt-pill-line pt-pill-resume', type: 'button', onclick: () => resumeLater(zone),
          'aria-label': tp('pt.resume_later', { quoi: laterSentence(laterList.length) }) },
        t('pt.later'), h('b', { text: String(laterList.length) }), h('span', { class: 'pt-pill-rep', 'aria-hidden': 'true', text: t('pt.resume') }))]
        : pill(t('pt.later'), 0),
      pill(t('pt.decided'), facts)));
    const p = progressValue(facts, toDecide.length, laterList.length, here ? ptState.order.indexOf(here.request_id) : -1);
    zone.appendChild(p.segments
      ? h('div', { class: 'pt-prog', 'aria-hidden': 'true' }, p.segments.map((c) => h('i', { class: c || null })))
      : h('div', { class: 'pt-prog continuous', 'aria-hidden': 'true' },
        h('i', { class: 'fait', style: `flex-grow:${p.part}` }), h('i', { style: `flex-grow:${1 - p.part}` })));
  }

  if (!here && !facts && !laterList.length) return; // the header line says what the page is waiting for
  const scene = h('div', { class: 'pt-scene' + (here ? '' : ' fin') });
  if (here) {
    const behind = toDecide.length - 1;
    if (behind >= 2) scene.appendChild(h('div', { class: 'pt-card pt-ghost f2', 'aria-hidden': 'true' }));
    if (behind >= 1) scene.appendChild(h('div', { class: 'pt-card pt-ghost f1', 'aria-hidden': 'true' }));
    const card = action === 'garder' ? beforeAbove : decisionCard(here, zone);
    scene.appendChild(card);
    card.dataset.sig = sig;
    if (action === 'entrer') {
      card.classList.add('entree');
      card.addEventListener('animationend', () => card.classList.remove('entree'), { once: true });
    }
  } else {
    scene.appendChild(stackBottom(facts, laterList.length, zone));
  }
  zone.appendChild(scene);
  if (here && action === 'garder' && beforeActions) {
    $('.pt-g.suiv', beforeActions).disabled = ptState.order.length < 2;
    zone.appendChild(beforeActions);
  } else if (here) zone.appendChild(stackActions(here, zone));

  // The following ones and "later" as pills, in the row under the title, next to the alerts
  // (on phones the row is hidden: the next ones stay behind the card, the "Next" button is
  // enough).
  const then = $('#view-pourtoi .pt-then');
  if (then) {
    const q = $('.pt-then-q', then);
    const next = toDecide.filter((x) => x !== here);
    if (q) {
      clear(q);
      for (const x of next) q.appendChild(questionPill(x, zone, false));
      for (const x of laterList) q.appendChild(questionPill(x, zone, true));
      q.hidden = !next.length && !laterList.length;
    }
    const kicker = $('.pt-kicker', then);
    if (kicker) kicker.hidden = q ? q.hidden : true;
    if (!ptState.annexesInHero) for (const a of ptState.annexesThen) then.appendChild(a);
    then.hidden = ptState.annexesInHero || !q || (q.hidden && !ptState.annexesThen.length);
  }
  // Measured once placed, on phones only: a card whose options overflow takes their height;
  // the body folds if it exceeds, unless unfolded.
  requestAnimationFrame(() => {
    const above = $('.pt-card.above', zone);
    if (!above) return;
    const tel = PHONE.matches;
    if (tel && above.scrollHeight > above.clientHeight + 2) above.classList.add('tall');
    const c = $('.pt-cbody', above);
    if (!c) return;
    const expanded = ptState.expanded.has(Number(above.dataset.rid));
    const mode = bodyMode(tel, expanded, !expanded && c.scrollHeight > c.clientHeight + 2);
    c.classList.toggle('entier', mode === 'entier');
    const read = $('.pt-read', above);
    if (read) read.hidden = mode === 'entier';
  });
}

/**
 * The end tick: everything is decided; what remains "later" is listed below.
 */
function stackBottom(facts, laterN, zone) {
  let title, text;
  if (laterN) {
    title = tp('pt.pile_done_now');
    text = tn('pt.kept_for_later', laterN)
      + (facts ? `, ${tn('pt.decided_here', facts)}` : '.');
  } else {
    title = tp('pt.pile_all_done');
    text = tn('pt.decided_here', facts);
  }
  return h('div', { class: 'pt-end' },
    h('div', { class: 'pt-end-halo' }, doIcon('coche')),
    h('h2', { class: 'pt-end-t', text: title }),
    h('p', { class: 'pt-end-p', text: text }),
    // On phones only (hidden on desktop, which has its pill row), the action that reopens
    // what is kept for later.
    laterN ? h('button', { class: 'btn pt-end-resume', type: 'button', onclick: () => resumeLater(zone),
      text: tp('pt.resume_later', { quoi: laterSentence(laterN) }) }) : null);
}

/** "the question", "the 6 questions": what the action takes back. */
function laterSentence(n) {
  return tn('pt.later_q_phrase', n);
}

/**
 * Everything "later" comes back into the pile, at its place (the pile order does not
 * change); empty pile, the first set aside goes on top.
 */
function resumeLater(zone) {
  const ids = readLater();
  writeLater([]);
  if (ptState.current == null || !ptState.order.includes(ptState.current)) ptState.current = ids[0] ?? null;
  drawStack(zone);
}

/**
 * A decision as a card: who, since when and in which thread; the title, the body (whole on
 * desktop, foldable on phones); the options as large buttons in three columns. "Choose, then
 * send": tapping an option selects it (cyan) without sending anything, the text field takes
 * over, the button becomes "Send B"; Enter sends, Escape or a second tap cancels the choice,
 * tapping another option changes it. Below, always: free text and Send (`ptQuestion`), "several choices"
 * (tapping checks) and "close the question". The fold, the "several choices" mode and the
 * selection survive a redrawn card, the selection through the draft
 * (`odea.pt.<request_id>`), like the text.
 */
function decisionCard(q, zone) {
  const rid = q.request_id;
  const { titre: title, corps: body } = questionTitle(q.content);
  const stat = h('div', { class: 'pt-qstat', role: 'alert' });
  const expanded = ptState.expanded.has(rid);
  const bodyEl = body ? h('div', { class: 'pt-cbody pt-qtext' + (expanded ? ' deplie' : '') }, renderText(body)) : null;
  const read = bodyEl ? h('button', { class: 'pt-read', type: 'button', text: expanded ? tp('pt.fold') : tp('pt.read_all'),
    hidden: !expanded }) : null;
  if (read) {
    read.addEventListener('click', () => {
      const opened = !ptState.expanded.has(rid);
      if (opened) ptState.expanded.add(rid); else ptState.expanded.delete(rid);
      bodyEl.classList.toggle('deplie', opened);
      read.textContent = opened ? tp('pt.fold') : tp('pt.read_all');
    });
  }
  const options = q.options || [];
  const form = ptState.callbacks.ptQuestion(q, options.length ? { rows: '2' } : { placeholder: tp('pt.your_opinion'), rows: '4' });
  const slots = () => $$('.pt-opt input', form);
  const checkedList = () => slots().map((b, i) => (b.checked ? i : -1)).filter((i) => i >= 0);
  const button = $('.pt-reply .btn.primary', form);
  const field = $('.pt-text', form);
  const opts = options.length ? h('div', { class: 'pt-copts' }, options.map((o, i) => {
    const d = splitOption(o);
    const reco = q.recommended === i;
    return h('button', { class: 'pt-copt' + (reco ? ' reco' : ''), type: 'button', dataset: { i: String(i) },
      onclick: () => touchOption(i) },
    h('span', { class: 'pt-k', text: String.fromCharCode(65 + i) }),
    h('span', { class: 'pt-copt-t' }, h('span', { class: 'pt-copt-l' }, refNodes(d.titre, true)),
      d.detail ? h('span', { class: 'pt-copt-d' }, refNodes(d.detail, true)) : null),
    reco ? h('span', { class: 'pt-advice', text: t('pt.recommended_badge') }) : null);
  })) : null;
  /**
   * The visual state from the boxes: the chosen option in cyan and the label "Send B" (the
   * state comes from `etatSelection`, tested apart).
   */
  function updateSelection() {
    const multi = card.classList.contains('multi');
    slots().forEach((b, i) => {
      const bt = opts && $(`.pt-copt[data-i="${i}"]`, opts);
      if (!bt) return;
      const chosenOne = !multi && b.checked;
      bt.classList.toggle('chosen', chosenOne);
      bt.classList.toggle('checked', multi && b.checked);
      // A single choice says yes with its key: the letter becomes a filled check.
      // "Several choices" keeps every letter, its ticks sit on the side.
      const key = $('.pt-k', bt);
      if (key) key.textContent = chosenOne ? '✓' : String.fromCharCode(65 + i);
      bt.setAttribute('aria-pressed', String(b.checked));
      const reco = q.recommended === i;
      bt.title = multi ? tp('pt.opt_tip_multi')
        : reco ? tp('pt.opt_tip_reco')
          : tp('pt.opt_tip_single');
    });
    const state = selectionState({ coches: checkedList(), multi });
    if (button) {
      const chosen = !multi && state.o.length ? String.fromCharCode(65 + state.o[0]) : null;
      clear(button);
      button.appendChild(h('span', { text: chosen ? t('pt.send_letter', { l: chosen }) : t('pt.send') }));
      if (chosen) button.appendChild(h('span', { class: 'pt-env-hint', text: 'Enter · Esc' }));
      button.classList.toggle('with-choice', !!chosen);
    }
  }
  /**
   * Sets the state in the boxes (the draft follows through the change event), redraws, and
   * when one has just chosen, gives the field focus.
   */
  function putDown(state, mainTaken) {
    slots().forEach((b, i) => {
      const on = state.o.includes(i);
      if (b.checked !== on) { b.checked = on; b.dispatchEvent(new Event('change')); }
    });
    updateSelection();
    if (mainTaken && field) field.focus();
  }
  function touchOption(i) {
    const multi = card.classList.contains('multi');
    const state = selectionState({ coches: checkedList(), touchee: i, multi });
    // On phones the field does not take the focus: the on-screen keyboard would cover the
    // options.
    putDown(state, !multi && !PHONE.matches && state.o.length > 0);
  }
  function cancelSelection() {
    if (!checkedList().length) return;
    putDown(selectionState({ coches: checkedList(), annuler: true }));
  }
  /** Leaving "several choices" unchecks everything: a hidden check never leaves. */
  function putMulti(yes) {
    card.classList.toggle('multi', yes);
    if (yes) ptState.multi.add(rid);
    else {
      ptState.multi.delete(rid);
      for (const b of slots()) if (b.checked) { b.checked = false; b.dispatchEvent(new Event('change')); }
    }
    if (multiB) {
      multiB.textContent = yes ? t('pt.single') : t('pt.multi');
      multiB.setAttribute('aria-pressed', String(yes));
    }
    updateSelection();
  }
  const multiB = options.length > 1 ? h('button', { class: 'pt-multi-b', type: 'button',
    text: t('pt.multi'), 'aria-pressed': 'false',
    title: tp('pt.multi_tip'),
    onclick: () => putMulti(!card.classList.contains('multi')) }) : null;
  if (multiB) $('.pt-qhead .pt-fill', form).before(multiB);

  // Enter (without Shift) sends from the field; Escape cancels the choice, wherever it is
  // typed on the card: the selection is never lost by accident, it shows (cyan) and is
  // undone with one key.
  // On phones, Enter makes a new line; the button sends.
  field.addEventListener('keydown', (ev) => {
    // A held Enter (the one that chose the option) neither sends nor adds lines.
    if (enterSends(ev.key, ev.shiftKey, PHONE.matches)) {
      ev.preventDefault();
      if (enterSends(ev.key, ev.shiftKey, PHONE.matches, ev.repeat)) button.click();
    }
  });

  const card = h('article', { class: 'pt-card above', dataset: { rid: String(rid) },
    'aria-label': title ? refPlainText(title) : tp('pt.decision_aria') },
  h('div', { class: 'pt-stamp tard', 'aria-hidden': 'true', text: tp('pt.later') }),
  h('div', { class: 'pt-stamp suiv', 'aria-hidden': 'true', text: tp('pt.next_card') }),
  h('div', { class: 'pt-stamp ok', 'aria-hidden': 'true', text: tp('pt.stamp_sent') }),
  h('div', { class: 'pt-cwho', title: q.author_handle ? sessionAddress(questionAuthor(q)) : '' },
    authorPill(q),
    h('b', { class: 'pt-cname', text: doQuestionAuthor(q) }),
    h('button', { class: 'pt-cfil', type: 'button', title: threadBut(q.thread_id),
      text: `· ${q.thread_subject || `fil #${q.thread_id}`}`, onclick: () => navigate(`/threads/${q.thread_id}`) }),
    q.late ? h('span', { class: 'tag pt-late', text: tp('pt.late_tag') }) : null,
    forYouCorner(q, h('span', { class: 'pt-cage', dataset: { rid: String(rid) }, text: shortAge(q) }))),
  authorSmall(questionCardAuthor(q)),
  title ? h('h2', { class: 'pt-ctitle' }, refNodes(title)) : null,
  bodyEl, read, opts, h('div', { class: 'pt-free' }, form), stat);
  card.addEventListener('keydown', (ev) => {
    if (ev.key !== 'Escape' || !checkedList().length) return;
    ev.preventDefault();
    ev.stopPropagation();
    cancelSelection();
  });
  // A draft may hold several ticks (from the thread): shown as such, never sent under the
  // label of a single choice.
  if (ptState.multi.has(rid) || checkedList().length > 1) putMulti(true);
  else updateSelection();
  armSwipe(card, zone);
  return card;
}

/**
 * A waiting decision as a pill (the following one or "later"): the thread and its number of
 * options. A click puts it on top and takes it out of "later".
 */
function questionPill(q, zone, isLater) {
  const n = (q.options || []).length;
  const put = () => {
    if (isLater) writeLater(bringBackLate(readLater(), q.request_id));
    ptState.current = q.request_id;
    drawStack(zone);
    const above = $('.pt-card.above', zone);
    if (above) above.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
  };
  const { titre: title } = questionTitle(q.content);
  const cleanTitle = title ? refPlainText(title) : '';
  return h('button', { class: 'pt-pill' + (isLater ? ' tard' : ''), type: 'button', onclick: put,
    title: (isLater ? tp('pt.put_back_pile') : tp('pt.put_on_top'))
      + (cleanTitle ? ` — ${cleanTitle}` : '') },
  h('span', { class: 'pt-pill-t', text: q.thread_subject || `fil #${q.thread_id}` }),
  h('span', { class: 'pt-pill-m', text: n ? tn('pt.n_options', n) : tp('pt.your_opinion_lc') }));
}

/** The three actions under the card: later, open the thread, next. */
function stackActions(q, zone) {
  const action = (cls, label, icon, f, off) => h('button', { class: `pt-g ${cls}`, type: 'button',
    disabled: off || null, onclick: f }, h('span', { class: 'pt-circle' }, doIcon(icon)), h('span', { text: label }));
  return h('div', { class: 'pt-actions' },
    action('tard', t('pt.later'), 'tard', () => push('tard', zone)),
    remindAction(q, zone),
    action('fil', t('pt.open_thread'), 'fil', () => navigate(`/threads/${q.thread_id}`)),
    action('suiv', t('pt.next_card'), 'suiv', () => push('suivante', zone), ptState.order.length < 2));
}

const REMIND_DELAYS = ['1h', '1d', '1w'];

/**
 * "Remind me": a separate button next to "Later". It offers three delays; the choice is stored
 * on the server (for every device), and the card leaves the pile only once the server confirms.
 */
function remindAction(q, zone) {
  const wrap = h('div', { class: 'pt-remind' });
  const err = h('span', { class: 'pt-remind-err', role: 'alert' });
  const main = h('button', { class: 'pt-g rappel', type: 'button', 'aria-expanded': 'false',
    onclick: () => {
      const open = wrap.classList.toggle('open');
      main.setAttribute('aria-expanded', String(open));
    } }, h('span', { class: 'pt-circle' }, doIcon('rappel')), h('span', { text: t('pt.remind_me') }));
  const menu = h('div', { class: 'pt-remind-menu', role: 'group', 'aria-label': t('pt.remind_me') },
    ...REMIND_DELAYS.map((d) => h('button', { class: 'btn', type: 'button', text: t(`pt.remind_${d}`),
      onclick: async () => {
        err.textContent = '';
        try {
          await api('POST', '/api/v3/ui/remind', { request_id: q.request_id, delay: d });
        } catch (e) {
          if (e.status !== 401) err.textContent = (e && e.message) || t('pt.remind_failed');
          return;
        }
        const rid = q.request_id;
        writeLater(bringBackLate(readLater(), rid)); // back from the reminder, it goes first, not last
        ptState.current = afterWithdrawal(ptState.order, rid);
        if (ptState.data && ptState.data.questions) {
          ptState.data.questions = ptState.data.questions.filter((x) => x.request_id !== rid);
        }
        exitCard($('.pt-card.above', zone), 'gauche', () => drawStack(zone));
      } })));
  wrap.append(main, menu, err);
  return wrap;
}

/**
 * "Later" or "Next" on the top card: it leaves (to the left, upward), the next one comes up.
 */
function push(direction, zone) {
  const rid = ptState.current;
  if (rid == null) return;
  if (direction === 'tard') {
    writeLater(later(readLater(), rid));
    ptState.current = afterWithdrawal(ptState.order, rid);
  } else {
    ptState.current = following(ptState.order, rid);
  }
  exitCard($('.pt-card.above', zone), direction === 'tard' ? 'gauche' : 'haut', () => drawStack(zone));
}

/**
 * The card leaves in one direction, then `apres` redraws (right away without motion, or if
 * the card is gone).
 */
function exitCard(card, direction, after) {
  if (!card || !card.isConnected || window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
    after();
    return;
  }
  card.classList.add('sortie');
  card.style.transform = direction === 'gauche' ? 'translate(-130%, 24px) rotate(-14deg)' : 'translateY(-115%)';
  setTimeout(() => { if (card.isConnected) after(); }, 280);
}

/**
 * An answer sent from here (option tapped, form, closing): the pile advances if the card was
 * on top. Also from the thread screen, where the hidden pile follows.
 */
export function afterStack(rid) {
  const zone = $('#view-pourtoi .pt-stack');
  if (!zone) return;
  const aboveWas = ptState.current === rid;
  if (aboveWas) ptState.current = afterWithdrawal(ptState.order, rid);
  const next = () => { if (zone.isConnected) { drawStack(zone); ptState.callbacks.ptUpdateOnPlace(); } };
  const card = $(`.pt-card.above[data-rid="${rid}"]`, zone);
  if (card && aboveWas) setTimeout(() => exitCard(card, 'haut', next), 450);
  else next();
}

/**
 * With a finger, on phones: swipe left = later, up = next. As soon as the finger has moved
 * beyond the tap threshold, the following click is swallowed: an option never leaves from a
 * swipe.
 */
function armSwipe(card, zone) {
  let id = null, x0 = 0, y0 = 0, dx = 0, dy = 0, traveled = 0, swiped = false, swallow = false;
  card.addEventListener('pointerdown', (ev) => {
    swallow = false;
    if (ev.pointerType === 'mouse' || !PHONE.matches || id !== null) return;
    if (ev.target.closest('textarea, input, select, .pt-free')) return;
    id = ev.pointerId; x0 = ev.clientX; y0 = ev.clientY; dx = 0; dy = 0; traveled = 0; swiped = false;
  });
  card.addEventListener('pointermove', (ev) => {
    if (ev.pointerId !== id) return;
    dx = ev.clientX - x0; dy = ev.clientY - y0;
    traveled = Math.max(traveled, Math.hypot(dx, dy));
    if (!swiped && traveled >= CLICK_THRESHOLD) {
      swiped = true;
      try { card.setPointerCapture(id); } catch (e) { /* the finger is already gone */ }
      card.classList.add('swipe');
    }
    if (!swiped) return;
    card.style.transform = `translate(${dx}px, ${Math.min(0, dy)}px) rotate(${dx / 16}deg)`;
    const toward = classifyGesture(dx, dy, traveled);
    card.dataset.vers = toward === 'tard' || toward === 'suivante' ? toward
      : dx < -CLICK_THRESHOLD * 4 && -dx > -dy ? 'presque-tard' : dy < -CLICK_THRESHOLD * 4 ? 'presque-suivante' : '';
  });
  const end = (ev) => {
    if (ev.pointerId !== id) return;
    id = null;
    if (!swiped) return;
    swallow = true;
    setTimeout(() => { swallow = false; }, 400);
    card.classList.remove('swipe');
    delete card.dataset.vers;
    const g = ev.type === 'pointercancel' ? 'rien' : classifyGesture(dx, dy, traveled);
    if (g === 'tard' || g === 'suivante') push(g, zone);
    else card.style.transform = '';
  };
  card.addEventListener('pointerup', end);
  card.addEventListener('pointercancel', end);
  card.addEventListener('click', (ev) => {
    if (!swallow) return;
    swallow = false;
    ev.preventDefault();
    ev.stopPropagation();
  }, true);
}
