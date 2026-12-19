/*
 * Odea v2 — thread-composer.js:
 * Bottom message composer for an open thread: draft persistence, local-first posting with
 * retry/resume recovery, presets shortcuts, emoji/attachment/sketch/secret tools, quick-reply
 * and passage-quote targeting, image-reply wiring, and full-page file drop overlay.
 *
 * Native ES module, no build tool; imports thread-prefs.js only.
 */

import { $, $$, clear, h, HUMAN_TYPE } from './core.js';
import { attachmentsZone, wireRepo } from './attachments.js';
import { pendingAttachments, readableSize, SIZE_MAX } from './attachments-pure.js';
import { forAgents, forPicker, forTargets, forValue, lengthWarning, loadPresets,
  presetsBus, zoneEmojis } from './composer.js';
import { messageLimitErrorText, messageTooLong } from './message-length-pure.js';
import { ptPost } from './for-you.js';
import { t as tr } from './i18n.js';
import { localizeServerText, tp } from './i18n-pure.js';
import { authorName, messageEl, msgsById, renderMermaid } from './messages.js';
import { presetsPanel } from './presets-ui.js';
import { excerpt, passageOf, QUOTABLE_SELECTOR, quickReplyState, resolveReplyTarget,
  withQuote } from './quote-pure.js';
import { zoneSecret } from './secret.js';
import { clearDraftAfter, createLocalMessage, rowSignature, shortcutFor,
  shortcutRow } from './shortcuts-pure.js';
import { sketchZone } from './sketch.js';
import { onAnswer } from './viewer.js';
import { getHumanHandle, ic, keepThread, threadDraft } from './thread-prefs.js';

const composerWaiting = pendingAttachments();
const imageAnswers = new Map();

/** Prepares the reply to a message carrying `attachment` in the composer of thread `tid`. */
export function prepareAnswerImage(tid, attachment) {
  imageAnswers.set(tid, { message_id: attachment.message_id, nom: attachment.name });
  const zone = [...$$('.composer')].find((z) => z.dataset.fil === String(tid));
  if (!zone) return;
  zone.__majReponse();
  const ta = zone.querySelector('.cmp-text');
  zone.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
  if (ta) ta.focus({ preventScroll: true });
}
onAnswer(prepareAnswerImage);

function prepareQuote(tid, mid, crossing, message = null) {
  if (!passageOf(crossing)) return;
  imageAnswers.set(tid, { message_id: mid, citation: crossing });
  const zone = [...$$('.composer')].find((z) => z.dataset.fil === String(tid));
  if (!zone) return;
  zone.__majReponse();
  if (zone.__ciblerAuteur && message && message.author) zone.__ciblerAuteur(message.author);
  const ta = zone.querySelector('.cmp-text');
  zone.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
  if (ta) ta.focus({ preventScroll: true });
}

function prepareReplyMessage(tid, m) {
  const state = quickReplyState(m, authorName(m && m.author));
  if (!state) return;
  imageAnswers.set(tid, state);
  const zone = [...$$('.composer')].find((z) => z.dataset.fil === String(tid));
  if (!zone) return;
  zone.__majReponse();
  if (zone.__ciblerAuteur && m.author) zone.__ciblerAuteur(m.author);
  const ta = zone.querySelector('.cmp-text');
  zone.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
  if (ta) ta.focus({ preventScroll: true });
}

function messageZone(msg) {
  for (let p = msg.parentElement; p; p = p.parentElement) {
    const z = p.querySelector('.composer[data-fil]');
    if (z) return z;
  }
  return null;
}

addEventListener('odea:citer', (ev) => {
  const { el, tid, mid, message, passage: crossing } = /** @type {CustomEvent} */ (ev).detail || {};
  if (tid != null && mid != null && crossing) {
    prepareQuote(Number(tid), Number(mid), crossing, message || null);
    return;
  }
  // Without a thread id (UI message payloads do not always carry `thread_id`), the thread is
  // found from the message card: the given element if still attached, else the live card.
  const attached = el && el.isConnected && el.closest ? el.closest('.msg[data-mid]') : null;
  const msg = attached || (mid != null ? document.querySelector(`.msg[data-mid="${Number(mid)}"]`) : null);
  const zone = msg && messageZone(msg);
  if (zone) prepareQuote(Number(zone.dataset.fil), Number(msg.dataset.mid), crossing, message || null);
});

let quoteButton = null;
let quoteTarget = null;

function quotableSelection() {
  const s = getSelection();
  if (!s || s.isCollapsed || !s.rangeCount) return null;
  const r = s.getRangeAt(0);
  const node = (n) => (n && n.nodeType === 1 ? n : n && n.parentElement);
  const body = node(r.commonAncestorContainer)?.closest(QUOTABLE_SELECTOR);
  const msg = body && body.closest('.msg[data-mid]');
  if (!msg || msg.classList.contains('msg-deleted')) return null;
  const zone = messageZone(msg);
  if (!zone) return null;
  const crossing = s.toString();
  if (!passageOf(crossing)) return null;
  const rectList = r.getClientRects();
  const rect = rectList.length ? rectList[rectList.length - 1] : r.getBoundingClientRect();
  return { tid: Number(zone.dataset.fil), mid: Number(msg.dataset.mid), passage: crossing, rect,
    haut: (rectList.length ? rectList[0] : rect).top };
}

function placeButtonQuote() {
  const c = quotableSelection();
  quoteTarget = c;
  if (!c) { if (quoteButton) quoteButton.hidden = true; return; }
  if (!quoteButton) {
    quoteButton = h('button', { class: 'btn small primary quoted-answer', type: 'button',
      title: tp('fil.quote_reply_tip') }, tp('fil.quote_reply'));
    quoteButton.addEventListener('mousedown', (ev) => ev.preventDefault());
    quoteButton.addEventListener('click', () => {
      const cc = quoteTarget;
      quoteButton.hidden = true;
      if (!cc) return;
      getSelection().removeAllRanges();
      prepareQuote(cc.tid, cc.mid, cc.passage);
    });
    document.body.appendChild(quoteButton);
  }
  quoteButton.hidden = false;
  const finger = matchMedia('(pointer: coarse)').matches;
  const bw = quoteButton.offsetWidth || 100;
  const bh = quoteButton.offsetHeight || 30;
  let top = finger ? c.rect.bottom + 28 : c.haut - bh - 6;
  if (top < 4) top = c.rect.bottom + 6;
  if (top + bh > innerHeight - 4) top = Math.max(4, c.haut - bh - 6);
  const left = Math.min(Math.max(4, c.rect.right - bw / 2), innerWidth - bw - 4);
  quoteButton.style.top = `${Math.round(top)}px`;
  quoteButton.style.left = `${Math.round(left)}px`;
}

let quoteWaiting = 0;
const followSelection = () => {
  clearTimeout(quoteWaiting);
  quoteWaiting = setTimeout(placeButtonQuote, 120);
};
document.addEventListener('selectionchange', followSelection);
addEventListener('scroll', () => { if (quoteButton && !quoteButton.hidden) placeButtonQuote(); },
  { capture: true, passive: true });
addEventListener('resize', followSelection);
addEventListener('odea:reponse-image', (ev) => {
  const { tid, piece: attachment } = /** @type {CustomEvent} */ (ev).detail || {};
  if (tid && attachment) prepareAnswerImage(tid, attachment);
});
addEventListener('odea:repondre-message', (ev) => {
  const { tid, message } = /** @type {CustomEvent} */ (ev).detail || {};
  if (tid && message) prepareReplyMessage(tid, message);
});

const THUMB_INPUT = '(max-width: 899px)';
const thumbMq = matchMedia(THUMB_INPUT);
thumbMq.addEventListener('change', () => {
  $$('.composer').forEach((z) => { if (z.__disposer) z.__disposer(); });
});

/** Builds the composer for an open thread where the human participates. */
export function compose(t, { getTrackingThread, goAtBottom }) {
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const ta = h('textarea', { class: 'cmp-text', rows: '1', 'aria-label': tp('fil.message_aria') });
  let prefill = '';
  try {
    prefill = sessionStorage.getItem(`odea.prefill.${t.id}`) || '';
    if (prefill) sessionStorage.removeItem(`odea.prefill.${t.id}`);
  } catch (e) {}
  ta.value = prefill || threadDraft(t.id);
  if (prefill) {
    keepThread(t.id, prefill);
    requestAnimationFrame(() => { ta.focus(); ta.setSelectionRange(ta.value.length, ta.value.length); });
  }
  const warning = lengthWarning(ta);
  const adjust = () => {
    if (!ta.isConnected) return;
    ta.style.height = 'auto';
    ta.style.height = `${Math.min(ta.scrollHeight + 2, Math.round(innerHeight * 0.4))}px`;
  };
  ta.addEventListener('input', () => { keepThread(t.id, ta.value); adjust(); });
  const send = h('button', { class: 'btn primary cmp-send', type: 'button', 'aria-label': tr('pt.send'),
    title: `${tr('pt.send')} (Ctrl + Enter)` }, ic('envoi'), h('span', { class: 'cmp-send-t', text: tr('pt.send') }));
  let currentParticipants = t.participants || [];
  const activeTargets = () => forTargets(currentParticipants)
    .filter((p) => !p.session_ended_at && !p.ended_at && !p.departed_at);
  forAgents.set(t.id, Promise.resolve(activeTargets()));
  const forWhom = forPicker(t.id);
  const warningBox = h('div', { class: 'cmp-warning', role: 'note' });
  const updateWarning = () => {
    const v = forWhom.sel.value;
    const lines = activeTargets()
      .filter((p) => p.warning && (!v || forValue(p) === v))
      .map((p) => h('div', { text: `⚠ ${localizeServerText(p.warning)}` }));
    clear(warningBox).append(...lines);
  };
  forWhom.sel.addEventListener('change', updateWarning);
  updateWarning();
  let sketch = null;
  const attachments = attachmentsZone(status, null, {
    surEditerImage: (entry) => { if (sketch) sketch.editerPieceEnAttente(entry); },
    enAttente: composerWaiting.of(t.id),
  });
  sketch = sketchZone({ pieces: attachments, focusTexte: () => ta.focus() });
  const secret = zoneSecret(t.id);
  const answerEl = h('div', { class: 'cmp-answer', hidden: true });
  const updateAnswer = () => {
    const r = imageAnswers.get(t.id);
    clear(answerEl);
    answerEl.hidden = !r;
    if (!r) return;
    const withdraw = h('button', { class: 'cmp-attachment-x', type: 'button', text: '×',
      'aria-label': r.citation != null ? tp('fil.stop_quoting')
        : r.nom != null ? tp('fil.stop_replying_image')
          : tp('fil.stop_replying_message'),
      title: tp('fil.remove_btn') });
    withdraw.addEventListener('click', () => { imageAnswers.delete(t.id); updateAnswer(); ta.focus(); });
    answerEl.append(r.citation != null
      ? h('span', { class: 'cmp-answer-t cmp-quote', title: passageOf(r.citation) },
        tp('fil.reply_to_n', { n: r.message_id }), h('q', { text: excerpt(r.citation) }))
      : r.nom != null
        ? h('span', { class: 'cmp-answer-t' }, tp('fil.reply_to_image'), h('strong', { text: r.nom }))
        : h('span', { class: 'cmp-answer-t cmp-quote', title: r.preview || `#${r.message_id}` },
          tp('fil.reply_to_agent', { nom: r.author || `#${r.message_id}`, n: r.message_id }),
          r.preview ? h('span', { class: 'cmp-reply-preview', text: ` — ${r.preview}` }) : null),
    withdraw);
  };
  let seqLocal = 0;
  function localHumanAuthor() {
    const p = (t.participants || []).find((x) => x && x.agent_type === HUMAN_TYPE && !x.externe);
    if (p) return p;
    const hdl = getHumanHandle() || 'moi@agora';
    return { agent_type: HUMAN_TYPE, handle: hdl, name: hdl.split('@')[0] };
  }

  async function post(content, btn, keepDraft, aAnswers, keepPosition = false) {
    // Over the server cap: refuse before clearing the composer or posting a local message,
    // with the text kept and the limit named (message-length-pure.js). The server remains
    // the judge; the fallback in runSend covers a bound the client did not predict.
    const tooLong = messageTooLong(content);
    if (tooLong.tooLong) {
      clear(status).appendChild(h('div', { class: 'error-line', role: 'alert', text: tooLong.text }));
      warning.textContent = ''; // the status line carries the exact refusal; typing re-shows it
      return false;
    }
    const trackedThread = getTrackingThread();
    const f = trackedThread && trackedThread.id === t.id ? trackedThread : null;
    if (!f || !f.box || !f.box.isConnected) {
      if (btn) btn.disabled = true;
      const ok = await ptPost(t.id, content, status, null, shortcutFor(forWhom.sel.value), aAnswers);
      if (btn) btn.disabled = false;
      if (ok && !keepDraft) { ta.value = ''; keepThread(t.id, ''); warning.maj(); adjust(); }
      return !!ok;
    }

    const forTarget = shortcutFor(forWhom.sel.value);
    if (!keepDraft) {
      ta.value = '';
      keepThread(t.id, '');
      warning.maj();
      adjust();
    }
    toggleTray(false);
    clear(status);

    const localKeyName = `local-${Date.now()}-${++seqLocal}`;
    const mLocal = createLocalMessage({
      localKey: localKeyName,
      threadId: t.id,
      content,
      author: localHumanAuthor(),
      replyTo: aAnswers,
    });
    const empty = $(':scope > .empty', f.box);
    if (empty) empty.remove();
    let localEl = messageEl(mLocal, msgsById);
    f.box.appendChild(localEl);
    renderMermaid();
    // A passage reply while reading higher up keeps the reading position
    // (#711): no jump to the bottom, and the height stays frozen for the
    // poll delivering the confirmed message (same window as an inline
    // thread answer, thread-live.js) — the fresh pill at the bottom leads
    // back down to the new replies.
    if (keepPosition && !f.flux.__colle) f.flux.__reponseQuestion = Date.now();
    else goAtBottom(f.flux, true);

    const runSend = async () => {
      const res = await ptPost(t.id, content, null, null, forTarget, aAnswers, (e) => {
        // The server refused a length the client cap did not predict: put the text back in
        // the composer (the local message is dropped; retrying would fail the same way) and
        // name the server's own bound.
        const refusal = messageLimitErrorText(e, content, 'saisie.too_long');
        if (!refusal) return;
        ta.value = content;
        keepThread(t.id, content);
        warning.textContent = ''; // the status line carries the server's bound; typing re-shows it
        adjust();
        if (localEl.isConnected) localEl.remove();
        clear(status).appendChild(h('div', { class: 'error-line', role: 'alert', text: refusal }));
      });
      if (res) {
        if (typeof res === 'object' && typeof res.id === 'number') {
          msgsById.set(res.id, res);
          const alreadyByPoll = f.box.querySelector(`.msg[data-mid="${res.id}"]`);
          if (alreadyByPoll) {
            if (localEl.isConnected) localEl.remove();
            alreadyByPoll.replaceWith(messageEl(res, msgsById));
          } else if (localEl.isConnected) {
            const realEl = messageEl(res, msgsById);
            localEl.replaceWith(realEl);
          }
          renderMermaid();
          if (f.flux.__colle) goAtBottom(f.flux);
        } else if (localEl.isConnected) {
          localEl.remove();
        }
        return true;
      }
      if (localEl.isConnected) {
        localEl.classList.add('msg-local-echec');
        const dlv = $('.msg-dlv-local', localEl);
        if (dlv) dlv.remove();
        let errBar = $('.msg-local-err', localEl);
        if (errBar) errBar.remove();
        const btnRetry = h('button', { class: 'btn small', type: 'button', text: tp('fil.retry') });
        const resumeBtn = h('button', { class: 'link', type: 'button', text: tp('fil.resume_in_composer') });
        errBar = h('div', { class: 'msg-local-err', role: 'alert' },
          h('span', { text: tp('fil.send_failed') }),
          btnRetry,
          resumeBtn);
        btnRetry.addEventListener('click', () => {
          errBar.remove();
          localEl.classList.remove('msg-local-echec');
          localEl.appendChild(h('div', { class: 'msg-dlv msg-dlv-local', text: tp('fil.retrying') }));
          runSend();
        });
        resumeBtn.addEventListener('click', () => {
          const remainder = ta.value.trim();
          ta.value = remainder ? `${content}\n\n${remainder}` : content;
          keepThread(t.id, ta.value);
          warning.maj();
          adjust();
          localEl.remove();
          ta.focus();
        });
        localEl.appendChild(errBar);
        if (f.flux.__colle) goAtBottom(f.flux);
      }
      return false;
    };

    return runSend();
  }

  const management = presetsPanel();
  const row = h('div', { class: 'cmp-shortcuts', role: 'group', 'aria-label': tp('fil.shortcuts') });
  let fingerprint = '';
  function drawRow(presets) {
    const items = shortcutRow(presets);
    const sig = rowSignature(items);
    if (sig === fingerprint) return;
    fingerprint = sig;
    clear(row);
    for (const it of items) {
      if (it.type === 'plus') {
        const more = h('button', { class: 'btn small pt-more', type: 'button', text: '+',
          'aria-label': tp('fil.presets_aria'), 'aria-expanded': String(!management.panel.hidden),
          title: tp('fil.presets_tip') });
        more.addEventListener('click', () => {
          if (management.panel.hidden) management.ouvrir(); else management.fermer();
          more.setAttribute('aria-expanded', String(!management.panel.hidden));
        });
        row.appendChild(more);
        continue;
      }
      const b = h('button', { class: 'btn small cmp-rac', type: 'button',
        text: it.libelle,
        title: tp('fil.send_preset_tip') });
      b.addEventListener('click', () => post(it.contenu, b, !/** @type {any} */ (clearDraftAfter)(it)));
      row.appendChild(b);
    }
  }
  drawRow([]);
  let seen = false;
  const quit = presetsBus.abonner((items) => {
    if (row.isConnected) seen = true; else if (seen) { quit(); return; }
    drawRow(items);
  });
  loadPresets().then(drawRow, () => {});
  send.addEventListener('click', async () => {
    if (sketch && sketch.aContenuEnCours()) {
      send.disabled = true;
      try { await sketch.joindreAuMessage(); } finally { send.disabled = false; }
    }
    const c = ta.value.trim();
    if (!c && !attachments.nombre()) { ta.focus(); return; }
    if (attachments.nombre()) {
      send.disabled = true;
      const ok = await attachments.envoyer(t.id);
      send.disabled = false;
      if (!ok) return;
    }
    if (c) {
      const r = imageAnswers.get(t.id);
      const content = r && r.citation != null ? withQuote(r.citation, c) : c;
      post(content, send, false, r && r.message_id, !!(r && r.citation != null)).then((ok) => {
        if (ok && r) { imageAnswers.delete(t.id); updateAnswer(); }
      });
    }
  });
  ta.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); send.click(); }
  });
  const more = h('button', { class: 'cmp-more', type: 'button', 'aria-expanded': 'false',
    'aria-label': tp('fil.more_aria'),
    title: tp('fil.more_tip') }, ic('plus'));
  const tray = h('div', { class: 'cmp-tray', hidden: true });
  function toggleTray(open) {
    tray.hidden = !open;
    zone.classList.toggle('more-open', open);
    more.setAttribute('aria-expanded', String(open));
  }
  more.addEventListener('click', () => toggleTray(tray.hidden));
  const emojis = zoneEmojis(ta, () => { keepThread(t.id, ta.value); warning.maj(); adjust(); });
  const manageRac = h('button', { class: 'cmp-tool cmp-rac-manage', type: 'button',
    title: tp('fil.presets_tip') }, ic('eclair'), h('span', { text: tr('threads.shortcuts') }));
  manageRac.addEventListener('click', () => { if (management.panel.hidden) management.ouvrir(); else management.fermer(); });
  const kbd = h('span', { class: 'cmp-kbd', text: 'Ctrl ⏎', title: 'Ctrl + Enter' });
  const topRac = h('div', { class: 'cmp-rac-top' });
  const bar = h('div', { class: 'cmp-bar' });
  const box = h('div', { class: 'cmp-box' });
  const zone = h('div', { class: 'composer', dataset: { fil: String(t.id) } }, tray, management.panel,
    answerEl, topRac, sketch.enveloppe, box, secret.panneau, warning, warningBox, status, attachments.input);
  zone.__disposer = () => {
    emojis.fermer();
    if (thumbMq.matches) {
      clear(topRac);
      clear(tray).append(h('div', { class: 'cmp-pl-l' }, forWhom),
        h('div', { class: 'cmp-pl-g' }, attachments.bouton, sketch.bouton, secret.bouton),
        h('div', { class: 'cmp-pl-r' }, h('span', { class: 'cmp-kicker', text: tr('threads.shortcuts') }), row));
      clear(bar);
      clear(box).append(more, emojis.wrap, ta, send, attachments.liste);
      ta.placeholder = tr('threads.compose_ph_short');
    } else {
      toggleTray(false);
      clear(tray);
      clear(topRac).append(row);
      clear(bar).append(forWhom, emojis.wrap, attachments.bouton, sketch.bouton, secret.bouton, manageRac, h('span', { class: 'pt-fill' }), kbd, send);
      clear(box).append(ta, attachments.liste, bar);
      ta.placeholder = tr('threads.compose_ph');
    }
    adjust();
  };
  zone.__disposer();
  attachments.brancher(ta, zone);
  zone.__deposer = (files) => attachments.ajouter(files, false);
  zone.__majReponse = updateAnswer;
  zone.__ciblerAuteur = (author) => {
    const targets = activeTargets();
    if (forWhom.maj) forWhom.maj(targets);
    const chosen = resolveReplyTarget(author, targets.map(forValue));
    if (forWhom.choose) forWhom.choose(chosen);
    updateWarning();
  };
  zone.__ajuster = adjust;
  zone.__majParticipants = (participants) => {
    currentParticipants = participants || [];
    const targets = activeTargets();
    forAgents.set(t.id, Promise.resolve(targets));
    if (forWhom.maj) forWhom.maj(targets);
    updateWarning();
  };
  updateAnswer();
  return zone;
}

// -- full-page file drop zone for the open thread -----------------------------------------

function openThreadInput() {
  const z = $('#view-threads.on #thread-main .composer');
  return z && !z.closest('[inert]') ? z : null;
}
const threadVeil = h('div', { class: 'start-veil', hidden: true, 'aria-hidden': 'true' },
  h('div', { class: 'start-veil-c' }, ic('ajout'), h('b', { class: 'dep-voile-t' }),
    h('span', { text: tp('fil.any_file', { taille: readableSize(SIZE_MAX) }) })));
wireRepo({
  voile: threadVeil,
  accepte: () => openThreadInput(),
  dire: (z) => {
    $('.dep-voile-t', threadVeil).textContent = tp('fil.drop_to_attach', { n: z.dataset.fil });
  },
  deposer: (z, files) => z.__deposer(files),
});
