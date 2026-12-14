/*
 * Agora v2 — messages-events.js:
 * Agora system events rendered as centered pills (icon, merged sequences, document/deck
 * state pills, pending invite links, live event merging) and voluntary departure previews.
 *
 * Native ES module, no build tool; wired by messages.js.
 */

import { $$, api, clear, doSessionName, errorBox, h, sessionStyle, timeDateWhen, when } from './core.js';
import { thumbnail } from './attachments.js';
import { isDeckLine } from './decks-pure.js';
import { departureText, startColor } from './departure-pure.js';
import { indexThreadDocuments, isArchiveLine, isDepositLine, isPinLine, threadLineDocumentStatus,
  threadLineSign } from './documents-pure.js';
import { classifyEvent, eventRendering, isBlockLine, isDocumentRemarkLine,
  isPendingInviteForCurrentUser, mergeEvents, withdrawnQuestion } from './events-pure.js';
import { tp } from './i18n-pure.js';
import { getCurrentUser } from './state.js';
import { delivery, receivedBy } from './wakeups-pure.js';

export const NS_SVG = 'http://www.w3.org/2000/svg';

/**
 * The name of an author, readable: a human by their displayed name; a session by its role if
 * set, else its tool; the repository in small next to it.
 */
export function authorName(a) {
  return doSessionName(a);
}

const EVENT_STROKES = {
  arrivee: ['M4 12h15', 'M13.5 6.5 19.5 12l-6 5.5'],
  sortie: ['M14.5 4.5V4A1.5 1.5 0 0 0 13 2.5H6.5A1.5 1.5 0 0 0 5 4v16a1.5 1.5 0 0 0 1.5 1.5H13a1.5 1.5 0 0 0 1.5-1.5V21',
    'M9.5 12h11', 'M17 8.5 20.5 12 17 15.5'],
  echec: ['M12 4 2.8 19.5h18.4z', 'M12 10v4.6', 'M12 17.4v.4'],
  document: ['M7 3.5h7l4 4v13H7z', 'M14 3.5V8h4', 'M10 12.5h5M10 16h5'],
  reveil: ['M12 6a7 7 0 1 1 0 14 7 7 0 0 1 0-14Z', 'M12 9.5V13l2.5 2M5 4 2.5 6.5M19 4l2.5 2.5'],
  fermeture: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z', 'M9.5 9.5l5 5M14.5 9.5l-5 5'],
  question: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z', 'M9.6 9.3a2.5 2.5 0 1 1 3.4 2.3c-.7.3-1 .8-1 1.6',
    'M12 16.6v.4'],
  mandat: ['M12 4v16M7 20h10M5 8h14M5 8l-2.5 6a3 3 0 0 0 5 0zM19 8l-2.5 6a3 3 0 0 0 5 0z'],
  secret: ['M5.5 11h13a1.5 1.5 0 0 1 1.5 1.5v7a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 19.5v-7A1.5 1.5 0 0 1 5.5 11z',
    'M8 11V8a4 4 0 0 1 8 0v3'],
  fil: ['M6 21V3.5', 'M6 4.5h11.5l-3 4 3 4H6'],
  neutre: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z', 'M12 11v6M12 7.5v.5'],
};

function eventIcon(family) {
  const svg = document.createElementNS(NS_SVG, 'svg');
  for (const [k, v] of [['viewBox', '0 0 24 24'], ['width', '15'], ['height', '15'],
    ['aria-hidden', 'true'], ['class', 'msg-sys-svg']]) svg.setAttribute(k, v);
  for (const d of EVENT_STROKES[family] || EVENT_STROKES.neutre) {
    const p = document.createElementNS(NS_SVG, 'path');
    for (const [k, v] of [['d', d], ['fill', 'none'], ['stroke', 'currentColor'], ['stroke-width', '1.7'],
      ['stroke-linejoin', 'round'], ['stroke-linecap', 'round']]) p.setAttribute(k, v);
    svg.appendChild(p);
  }
  return svg;
}

/** The exit icon (a door, an arrow leaving it), line style. */
function outputIcon() {
  const svg = document.createElementNS(NS_SVG, 'svg');
  for (const [k, v] of [['viewBox', '0 0 16 16'], ['width', '16'], ['height', '16'],
    ['aria-hidden', 'true'], ['class', 'ic-depart']]) svg.setAttribute(k, v);
  for (const d of ['M9.5 3V2.5a1 1 0 0 0-1-1h-5a1 1 0 0 0-1 1v11a1 1 0 0 0 1 1h5a1 1 0 0 0 1-1V13',
    'M6.5 8h8', 'M12 5.5 14.5 8 12 10.5']) {
    const p = document.createElementNS(NS_SVG, 'path');
    for (const [k, v] of [['d', d], ['fill', 'none'], ['stroke', 'currentColor'], ['stroke-width', '1.4'],
      ['stroke-linejoin', 'round'], ['stroke-linecap', 'round']]) p.setAttribute(k, v);
    svg.appendChild(p);
  }
  return svg;
}

/**
 * The colors of whoever leaves: those of the thread if it carries their code (the same
 * register as their messages), else the color of their repository.
 */
function departureStyle(start) {
  const q = start.qui || {};
  if (q.code) return sessionStyle(q.code, q.repo);
  const c = startColor(start.slot, start.hex);
  return c ? `--sess:${c.sombre};--sess-light:${c.clair}` : null;
}

/**
 * The line of a departure in a preview ("For You"; the thread list no longer shows it):
 * icon, "X left the thread — reason: ...", in the session's color.
 */
export function previewDepartureEl(start, cls) {
  return h('div', { class: 'departure-preview' + (cls ? ' ' + cls : ''), style: departureStyle(start),
    title: departureText(start) },
  h('span', { class: 'msg-departure-ic' }, outputIcon()),
  h('span', { class: 'departure-preview-x' }, h('b', { class: 'msg-departure-who', text: start.nom }),
    tp('msg.left_thread', { raison: start.raison ? ` — ${start.raison}` : '' })));
}

function threadDocsSignature(lines) {
  return (lines || []).map((l) => {
    const e = l && (l.state || (l.human_state && l.human_state.state) || '');
    const c = l && (l.comment || (l.human_state && l.human_state.comment) || '');
    return `${l.cle}:${l.archived_at ? 1 : 0}:${e}:${c}:${l.to_review ?? ''}:${l.blocks ?? ''}:${l.audience || ''}`;
  }).join('|');
}

function pillStatusKey(docState) {
  if (!docState) return 'actif';
  if (docState.regle) return `regle:${docState.libelle}`;
  if (docState.suiviFichiers) return 'discret:fichiers';
  return `actif:${docState.nature || ''}`;
}

/**
 * Builds the event-pill and thread-document-status helpers bound to a `messages.js` instance.
 */
export function createEventPills({ getMsgsById, renderText, renderMessageEl }) {
  let threadDocs = { tid: null, index: null, sig: '' };

  function resetThreadDocs() {
    threadDocs = { tid: null, index: null, sig: '' };
  }

  function aLineFilesFor(m) {
    const d = m && m.event_data;
    if (!d || !d.travail || d.fichiers) return false;
    for (const x of getMsgsById().values()) {
      if (!x || x.id === m.id || x.thread_id !== m.thread_id || x.event !== 'document') continue;
      const xd = x.event_data;
      if (!xd || !xd.fichiers) continue;
      if (d.document != null && xd.document != null && Number(d.document) === Number(xd.document)) return true;
      if (d.titre && xd.titre && d.titre === xd.titre) return true;
    }
    return false;
  }

  function pillDocumentState(m) {
    if (!m || m.event !== 'document') return null;
    const base = (threadDocs.tid === m.thread_id && threadDocs.index)
      ? threadLineDocumentStatus(m, threadDocs.index) : null;
    const tracking = aLineFilesFor(m);
    if (!tracking) return base;
    return base ? { ...base, suiviFichiers: true } : { regle: false, suiviFichiers: true };
  }

  /**
   * The pill of an event group (`{m, membres, rendu}` of events-pure.js): icon, sentence
   * (the name that opens it in bold), links, time, on a line running to the edges.
   */
  function pillEl(group) {
    const m = group.m;
    const r = group.rendu || eventRendering(m);
    const cls = `msg-sys fam-${r.famille}` + (r.ton ? ` ton-${r.ton}` : '')
      + (m.event ? ` evt-${m.event}` : '');
    const marks = { mid: String(m.id), fus: group.membres.map((x) => x.id).join(',') };
    const icon = h('span', { class: 'msg-sys-ic', 'aria-hidden': 'true' }, eventIcon(r.famille));
    const textValue = h('span', { class: 'msg-sys-x' },
      r.qui ? [h('b', { class: 'msg-sys-who', text: r.qui }),
        r.texte.startsWith(r.qui) ? r.texte.slice(r.qui.length) : null]
        : r.texte);
    const time = h('span', { class: 'msg-sys-t', text: when(m.created_at) });
    const detail = h('div', { class: 'msg-sys-detail', hidden: true },
      group.membres.map((x) => h('div', { class: 'msg-sys-detail-x', text: x.content })));
    const handoffMember = group.membres.find((x) => x.event_data && (x.event_data.handoff_id || x.event_data.relais_id));
    const handoffId = handoffMember ? Number(handoffMember.event_data.handoff_id || handoffMember.event_data.relais_id) : 0;
    let handoffNoteLoaded = false;
    const detailButton = h('button', { class: 'msg-sys-link', type: 'button',
      'aria-expanded': 'false', text: tp('msg.detail'),
      onclick: () => {
        detail.hidden = !detail.hidden;
        detailButton.setAttribute('aria-expanded', String(!detail.hidden));
        if (!detail.hidden && handoffId > 0 && !handoffNoteLoaded) {
          handoffNoteLoaded = true;
          const noteBox = h('div', { class: 'msg-sys-detail-note msg-body doc-body', text: tp('gs.loading_lower') });
          detail.appendChild(noteBox);
          api('GET', `/api/v3/ui/handoffs/${handoffId}/handoff-note`).then((res) => {
            clear(noteBox);
            const noteText = (res && (res.body || res.handoff_note)) || '';
            noteBox.append(...(noteText
              ? renderText(noteText)
              : [h('span', { class: 'faint', text: tp('gs.note_not_yet') })]));
          }).catch((e) => {
            if (e.status !== 401) clear(noteBox).appendChild(errorBox(e));
          });
        }
      } });
    const opensDoc = isArchiveLine(m) || isPinLine(m) || isDeckLine(m) || isDepositLine(m);
    const opensBlock = isBlockLine(m);
    const opensRemark = isDocumentRemarkLine(m);
    const opensPendingInvite = m.event === 'invite_pending'
      && isPendingInviteForCurrentUser(m.event_data, getCurrentUser());
    const link = opensPendingInvite
      ? h('a', { class: 'msg-sys-link', href: '/for-you', text: tp('ev.open_pending_invite') })
      : opensDoc || opensBlock || opensRemark
        ? h('button', { class: 'msg-sys-link', type: 'button',
          text: (opensBlock || opensRemark) ? tp('msg.see') : tp('msg.open'),
          title: (isDeckLine(m) || opensBlock) ? tp('msg.open_deck') : tp('msg.open_doc'),
          onclick: () => window.dispatchEvent(new CustomEvent(
            (isDeckLine(m) || opensRemark || opensBlock
              || ((isArchiveLine(m) || isPinLine(m)) && m.event_data.travail))
              ? 'agora:travail' : 'agora:document',
            { detail: { tid: m.thread_id, message: m } })) })
        : detailButton;
    const docState = pillDocumentState(m);
    if (m.event === 'document') {
      marks.docStatut = pillStatusKey(docState);
    }
    const effectiveMsg = r.mergedData ? { ...m, event_data: r.mergedData } : m;
    const level = classifyEvent(effectiveMsg, docState);
    const eventNature = (level && level.nature) || (m.event_data && m.event_data.nature) || (docState && docState.nature) || null;
    const signDecide = eventNature
      ? eventNature !== 'read'
      : threadLineSign(m) === tp('msg.to_decide');
    const textSign = eventNature
      ? (eventNature === 'read' ? tp('msg.to_read') : tp('msg.to_decide'))
      : threadLineSign(m);
    const eventRound = (level && level.round) || (m.event_data && Number(m.event_data.round) > 1 ? Number(m.event_data.round) : null);
    const roundBadge = eventRound
      ? h('span', { class: 'doc-sign round', text: tp('docs.round_n', { n: eventRound }) })
      : null;
    if (level) {
      link.className = 'msg-sys-cta';
      const clsC = `${cls} msg-sys-c niv-${level.niveau}`;
      const actionTime = level.niveau === 'action' && opensDoc
        ? h('span', { class: 'msg-sys-t', text: timeDateWhen(m.created_at) })
        : time;
      const line1 = h('span', { class: 'msg-sys-l1' },
        level.qui ? h('b', { class: 'msg-sys-who', text: level.qui }) : null,
        level.qui ? ' ' : null,
        level.action,
        opensDoc && !(m.event_data && m.event_data.retours) ? h('span', {
          class: `doc-sign ${signDecide ? 'trancher' : 'lire'}`,
          text: textSign }) : null,
        roundBadge,
        actionTime);
      const line2 = level.sousTitre ? h('span', { class: 'msg-sys-l2', text: level.sousTitre }) : null;
      const attIds = Array.isArray(level.attachmentIds) ? level.attachmentIds : [];
      let thumbStrip = null;
      if (attIds.length) {
        const shown = attIds.slice(0, 4);
        const extra = attIds.length - shown.length;
        const thumbs = shown.map((attId) => {
          const img = h('img', { class: 'msg-sys-thumb-img', alt: '', loading: 'lazy' });
          thumbnail(m.thread_id, attId, 's').then((url) => { img.src = url; }).catch(() => { img.remove(); });
          return h('span', { class: 'msg-sys-thumb' }, img);
        });
        thumbStrip = h('span', { class: 'msg-sys-thumbs' },
          ...thumbs,
          extra > 0 ? h('span', { class: 'msg-sys-thumbs-more', text: `+${extra}` }) : null);
      }
      return h('div', { class: clsC, dataset: marks, role: 'note' },
        h('span', { class: 'msg-sys-rang' },
          h('span', { class: 'msg-sys-pill pill-c' },
            h('span', { class: 'msg-sys-dot', 'aria-hidden': 'true' }),
            h('span', { class: 'msg-sys-stack' }, line1, line2, thumbStrip),
            link)),
        detail);
    }
    const discreetSign = docState && docState.regle
      ? { cls: docState.classe, texte: docState.libelle }
      : { cls: threadLineSign(m) === tp('msg.to_decide') ? 'trancher' : 'lire',
        texte: threadLineSign(m) };
    return h('div', { class: cls, dataset: marks, role: 'note' },
      h('span', { class: 'msg-sys-rang' },
        h('span', { class: 'msg-sys-pill' },
          icon, textValue,
          r.libelle ? h('span', { class: 'doc-sign msg-sys-tag', text: r.libelle }) : null,
          opensDoc && !(m.event_data && m.event_data.retours) ? h('span', {
            class: `doc-sign ${discreetSign.cls}`,
            text: discreetSign.texte }) : null,
          roundBadge,
          receivedBy(m) ? h('span', { class: 'msg-sys-received', text: receivedBy(m), title: delivery(m) }) : null,
          link,
          m.event_data && m.event_data.retours && m.event_data.detail ? detailButton : null,
          time)),
      detail);
  }

  function refreshPillsDocuments(tid, lines) {
    const sig = threadDocsSignature(lines);
    if (threadDocs.tid === tid && threadDocs.sig === sig) return;
    threadDocs = { tid, index: indexThreadDocuments(lines), sig };
    const msgsById = getMsgsById();
    for (const el of $$('.messages .msg-sys.evt-document')) {
      const mid = Number(el.dataset.mid);
      const m = msgsById.get(mid);
      if (!m || m.thread_id !== tid) continue;
      const status = pillStatusKey(pillDocumentState(m));
      if ((el.dataset.docStatut || '') === status) continue;
      const fusIds = el.dataset.fus ? el.dataset.fus.split(',').map(Number) : [mid];
      const members = fusIds.map((id) => msgsById.get(id)).filter(Boolean);
      const group = members.length > 1 ? mergeEvents(members)[0] : { m, membres: [m], rendu: eventRendering(m) };
      el.replaceWith(pillEl(group));
    }
  }

  /**
   * The pill of an event that just arrived (the thread heartbeat): it joins the pill above
   * when together they make a single thing; a withdrawn request reduces the card it targets.
   */
  function addEvent(box, m) {
    const msgsById = getMsgsById();
    if (m.event === 'request_withdrawn') {
      const aimed = m.event_data ? m.event_data.demande : null;
      let question = aimed != null ? msgsById.get(Number(aimed)) : null;
      if (question) {
        question = withdrawnQuestion(question, m);
        msgsById.set(question.id, question);
      }
      const card = question ? box.querySelector(`[data-mid="${aimed}"]`) : null;
      if (question && card && (card.matches('.msg.retiree') || card.matches('.msg.request'))) {
        const g = mergeEvents([question, m])[0];
        const el = renderMessageEl(question, msgsById, null,
          { qui: g.rendu.quiRetire, raison: g.rendu.raison });
        card.replaceWith(el);
        return el;
      }
    }
    const last = box.lastElementChild;
    const ids = last && last.matches('.msg-sys') && last.dataset.fus
      ? last.dataset.fus.split(',').map(Number) : null;
    const members = ids && ids.every((id) => msgsById.get(id))
      ? ids.map((id) => msgsById.get(id)) : null;
    if (members) {
      const groups = mergeEvents([...members, m]);
      if (groups.length === 1 && groups[0].rendu) {
        const el = pillEl(groups[0]);
        last.replaceWith(el);
        return el;
      }
    }
    const el = pillEl({ m, membres: [m], rendu: eventRendering(m) });
    box.appendChild(el);
    return el;
  }

  return { pillEl, addEvent, pillDocumentState, refreshPillsDocuments, resetThreadDocs };
}
