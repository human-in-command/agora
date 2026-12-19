/*
 * Odea v2 — thread-live.js:
 * Live tracking for an open thread: inline question controls (`setQuestionsThread`),
 * off-screen question bubbles (`setBubbles`, `followQuestions`), 5 s heartbeat polling
 * (`followThread`), grouped file-line reread (`rereadLinesFiles`), and incremental
 * fingerprint-gated sheet refresh (`refreshThread`).
 *
 * Native ES module, no build tool; imports thread-prefs.js and thread-rail.js only.
 */

import { $, $$, api, clear, h, HUMAN_TYPE, ifText } from './core.js';
import { createGuard, POLL_DELAY_MS } from './core-pure.js';
import { readActivity } from './activity.js';
import { linesToReread } from './decks-pure.js';
import { readWorksRail, setDocuments } from './documents.js';
import { ptData, ptDone, ptQuestion } from './for-you.js';
import { goalCardSig } from './goal-pure.js';
import { t as tr } from './i18n.js';
import { tp } from './i18n-pure.js';
import { addMessage, deliveryEl, hiddenParam, messageEl, msgsById,
  rememberMessagePageRefs, renderMermaid } from './messages.js';
import { whoLabel } from './one-to-one-thread-pure.js';
import { peopleCard, readListening, updateGuestsOfThread, updateMarksListening } from './participants.js';
import { bubbleLabel, questionBubbles, stickAfterNewMessages } from './question-bubble-pure.js';
import { followReactions } from './reactions.js';
import { readHumanSecretsThread, setHumanSecretsThread, stateSecretEl } from './secret.js';
import { classifyPollMessages } from './shortcuts-pure.js';
import { busy, current, threadId } from './state.js';
import { readPermissionsThread, setPermissionsThread } from './thread-permission.js';
import { wakeupsSig } from './wakeups-pure.js';
import { markSeen, threadEssence, threadWithoutAgent } from './thread-prefs.js';
import { decisionsBlock, goalCard, guestsBadge, threadFacts, updateWakeups,
  wakeupBannerOf, wakeupPillOf } from './thread-rail.js';

const threadGuard = createGuard();
const POLL_DELAY = { delaiMs: POLL_DELAY_MS };

/**
 * Builds the live question-bubble and 5 s heartbeat controllers bound to `thread.js`.
 */
export function createThreadLive({
  getTrackingThread,
  loadThread,
  syncOpenThreadTags,
  threadStruct,
  threadParticipantsSig,
  codesSessions,
  goAtBottom,
  signalFresh,
  skipA,
}) {
  let listeningTics = 0;
  let obsQuestions = null;

  function setQuestionsThread(f) {
    const qs = ((ptData && (ptData.all_questions || ptData.questions)) || []).filter((q) => q.thread_id === f.id
      && !ptDone.has(q.request_id));
    const ids = new Set(qs.map((q) => q.request_id));
    for (const zone of $$('.pt-q-thread', f.box)) {
      if (ids.has(Number(zone.dataset.rid))) continue;
      if (zone.contains(document.activeElement) || zone.classList.contains('envoi')) continue;
      const card = zone.closest('.msg');
      zone.remove();
      if (card) card.classList.remove('attend');
    }
    for (const q of qs) {
      const card = $(`.msg.request[data-mid="${q.request_id}"]`, f.box);
      if (!card || $('.pt-q-thread', card)) continue;
      card.classList.add('attend');
      card.appendChild(ptQuestion(q, { dansLeFil: true, rows: '2',
        placeholder: q.options && q.options.length ? tr('pt.opt_placeholder') : tr('pt.free_placeholder') }));
    }
  }

  function goQuestion(f, rid) {
    const el = $(`.msg[data-mid="${rid}"]`, f.box);
    if (!el) return;
    skipA(el);
    el.classList.add('ancre');
    setTimeout(() => el.classList.remove('ancre'), 2600);
  }

  function setBubbles(f) {
    const { flux: stream, bulles: bubbles, col } = f;
    if (!bubbles || !stream.isConnected) return;
    const rf = stream.getBoundingClientRect();
    const rc = col.getBoundingClientRect();
    const cards = $$('.msg.attend', f.box).map((el) => {
      const r = el.getBoundingClientRect();
      return { rid: Number(el.dataset.mid), haut: stream.scrollTop + r.top - rf.top, hauteur: r.height };
    });
    const list = questionBubbles(/** @type {any} */ (cards), { scrollTop: stream.scrollTop, clientHeight: stream.clientHeight,
      scrollHeight: stream.scrollHeight });
    bubbles.style.top = `${Math.round(rf.top - rc.top)}px`;
    bubbles.style.height = `${Math.round(rf.height)}px`;
    bubbles.style.right = `${Math.round(rc.right - rf.right + (stream.offsetWidth - stream.clientWidth) + 6)}px`;
    const sig = list.map((b) => `${b.rids.join('+')}@${b.y}${b.sens}`).join(',');
    if (bubbles.dataset.sig === sig) return;
    bubbles.dataset.sig = sig;
    clear(bubbles);
    for (const b of list) {
      const n = b.rids.length;
      const title = bubbleLabel(n, b.sens);
      const bt = h('button', { class: 'q-bubble ' + b.sens, type: 'button', title, 'aria-label': title,
        onclick: () => goQuestion(f, b.sens === 'haut' ? b.rids[n - 1] : b.rids[0]) },
      h('span', { class: 'q-bulle-g', text: '?', 'aria-hidden': 'true' }),
      n > 1 ? h('span', { class: 'q-bubble-n', text: String(n) }) : null);
      bt.style.top = `${b.y}px`;
      bubbles.appendChild(bt);
    }
  }

  function followQuestions(f) {
    if (obsQuestions) obsQuestions.forEach((o) => o.disconnect());
    obsQuestions = [];
    let planned = 0;
    const update = (putDown) => {
      if (putDown) f.__poser = true;
      if (planned) return;
      planned = requestAnimationFrame(() => {
        planned = 0;
        if (getTrackingThread() !== f) return;
        if (f.__poser) { f.__poser = false; setQuestionsThread(f); }
        setBubbles(f);
      });
    };
    f.majQuestions = update;
    f.flux.addEventListener('scroll', () => update(false), { passive: true });
    if (typeof MutationObserver !== 'undefined') {
      const mo = new MutationObserver(() => update(true));
      mo.observe(f.box, { childList: true, subtree: true });
      obsQuestions.push(mo);
    }
    if (typeof ResizeObserver !== 'undefined') {
      const ro = new ResizeObserver(() => update(false));
      ro.observe(f.flux);
      ro.observe(f.box);
      obsQuestions.push(ro);
    }
    update(true);
  }

  window.addEventListener('odea:pourtoi', () => {
    const f = getTrackingThread();
    if (f && f.majQuestions && current === 'threads' && threadId === f.id) f.majQuestions(true);
  });

  async function rereadLinesFiles(f) {
    const ids = linesToReread([...msgsById.values()].filter((m) => m.thread_id === f.id), Date.now());
    for (const id of ids) {
      const p = await api('GET', `/api/v3/threads/${f.id}/messages?after=${id - 1}&limit=1`,
        undefined, POLL_DELAY).catch(() => null);
      rememberMessagePageRefs(p);
      const m = p && p.items && p.items[0];
      if (getTrackingThread() !== f || !m || m.id !== id) continue;
      const before = msgsById.get(id);
      if (before && before.content === m.content) continue;
      msgsById.set(id, m);
      const curEl = f.box.querySelector(`[data-mid="${id}"]`);
      if (curEl) curEl.replaceWith(messageEl(m, msgsById));
    }
  }

  function refreshThread(f, t, afterOneAction) {
    ifText($('.thread-title', f.col), t.subject);
    ifText($('.rail-ident-title', f.rail), t.subject);
    ifText($(`.thread-item[data-id="${f.id}"] .tsubj`), t.subject);
    const field = $(`.close-panel input[aria-label="${tp('fil.new_title_aria')}"]`, f.col);
    if (field && field.closest('.close-panel').hidden && field.value === field.defaultValue) {
      field.value = t.subject;
      field.defaultValue = t.subject;
    }
    const butField = $(`.close-panel input[aria-label="${tp('fil.new_goal_aria')}"]`, f.col);
    if (butField && butField.closest('.close-panel').hidden && butField.value === butField.defaultValue) {
      butField.value = t.goal || '';
      butField.defaultValue = t.goal || '';
    }
    f.thread = t;
    if (f.acces) f.acces.maj(t);
    syncOpenThreadTags();
    ifText($('.thread-essence', f.col), threadEssence(t));
    ifText($('.rail-ident-act', f.rail), threadEssence(t));
    if (f.rail.__sautQui) ifText($('.th-qui-n', f.rail.__sautQui), whoLabel((t.participants || []).length));
    const beforeInv = $('.th-guests', f.col);
    const afterInv = guestsBadge(t, f.gateway);
    if (beforeInv && afterInv) beforeInv.replaceWith(afterInv);
    else if (beforeInv) beforeInv.remove();
    else if (afterInv && f.rail.__sautQui && f.rail.__sautQui.parentNode) f.rail.__sautQui.after(afterInv);
    f.col.classList.toggle('without-agent', threadWithoutAgent(t));
    const sigBut = goalCardSig(t);
    const butOld = $('.thread-goal', f.rail);
    if (butOld && butOld.dataset.sig !== sigBut) {
      const neuBut = goalCard(t, $('.chip.poser', butOld));
      if (neuBut) { neuBut.dataset.sig = sigBut; butOld.replaceWith(neuBut); }
      else butOld.remove();
    } else if (!butOld) {
      const neuBut = goalCard(t, null);
      if (neuBut) { neuBut.dataset.sig = sigBut; f.rail.insertBefore(neuBut, f.rail.firstChild); }
    }
    const wakeupsOld = $('.thread-wakeups', f.rail);
    if (wakeupsOld) updateWakeups(wakeupsOld, t);
    const bannerSig = wakeupsSig(t.wakeups);
    const oldBanner = $('.wakeup-banner', f.col);
    if (!oldBanner || oldBanner.dataset.sig !== bannerSig) {
      const neu = wakeupBannerOf(t, f.rail);
      if (neu) {
        neu.dataset.sig = bannerSig;
        if (oldBanner) oldBanner.replaceWith(neu);
        else $('.thread-head', f.col).after(neu);
      } else if (oldBanner) oldBanner.remove();
    }
    const pillOld = $('.th-wakeup', f.col);
    if (!pillOld || pillOld.dataset.sig !== bannerSig) {
      const neu = wakeupPillOf(t, f.rail);
      if (neu) {
        neu.dataset.sig = bannerSig;
        if (pillOld) pillOld.replaceWith(neu);
        else $('.th-line .thread-title', f.col).after(neu);
      } else if (pillOld) pillOld.remove();
    }
    const codes = codesSessions();
    const whoSig = threadParticipantsSig(t, codes);
    const cardOld = $('.thread-people', f.rail);
    if (cardOld && cardOld.dataset.sig !== whoSig && (afterOneAction || !busy(cardOld))) {
      const neu = peopleCard(t, codes);
      neu.dataset.sig = whoSig;
      cardOld.replaceWith(neu);
      updateMarksListening();
    }
    const whoCard = $('.thread-people', f.rail);
    if (whoCard) {
      updateGuestsOfThread(whoCard, t);
      if (whoCard.majLancement) whoCard.majLancement();
    }
    const composerEl = $('.composer', f.col);
    if (composerEl && composerEl.__majParticipants) composerEl.__majParticipants(t.participants);
    const sigDec = JSON.stringify([t.decisions_total,
      (t.decisions || []).map((d) => [d.id, d.kind, d.text, d.said_by_human,
        d.said_by && d.said_by.name, d.author, d.session_id, d.message_id, d.created_at])]);
    const factsSig = JSON.stringify([t.created_at, t.created_by, t.last_activity_at, t.access,
      t.mandate, t.human_quote, t.human_name, t.state, t.closed_at, t.closed_reason, t.conclusion,
      t.closed_by, t.archived_at, t.refers_to, sigDec]);
    const factsOld = $('.thread-facts', f.rail);
    if (factsOld && factsOld.dataset.sig !== factsSig) {
      const neu = threadFacts(t);
      neu.dataset.sig = factsSig;
      neu.open = factsOld.open;
      factsOld.replaceWith(neu);
    }
    const regOld = $('.thread-decisions', f.rail);
    if (regOld && regOld.dataset.sig !== sigDec) {
      const neu = decisionsBlock(t);
      if (neu) {
        neu.dataset.sig = sigDec;
        neu.open = regOld.open;
        regOld.replaceWith(neu);
      } else regOld.remove();
    } else if (!regOld) {
      const neu = decisionsBlock(t);
      if (neu) {
        neu.dataset.sig = sigDec;
        const factsEl = $('.thread-facts', f.rail);
        if (factsEl) factsEl.before(neu);
      }
    }
    if (f.struct !== threadStruct(t)) {
      if (!afterOneAction && busy($('#view-threads'))) return;
      loadThread(f.id, true);
    }
  }

  function followThread(afterOneAction) {
    const f = getTrackingThread();
    if (!f || current !== 'threads' || threadId !== f.id || document.hidden) return null;
    return threadGuard.passer(async () => {
      const [page, docList, attachments, t, decks, perms, secrets] = await Promise.all([
        api('GET', `/api/v3/threads/${f.id}/messages?after=${f.apres}&limit=50${hiddenParam(f.id)}`,
          undefined, POLL_DELAY).catch(() => null),
        api('GET', `/api/v3/threads/${f.id}/documents?limit=200&order=recent`,
          undefined, POLL_DELAY).catch(() => null),
        api('GET', `/api/v3/threads/${f.id}/attachments?limit=200&order=recent`,
          undefined, POLL_DELAY).catch(() => null),
        api('GET', `/api/v3/threads/${f.id}`, undefined, POLL_DELAY).catch(() => null),
        readWorksRail(f.id, POLL_DELAY),
        readPermissionsThread(f.id, POLL_DELAY),
        readHumanSecretsThread(f.id, POLL_DELAY),
      ]);
      if (getTrackingThread() !== f) return;
      setPermissionsThread(f.perms, perms);
      setHumanSecretsThread(f.secrets, f.id, secrets);
      if (page) {
        rememberMessagePageRefs(page);
        let fresh = 0;
        if (page.items && page.items.length) {
          const empty = $(':scope > .empty', f.box);
          const alreadyShownIds = new Set(
            $$('.msg[data-mid]', f.box).map((el) => Number(el.dataset.mid)).filter(Number.isFinite)
          );
          const { aAjouter: toAdd, aMettreAJour: toUpdate, apres: afterNew } = classifyPollMessages({
            pageItems: page.items,
            apres: f.apres,
            idsDejaAffiches: alreadyShownIds,
          });
          f.apres = afterNew;
          for (const m of toUpdate) {
            msgsById.set(m.id, m);
            const already = f.box.querySelector(`.msg[data-mid="${m.id}"]`);
            if (already) already.replaceWith(messageEl(m, msgsById));
          }
          const added = [];
          for (const m of toAdd) {
            msgsById.set(m.id, m);
            const el = addMessage(f.box, m);
            if (el) el.classList.add('neuf');
            added.push(m);
          }
          fresh = added.length;
          if ((fresh || toUpdate.length) && empty) empty.remove();
          if (fresh) {
            const threadResponseInFlight = Boolean(
              f.flux.__reponseQuestion && (Date.now() - f.flux.__reponseQuestion) < 10000
            );
            if (threadResponseInFlight) f.flux.__reponseQuestion = 0;
            f.flux.__colle = stickAfterNewMessages({
              etaitColle: Boolean(f.flux.__colle),
              messages: /** @type {any} */ (added),
              humanType: HUMAN_TYPE,
              reponseFilEnCours: threadResponseInFlight,
            });
          }
          if (fresh && f.flux.__colle) goAtBottom(f.flux);
          else if (fresh) signalFresh(f.neuf, fresh);
          markSeen(f.id, f.apres);
          renderMermaid();
        }
        if (page.delivery) {
          for (const [id, d] of Object.entries(page.delivery)) {
            const m = msgsById.get(Number(id));
            if (m) m.delivery = d;
            const curEl = f.box.querySelector(`.msg[data-mid="${id}"] .msg-dlv`);
            const neu = deliveryEl(d);
            if (curEl && neu) curEl.replaceWith(neu);
          }
        }
        if (fresh || (page.delivery && Object.keys(page.delivery).length)) readActivity();
        if (page.reactions) followReactions(f.box, page.reactions, msgsById);
        if (page.secrets) {
          for (const [id, s] of Object.entries(page.secrets)) {
            const m = msgsById.get(Number(id));
            if (m) m.secret = s;
            const curEl = f.box.querySelector(`.msg[data-mid="${id}"] .secret-state`);
            const neu = stateSecretEl(s);
            if (curEl && neu && curEl.textContent !== neu.textContent) curEl.replaceWith(neu);
          }
        }
      }
      if (docList) setDocuments(f.rail, f.id, docList, attachments, decks);
      if (t) refreshThread(f, t, afterOneAction);
      if (++listeningTics % 3 === 0) readListening();
      if (listeningTics % 2 === 0) rereadLinesFiles(f);
    });
  }

  return { followQuestions, followThread };
}
