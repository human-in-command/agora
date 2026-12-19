// typecheck-ceiling: 1
/*
 * Odea v2 — the user's interface, decks-screen-card.js:
 * a block as a card in the deck screen: its body by kind, the tag, the card with its remarks and the input under it, the notes, and the decision buttons.
 *
 * Native ES module, no build tool; entry point and loading rules: decks-screen.js.
 */

import { clear, h, when } from './core.js';
import { authorName, renderInline, renderMermaid } from './messages.js';
import { imageFrame, fileCard, videoReader, audioReader } from './attachments.js';
import { rendered } from './attachments-pure.js';
import { blockChoices, asksDecision, statusClass, attachmentKey, remarkAuthor, headerBody, sendClears, followDraft, isSection, documentImages, remarksLabel, choiceShortcut, imageRank, blockSign, cardTitle, fileOf, classifyDeckAttachment } from './decks-pure.js';
import { tp } from './i18n-pure.js';
import { quoteTooLong, tooLongLabel, blockCommentButtonState, verdictButtonTitle } from './decks-pure.js';
import { STATUS_ICON, IDENTITY_HUMAN, ic } from './decks-screen-shared.js';

/** a block as a card in the deck screen: its body by kind, the tag, the card with its remarks and the input under it, the notes, and the decision buttons. */
export function createDeckCard({
  sectionBody, reading, renderedText, tid, state, videoWorkshop, renders, isNatureReading, pill, previousVerdictAndDiff, versionsButton, blockActions, openPassageDiscussion, choose, brs, passageQuote, openBlockModal, draw, canWrite, pendingPassage, sendRemark, showRefusal, readOnlyReasonFor, grid, center, openSheet, focusInput, decide,
}) {
  function blockBody(b) {
    if (isSection(b)) return sectionBody(b);
    // a document to read renders the whole block, like Markdown reading (titles, tables,
    // code), without extracting its first title.
    if (reading() && b.type !== 'attachment') {
      return h('div', { class: 'trv-text' }, renderedText(b.id, b.content || '', 'msg-body doc-body'));
    }
    if (b.type === 'attachment') {
      const p = b.attachment || {};
      const kind = classifyDeckAttachment(p);
      const attachment = fileOf(p);
      const attUrl = p.id ? `/api/v3/threads/${tid}/attachments/${p.id}` : '';
      const sizeStr = p.size ? (p.size < 1024 ? `${p.size} B` : p.size < 1048576 ? `${(p.size / 1024).toFixed(1)} KB` : `${(p.size / 1048576).toFixed(1)} MB`) : '';
      const triggerDownload = (ev) => {
        ev.preventDefault();
        ev.stopPropagation();
        if (!attUrl) return;
        fetch(attUrl, { credentials: 'same-origin', headers: { 'X-Odea-Interface': '1' } })
          .then((r) => (r.ok ? r.blob() : Promise.reject(new Error(String(r.status)))))
          .then((blob) => {
            const u = URL.createObjectURL(blob);
            const a = h('a', { href: u, download: p.name || 'file' });
            document.body.appendChild(a);
            a.click();
            a.remove();
            setTimeout(() => URL.revokeObjectURL(u), 5000);
          })
          .catch(() => {});
      };
      const attHeader = (badge) => h('div', { class: 'trv-att-head' },
        h('span', { class: 'trv-num', text: `#${b.id}` }),
        h('span', { class: 'trv-att-name', text: p.name || 'File' }),
        badge ? h('span', { class: 'trv-att-badge', text: badge }) : null,
        sizeStr ? h('span', { class: 'trv-att-size', text: sizeStr }) : null,
        attUrl ? h('button', { class: 'trv-att-dl', type: 'button', title: p.name || 'Download', onclick: triggerDownload, text: '↓' }) : null);
      const sheet = () => (p.deleted || !attUrl
        ? h('div', { class: 'trv-sheet-card faint', text: p.deleted ? tp('te.file_deleted') : (p.name || 'Fichier') })
        : h('div', { class: 'trv-att-card' }, attHeader('')));
      const buildAttachmentNode = () => {
        if (kind === 'image') {
          // One click opens one thing: the image full screen, over the images of this document
          // only (with the remarks and the choices of the block beside it, `videoWorkshop`).
          const wrap = h('div', { class: 'trv-img' },
            imageFrame(tid, attachment, { taille: state.mode === 'bureau' ? 'l' : 'm', visio: () => {
              const images = documentImages(state.blocs);
              return { liste: images, index: imageRank(images, b.id), repondre: false, assemblage: videoWorkshop(b) };
            } }),
            h('span', { class: 'trv-num', text: `#${b.id}` }));
          return wrap;
        }
        if (kind === 'markdown' || kind === 'text' || kind === 'html') {
          const bodyBox = h('div', { class: 'trv-att-body faint', text: '…' });
          const card = h('div', { class: `trv-att-card trv-att-${kind}` },
            attHeader(kind === 'html' ? 'HTML' : kind === 'markdown' ? 'Markdown' : 'Text'),
            bodyBox);
          if (attUrl) {
            fetch(attUrl, { credentials: 'same-origin', headers: { 'X-Odea-Interface': '1' } })
              .then((r) => (r.ok ? r.text() : Promise.reject(new Error(String(r.status)))))
              .then((txt) => {
                bodyBox.classList.remove('faint');
                if (kind === 'markdown') {
                  clear(bodyBox).appendChild(renderedText(b.id, txt, 'msg-body trv-md'));
                  renderMermaid(bodyBox);
                } else if (kind === 'html') {
                  const iframe = h('iframe', {
                    class: 'trv-html-frame',
                    sandbox: 'allow-scripts',
                    referrerpolicy: 'no-referrer',
                    title: p.name || 'HTML preview',
                  });
                  iframe.srcdoc = txt;
                  clear(bodyBox).appendChild(iframe);
                } else {
                  const pre = h('pre', { class: 'trv-code-att' }, h('code', { text: txt.length > 60000 ? `${txt.slice(0, 60000)}\n…` : txt }));
                  clear(bodyBox).appendChild(pre);
                }
              })
              .catch(() => { bodyBox.textContent = p.name || 'Unable to load attachment'; });
          }
          return card;
        }
        if (kind === 'video' && attUrl) {
          return h('div', { class: 'trv-att-card trv-att-video' },
            attHeader('Video'),
            videoReader(tid, attachment));
        }
        if (kind === 'audio' && attUrl) {
          return h('div', { class: 'trv-att-card trv-att-audio' },
            attHeader('Audio'),
            audioReader(tid, attachment));
        }
        if (!p.deleted && rendered(attachment)) {
          return h('div', { class: 'trv-file' }, fileCard(tid, attachment, {
            fiche: () => h('div', { class: 'trv-img' }, sheet(), h('span', { class: 'trv-num', text: `#${b.id}` })),
            num: b.id, legende: b.caption,
          }));
        }
        return h('div', { class: 'trv-img' }, sheet(), h('span', { class: 'trv-num', text: `#${b.id}` }));
      };
      // the frame (and the error replacing it) stays; the status tag changes
      const frame = renders.prendre(attachmentKey(b), buildAttachmentNode);
      const st = frame.querySelector(':scope > .trv-st');
      if (st) st.remove();
      const tag = blockTag(b);
      if (tag) frame.appendChild(tag);
      return frame;
    }
    // a "## title" block followed by real content is titled
    const t = cardTitle(b);
    return h('div', { class: 'trv-text' },
      h('div', { class: 'trv-text-h' }, h('span', { class: 'trv-num', text: `#${b.id}` }),
        blockTag(b)),
      t ? h('h3', { class: 'trv-card-t', text: t }) : null,
      renderedText(b.id, t ? headerBody(b) : b.content, 'msg-body trv-md'));
  }

  /** The already set status, or "Commented" in place of "to see". */
  function blockTag(b) {
    if (reading() || isNatureReading()) return null;
    const s = blockSign(b, blockChoices(b));
    if (!s) return null;
    return h('span', { class: `trv-st st-${s.cle}` }, pill(s.cle), s.libelle);
  }

  function card(b, asTile = false) {
    const tileMode = asTile && b.type === 'attachment' && !b.contents && !reading() && !isNatureReading() && state.mode === 'bureau';
    const decided = b.status && b.status !== 'to_review';
    const art = h('article', {
      class: `trv-card st-${statusClass(b.status)}${tileMode ? ' is-tile' : ''}${decided ? ' is-decided' : ''}${b.id === state.courant && state.entete === null ? ' foc' : ''}${b.archived ? ' archive' : ''}`,
      dataset: { bloc: b.id, f: `c${b.id}` },
      tabindex: '-1',
      'aria-label': [tp('te.block_n', { id: b.id }), b.archived ? tp('core.palier_archive')
        : ((blockSign(b, blockChoices(b)) || {}).libelle || (asksDecision(b) ? tp('trv.st_to_see') : '')).toLowerCase()].filter(Boolean).join(', '),
    });
    if (tileMode) {
      const capText = (b.caption || (b.attachment && b.attachment.name) || `#${b.id}`).trim();
      const capRow = h('div', { class: 'trv-tile-cap' },
        h('span', { class: 'trv-tile-title', title: capText }, b.caption ? renderInline(b.caption) : capText),
        h('span', { class: 'trv-tile-ver', text: `v${b.version || 1}` }));
      art.append(...[
        previousVerdictAndDiff(b),
        blockBody(b),
        capRow,
        note(b),
        decision(b),
        underRemarks(b),
        inputUnderCard(b),
        h('div', { class: 'trv-meta trv-tile-meta' },
          h('span', {}, `${authorName(b.author)} · ${when(b.modified_at || b.created_at)} · `, versionsButton(b),
            b.archived ? ` · ${tp('core.palier_archive')}` : ''),
          blockActions(b)),
      ].filter(Boolean));
    } else {
      art.append(...[
        previousVerdictAndDiff(b),
        blockBody(b),
        b.type === 'attachment' && b.caption ? h('div', { class: 'trv-leg' }, renderInline(b.caption)) : null,
        underRemarks(b),
        ...(b.contents || []).map(part),
        h('div', { class: 'trv-meta' }, h('span', {}, `${authorName(b.author)} · ${when(b.modified_at || b.created_at)} · `, versionsButton(b),
          b.archived ? ` · ${tp('core.palier_archive')}` : ''), blockActions(b)),
        note(b), decision(b), inputUnderCard(b),
      ].filter(Boolean));
    }
    art.addEventListener('click', (ev) => {
      if (ev.target.closest('button, a, textarea, input, summary, th, .attachment-frame')) return;
      // a text selection stays: rendering would lose it (#127)
      const s = getSelection();
      if (s && !s.isCollapsed) return;
      if (ev.target.closest('mark.trv-pas')) { openPassageDiscussion(Number(ev.target.closest('[data-bloc]').dataset.bloc)); return; }
      choose(b.id, false);
    });
    // on the keyboard, the card taking focus becomes the current one (shortcuts and remarks
    // follow it); a focus set by script after a mouse click moves nothing
    art.addEventListener('focusin', () => {
      if (state.mode !== 'bureau' || b.id === state.courant) return;
      let keyboard = false;
      try { keyboard = art.matches(':focus-visible') || !!art.querySelector(':focus-visible'); } catch (e) { keyboard = false; }
      if (keyboard) choose(b.id, false);
    });
    return art;
  }

  /**
   * A further content of a panel, inside the card of the block that opens it: its own
   * remarks, no decision.
   */
  function part(b) {
    return h('div', { class: `trv-part${b.archived ? ' archive' : ''}`, dataset: { bloc: b.id } }, ...[
      previousVerdictAndDiff(b),
      blockBody(b),
      h('div', { class: 'trv-part-f' }, b.type === 'attachment' && b.caption ? h('div', { class: 'trv-leg' }, renderInline(b.caption)) : null,
        blockActions(b), decision(b)),
      underRemarks(b),
      inputUnderCard(b),
    ].filter(Boolean));
  }

  /**
   * Under each block on desktop: fixed-height remark area showing at most the last 2 remarks
   * (clamped to 2 lines each), plus "+ N autres" opening the block modal. Unsent human remarks
   * and local drafts carry a gold left border ("brouillon · partira avec vos retours").
   */
  function underRemarks(b) {
    if (state.mode !== 'bureau') return null;
    const rs = b.remarks || [];
    const hasDraft = brs.a(b.id) && !state.saisieCarte.has(b.id);
    if (!rs.length && !hasDraft) return null;
    const shown = rs.slice(-2);
    const hiddenCount = Math.max(0, rs.length - shown.length);
    const items = shown.map((r) => {
      const a = remarkAuthor(r);
      const human = !!a && a.agent_type === IDENTITY_HUMAN;
      const unsent = human && state.remarqueIdInitial !== null && r.id > state.remarqueIdInitial;
      const x = h('button', {
        class: `trv-rs-r${human ? ' humain' : ''}${unsent ? ' draft-unsent' : ''}`,
        type: 'button',
        role: 'listitem',
        title: 'Ouvrir la discussion complète',
        dataset: { f: `rs${r.id}` },
      },
      h('span', { class: 'trv-rs-h' },
        h('b', { text: authorName(a) }),
        h('span', { class: 'faint', text: when(r.created_at || r.at) }),
        unsent ? h('span', { class: 'trv-draft-tag', text: 'brouillon' }) : null),
      passageQuote(r.anchor, 80, 'trv-rs-q'),
      h('span', { class: 'trv-rs-c', text: String(r.body || '').replace(/\s+/g, ' ').trim() }));
      x.addEventListener('click', (ev) => {
        if (ev.target.closest('a')) return;
        ev.stopPropagation();
        openBlockModal(b.id);
      });
      return x;
    });
    if (hasDraft) {
      const d = h('button', { class: 'trv-rs-r humain draft-unsent', type: 'button', role: 'listitem' },
        h('span', { class: 'trv-rs-h' }, h('b', { text: 'Brouillon' }), h('span', { class: 'trv-draft-tag', text: 'partira avec vos retours' })),
        h('span', { class: 'trv-rs-c', text: brs.lire(b.id).replace(/\s+/g, ' ').trim() }));
      d.addEventListener('click', (ev) => { ev.stopPropagation(); state.saisieCarte.add(b.id); draw(true); });
      items.push(d);
    }
    if (hiddenCount > 0) {
      const more = h('button', { class: 'trv-rs-more', type: 'button', text: `+ ${hiddenCount} autre${hiddenCount > 1 ? 's' : ''}` });
      more.addEventListener('click', (ev) => { ev.stopPropagation(); openBlockModal(b.id); });
      items.push(more);
    }
    return h('div', { class: 'trv-rs', role: 'list', 'aria-label': tp('te.rem_on_block_aria', { id: b.id }) }, items);
  }

  function note(b) {
    const n = state.notes.get(b.id);
    return n ? h('div', { class: 'trv-note', role: 'alert', text: n }) : null;
  }

  /**
   * in Board mode on desktop, direct input of a remark right under the targeted card
   * (without a side drawer detour, without waking the agent before "Send my feedback to the
   * thread", and automatic switch to "To redo" if the card was still "To see").
   */
  function inputUnderCard(b) {
    if (reading() || state.mode !== 'bureau' || b.archived || !canWrite()) return null;
    const passage = pendingPassage(b.id);
    const open = state.saisieCarte.has(b.id) || brs.a(b.id) || !!passage;
    if (!open) return null;
    const ta = h('textarea', { class: 'trv-inline-ta', rows: '2',
      placeholder: tp('te.inline_ph', { id: b.id }),
      'aria-label': tp('te.inline_aria', { id: b.id }),
      dataset: { bloc: String(b.id), f: `ta${b.id}` } });
    ta.value = brs.lire(b.id);
    followDraft(ta, (text) => brs.garder(b.id, text));
    const err = h('div', { class: 'cmp-stat', role: 'alert' });
    const close = h('button', { class: 'btn small', type: 'button', text: tp('common.close') });
    const ok = h('button', { class: 'btn small primary', type: 'button', text: tp('te.note_on_n', { id: b.id }) });
    close.addEventListener('click', (ev) => {
      ev.stopPropagation();
      state.saisieCarte.delete(b.id);
      if (passage) state.passageCarte = null;
      draw(true);
    });
    ok.addEventListener('click', async (ev) => {
      ev.stopPropagation();
      const text = ta.value.trim();
      if (!text) { ta.focus(); return; }
      ok.disabled = true;
      clear(err);
      try {
        await sendRemark(b.id, passage ? passage.ancre : null, text, { auto_resume: asksDecision(b) });
        if (sendClears(text, brs.lire(b.id))) brs.garder(b.id, '');
        state.saisieCarte.delete(b.id);
        if (passage && state.passageCarte === passage) state.passageCarte = null;
        draw(true);
      } catch (e) {
        ok.disabled = false;
        showRefusal(err, e);
      }
    });
    ta.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); ok.click(); }
      if (ev.key === 'Escape' && !ta.value.trim()) { ev.preventDefault(); ev.stopPropagation(); close.click(); }
    });
    const tooLong = passage && quoteTooLong(passage.ancre)
      ? h('p', { class: 'trv-pc-too-many', role: 'alert', text: tooLongLabel() }) : null;
    return h('div', { class: 'trv-inline-box' }, passageQuote(passage && passage.ancre, 300), tooLong, ta,
      h('div', { class: 'trv-inline-act' },
        h('span', { class: 'faint', text: asksDecision(b) ? tp('te.inline_quiet_redo') : tp('te.inline_quiet_read') }),
        close, ok),
      err);
  }

  function decision(b) {
    const n = (b.remarks || []).length;
    const roReason = readOnlyReasonFor(b);
    const rqState = blockCommentButtonState({ readOnlyReason: roReason, remarkCount: n });
    const rq = h('button', { class: 'trv-rq', type: 'button', disabled: rqState.disabled, title: rqState.title, dataset: { f: `r${b.id}` },
      'aria-label': tp('te.write_block_aria', { id: b.id, rem: remarksLabel(n) }) + (brs.a(b.id) ? tp('te.a_draft_suffix') : '') },
    ic('bulle'), n ? String(n) : null, brs.a(b.id) ? h('i', { class: 'trv-rq-br', 'aria-hidden': 'true' }) : null);
    rq.addEventListener('click', () => {
      if (rqState.mode === 'disabled') return;
      if (rqState.mode === 'modal_readonly') {
        openBlockModal(b.id);
        return;
      }
      if (pendingPassage(b.id)) state.passageCarte = null;
      if (state.mode === 'bureau' && !reading() && !grid()) {
        state.saisieCarte.add(b.id);
        choose(b.id, false);
        draw(true);
        const ta = center.querySelector(`.trv-inline-ta[data-bloc="${b.id}"]`);
        if (ta) ta.focus({ preventScroll: true });
        return;
      }
      state.cible = b.id;
      state.sigCompo = '';
      choose(b.id, false);
      if (state.mode === 'mobile') openSheet(true); else focusInput();
    });
    // a panel without choices asks no decision: it can still be commented on
    const ch = blockChoices(b);
    if (reading() || !ch.length) return h('div', { class: 'trv-dec lire' }, rq);
    if (b.archived) return h('div', { class: 'trv-dec' }, h('span', { class: 'faint trv-dec-note', text: tp('te.archived_no_decide') }), rq);
    // the buttons are the choices of the panel; an agent's choice, neutral, carries its
    // shortcut in place of the icon
    return h('div', { class: `trv-dec${ch.length > 3 ? ' many' : ''}`, style: `--n:${ch.length}` }, ch.map((c, i) => {
      const s = c.cle;
      const k = choiceShortcut(c, i, ch);
      const on = b.status === s;
      const x = h('button', { class: `st-${statusClass(s)}${on ? ' on' : ''}`, type: 'button', 'aria-pressed': String(on),
        disabled: !!roReason || state.envoi.has(b.id),
        title: verdictButtonTitle({ choiceLabel: c.libelle, shortcut: k, isActive: on, readOnlyReason: roReason }),
        dataset: { f: `s${b.id}-${s}` } },
      STATUS_ICON[s] ? ic(STATUS_ICON[s]) : h('kbd', { class: 'trv-dec-k', 'aria-hidden': 'true', text: k }), h('span', { text: c.libelle }));
      x.addEventListener('click', (ev) => { choose(b.id, false); decide(b.id, s, false, ev.detail > 0); });
      return x;
    }), rq);
  }

  return { blockBody, card, note, decision };
}
