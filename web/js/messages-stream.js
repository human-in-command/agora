/*
 * Odea v2 — messages-stream.js:
 * Paginated message loading (`loadMessages`), incremental slice mounting (`mountLeRest`),
 * page grouping (`elementsOf`, `rendersOf`), and live message append/reconciliation (`addMessage`).
 *
 * Native ES module, no build tool; wired by messages.js.
 */

import { api, errorBox, h, HUMAN_TYPE } from './core.js';
import { anchorStep } from './anchor-pure.js';
import { canMergeCarrierIntoText, continuationOf, groupHumanCarriers, isDeckCarrierBubble,
  isStandaloneCarrier, messageFiles } from './attachments-pure.js';
import { answeredQuestion, isDraftFilePill, mergeEvents, pageWithdrawals } from './events-pure.js';
import { tp } from './i18n-pure.js';
import { EVERYTHING, slice, SLICE } from './mounting-pure.js';
import { chronological, topAfterAppend } from './one-to-one-thread-pure.js';

/**
 * Builds the thread-stream loader, grouping renderer, and live append helpers bound to a
 * `messages.js` instance.
 */
export function createMessageStream({
  getMsgsById,
  rememberMessagePageRefs,
  hiddenParam,
  pillDocumentState,
  pillEl,
  addEvent,
  messageEl,
  renderMermaid,
}) {
  /**
   * The following slices of a page, above the first: whoever reads the end stays there,
   * whoever scrolled up does not move. Thread left (box disconnected), we stop.
   */
  function mountLeRest(box, mark, remainder, take) {
    const schedule = () => requestAnimationFrame(() => setTimeout(next, 0));
    function next() {
      if (!box.isConnected || !mark.isConnected) return;
      const win = box.closest('.thread-stream');
      const top = win ? win.scrollTop : 0;
      const beforeValue = win ? win.scrollHeight : 0;
      mark.after(...take(SLICE));
      if (win) {
        win.scrollTop = win.__colle ? win.scrollHeight
          : topAfterAppend(top, beforeValue, win.scrollHeight);
      }
      renderMermaid();
      if (remainder()) schedule(); else mark.remove();
    }
    schedule();
  }

  /**
   * The grouping of `elementsOf` without the rendering: one function per element, called when
   * its slice mounts; it then rereads the message in `byId`, which the heartbeat may have
   * refreshed in between.
   */
  function rendersOf(items, byId) {
    const filtered = (items || []).filter((m) => !isDeckCarrierBubble(m) && !isDraftFilePill(m, pillDocumentState(m)));
    const visible = groupHumanCarriers(filtered);
    const groups = [];
    for (const g of mergeEvents(visible)) {
      const last = groups[groups.length - 1];
      if (last && !last.rendu && !g.rendu && !isStandaloneCarrier(last.m) && !isStandaloneCarrier(g.m)
        && continuationOf(last.membres[last.membres.length - 1], g.m)) {
        last.membres.push(...g.membres);
        continue;
      }
      groups.push(g);
    }
    const { valeurs: values, absorbees: absorbed } = pageWithdrawals(groups);
    return groups.filter((g) => !absorbed.has(g.m.id)).map((g) => () => {
      if (g.rendu && g.rendu.demande) {
        return messageEl(g.rendu.demande, byId, null,
          { qui: g.rendu.quiRetire, raison: g.rendu.raison });
      }
      if (!g.rendu && g.m.kind === 'request' && g.m.removed_at && values.has(g.m.id)) {
        return messageEl(g.m, byId, null, values.get(g.m.id));
      }
      if (g.rendu) return pillEl(g);
      const fresh = byId.get(g.m.id);
      const target = fresh && g.m._mergedFiles
        ? { ...fresh, _mergedFiles: g.m._mergedFiles, _mergedCarrierIds: g.m._mergedCarrierIds }
        : (fresh || g.m);
      return messageEl(target, byId, g.membres.length > 1 ? g.membres : null);
    });
  }

  function elementsOf(items, byId) {
    return rendersOf(items, byId).map((render) => render());
  }

  /**
   * The messages of the thread, at the top of the box, oldest to newest. `anchor` (targeted
   * by `/threads/<N>#m<id>`, first load only) loads pages up to it.
   */
  async function loadMessages(t, box, before, anchor, isStale, integer) {
    const abandoned = () => (isStale ? isStale() : false) || (!!before && !box.isConnected);
    if (!t.last_message_id) {
      if (!abandoned()) box.appendChild(h('div', { class: 'empty', text: tp('msg.no_message') }));
      return;
    }
    const cursor = before || t.last_message_id + 1;
    let page;
    try {
      page = await api('GET', `/api/v3/threads/${t.id}/messages?limit=50&before=${cursor}${hiddenParam(t.id)}`);
    } catch (e) {
      if (abandoned()) return;
      if (e.status !== 401) box.appendChild(errorBox(e));
      return;
    }
    if (abandoned()) return;
    const pages = [page];
    rememberMessagePageRefs(page);
    let found = null;
    if (anchor) {
      for (let readOnes = 1; ; readOnes++) {
        const step = anchorStep(page, anchor, readOnes);
        if (step.verdict === 'trouve') { found = step.message; break; }
        if (step.verdict === 'fin') break;
        let following;
        try {
          following = await api('GET', `/api/v3/threads/${t.id}/messages?limit=50&before=${step.cursor}${hiddenParam(t.id)}`);
        } catch (e) { break; }
        if (abandoned()) return false;
        if (!following.items || !following.items.length) break;
        rememberMessagePageRefs(following);
        pages.push(following);
        page = following;
      }
      if (!found) {
        if (before) return false;
        pages.length = 1;
      }
    }
    if (abandoned()) return false;
    const msgsById = getMsgsById();
    const items = chronological(pages);
    items.forEach((m) => msgsById.set(m.id, m));
    const frag = document.createDocumentFragment();
    const oldMore = items[0];
    if (pages[pages.length - 1].has_more && oldMore) {
      const btn = h('button', { class: 'load-more', type: 'button', text: tp('msg.earlier_messages'),
        onclick: () => { btn.remove(); loadMessages(t, box, oldMore.id, null, isStale); } });
      frag.appendChild(btn);
    }
    const renders = rendersOf(items, msgsById);
    let remainder = renders.length;
    const take = (setting) => {
      const r = slice(remainder, (i) => renders[i](), () => performance.now(), setting);
      remainder = r.debut;
      return /** @type {Node[]} */ (r.elements);
    };
    const firstOnes = take(integer || anchor ? EVERYTHING : SLICE);
    const mark = remainder ? document.createComment('montage') : null;
    if (mark) frag.appendChild(mark);
    frag.append(...firstOnes);
    const win = before ? box.closest('.thread-stream') : null;
    const beforeValue = win ? win.scrollHeight : 0;
    if (before && anchor) {
      const existingBtn = box.querySelector(':scope > .load-more');
      if (existingBtn) existingBtn.remove();
    }
    box.insertBefore(frag, box.firstChild);
    if (win) win.scrollTop = topAfterAppend(win.scrollTop, beforeValue, win.scrollHeight);
    renderMermaid();
    if (mark) mountLeRest(box, mark, () => remainder, take);
    return !!found;
  }

  /**
   * Adds the new message `m` at the bottom of `box` (the thread heartbeat), always BEFORE
   * any local-first bubbles still in flight (`data-local-id`) and before any already
   * reconciled server message of a higher id.
   */
  function addMessage(box, m) {
    const msgsById = getMsgsById();
    if (isDeckCarrierBubble(m) || isDraftFilePill(m, pillDocumentState(m))) return null;
    const existing = m && typeof m.id === 'number' ? box.querySelector(`.msg[data-mid="${m.id}"], .msg-sys[data-mid="${m.id}"]`) : null;
    if (existing) {
      const fresh = messageEl(m, msgsById);
      existing.replaceWith(fresh);
      return fresh;
    }
    const localFirst = box.querySelector(':scope > [data-local-id]');
    let largeMoreNext = null;
    if (m && typeof m.id === 'number') {
      for (const candidate of box.querySelectorAll(':scope > .msg[data-mid], :scope > .msg-sys[data-mid]')) {
        if (Number(candidate.dataset.mid) > m.id) { largeMoreNext = candidate; break; }
      }
    }
    const pointInsertion = largeMoreNext || localFirst || null;

    if (m.kind === 'system') {
      if (!pointInsertion) return addEvent(box, m);
      const elSys = messageEl(m, msgsById);
      box.insertBefore(elSys, pointInsertion);
      return elSys;
    }
    if (!pointInsertion) {
      const last = box.lastElementChild;
      if (last && last.classList && last.classList.contains('msg-file-capsule') && last.dataset.mid) {
        const prevMsg = msgsById.get(Number(last.dataset.mid));
        if (prevMsg && canMergeCarrierIntoText(prevMsg, m)) {
          const merged = {
            ...m,
            _mergedFiles: [...messageFiles(prevMsg), ...messageFiles(m)],
            _mergedCarrierIds: [prevMsg.id],
          };
          const el = messageEl(merged, msgsById);
          last.replaceWith(el);
          return el;
        }
      }
    }
    if (m.reply_to != null && m.author && m.author.agent_type === HUMAN_TYPE) {
      if (m.id != null) msgsById.set(m.id, m);
      const question = msgsById.get(m.reply_to);
      if (question && question.kind === 'request' && !question.removed_at) {
        const q = answeredQuestion(question, m);
        msgsById.set(q.id, q);
        const card = box.querySelector(`[data-mid="${q.id}"]`);
        if (card && card.matches('.msg.request')) card.replaceWith(messageEl(q, msgsById));
      }
    }
    if (!pointInsertion) {
      const last = box.lastElementChild;
      const ids = last && last.matches('.msg') && last.dataset.mid
        ? (last.dataset.groupe || last.dataset.mid).split(',').map(Number) : null;
      const next = ids ? ids.map((id) => msgsById.get(id)) : null;
      if (next && next.every(Boolean) && continuationOf(next[next.length - 1], m)) {
        const el = messageEl(next[0], msgsById, [...next, m]);
        last.replaceWith(el);
        return el;
      }
    }
    const el = messageEl(m, msgsById);
    if (pointInsertion) box.insertBefore(el, pointInsertion);
    else box.appendChild(el);
    return el;
  }

  return { loadMessages, elementsOf, addMessage };
}
