/*
 * Odea v2 — the user's interface, decks-screen-card-head.js:
 * the center of the deck screen and the head of a card: the central zone, the header and section blocks, their attachments, the actions menu, the proposals marks, the versions and history, and the video workshop.
 *
 * Native ES module, no build tool; entry point and loading rules: decks-screen.js.
 */

import { api, clear, errorBox, h, when } from './core.js';
import { authorName, renderInline, renderMermaid } from './messages.js';
import { imageFrame, fileCard, thumbnail } from './attachments.js';
import { blockChoices, statusClass, headerBody, isHeader, isSection, isLiveSection, documentImages, remarksLabel, choiceShortcut, rows as rowList, laidOutRows, imageRank, headerTitle, keyStroke, fileOf, classifyDeckAttachment } from './decks-pure.js';
import { tn, tp } from './i18n-pure.js';
import { blockLineDiff, versionsPath, proposalsLabel, versionLine, openOnesOf, recentVersions } from './decks-pure.js';
import { blockCommentButtonState } from './decks-pure.js';
import { ic, windowName, nameIt } from './decks-screen-shared.js';

/** the center of the deck screen and the head of a card: the central zone, the header and section blocks, their attachments, the actions menu, the proposals marks, the versions and history, and the video workshop. */
export function createDeckCardHead({
  boardCols, keepReading, center, state, words, isNatureReading, seg, banner, draftBanner, laidOut, card, renderBlockModal, readOnlyReasonFor, brs, openBlockModal, focusInput, renderedText, draw, openSheet, renders, tid, reading, canFile, moveDialog, canCorrect, correctDialog, propositionDialog, block, openWindow, closeWindow, canWrite, panelOf, decide, sendRemark,
}) {
  function drawCenter(v) {
    const cols = boardCols();
    const putBack = keepReading(center);
    clear(center);
    if (!state.blocs.length) {
      center.appendChild(h('p', { class: 'faint trv-empty', text: tp('te.no_blocks_yet', { ce: words().Ce }) }));
      return;
    }
    // Filters sit right above the blocks.
    if (!isNatureReading() && !seg.hidden) {
      center.appendChild(h('div', { class: 'trv-filters-bar' }, seg));
    }
    for (const ban of [banner(v), draftBanner(v)]) if (ban) center.appendChild(ban);
    // a row of panels anywhere widens every chapter: their edges stay in line
    const rowsOf = new Map(laidOut() ? v.sections.map((s) => [s, laidOutRows(s.blocs, state.blocs)]) : []);
    const wide = [...rowsOf.values()].flat().some((r) => r.length > 1) ? 2 : cols;
    for (const s of v.sections) {
      const placed = rowsOf.get(s);
      const sec = h('section', { class: `trv-section${s.entete && isSection(s.entete) ? ' section' : ''}${wide > 1 ? ` cols-${wide}` : ''}` });
      if (s.entete) sec.appendChild(header(s.entete, s));
      const isImageBlock = (b) => !!(b && b.type === 'attachment' && b.attachment && classifyDeckAttachment(b.attachment) === 'image');
      const hasImages = (s.blocs || []).some(isImageBlock);
      if (cols > 1 && hasImages) {
        const tiles = h('div', { class: `trv-tiles cols-${cols} size-${state.imgSize}` },
          (s.blocs || []).map((b) => {
            if (isSection(b)) {
              const hdr = header(b);
              hdr.classList.add('trv-card-full');
              return hdr;
            }
            const img = isImageBlock(b);
            const c = card(b, img);
            if (!img) c.classList.add('trv-card-full');
            return c;
          }));
        sec.appendChild(tiles);
      } else {
        for (const r of placed || rowList(s.blocs, 1)) {
          sec.appendChild(h('div', { class: `trv-row${r.length > 1 ? ` side n${Math.min(r.length, 3)}` : ''}` },
            r.map((b) => (isSection(b) ? header(b) : card(b, r.length > 1)))));
        }
      }
      center.appendChild(sec);
    }
    putBack();
    renderMermaid();
    if (state.modalBloc !== null) renderBlockModal();
  }

  /**
   * A section heading: a click chooses it and shows its remarks on the right, without status
   * buttons. A real section reads as an intertitle (its title, description, number of
   * blocks) and can be moved. `s`: its group, if it opens the view.
   */
  function header(b, s = null) {
    const n = (b.remarks || []).length;
    const roReason = readOnlyReasonFor(b);
    const rqState = blockCommentButtonState({ readOnlyReason: roReason, remarkCount: n });
    const rq = h('button', { class: 'trv-rq', type: 'button', disabled: rqState.disabled,
      title: roReason ? rqState.title : tp('te.sec_remarks_tip'), dataset: { f: `r${b.id}` },
      'aria-label': tp('te.sec_rem_aria', { id: b.id, rem: remarksLabel(n) }) + (brs.a(b.id) ? tp('te.a_draft_suffix') : '') },
    ic('bulle'), n ? String(n) : null, brs.a(b.id) ? h('i', { class: 'trv-rq-br', 'aria-hidden': 'true' }) : null);
    rq.addEventListener('click', () => {
      if (rqState.mode === 'disabled') return;
      if (rqState.mode === 'modal_readonly') { openBlockModal(b.id); return; }
      state.cible = b.id;
      state.sigCompo = '';
      chooseHeader(b.id);
      if (state.mode !== 'mobile') focusInput();
    });
    const section = isSection(b);
    const count = section && s ? s.blocs.filter((x) => !isHeader(x) && !x.archived).length : null;
    const el = h('div', { class: `trv-header${section ? ' trv-section-block' : ''}${b.archived ? ' archive' : ''}${state.entete === b.id ? ' foc' : ''}`,
      dataset: { bloc: b.id, f: `e${b.id}` }, tabindex: '-1', 'aria-label': section ? tp('te.sec_aria', { titre: headerTitle(b) }) : null },
    section ? sectionBody(b) : renderedText(b.id, b.content, 'msg-body trv-md'),
    h('div', { class: 'trv-header-footer' },
      h('div', { class: 'trv-meta' }, [section ? (count !== null ? `${tn('docs.blocks', count)} · ` : 'section · ') : null,
        `#${b.id} · ${authorName(b.author)} · `, versionsButton(b), b.archived ? tp('te.archived_suffix') : null]),
      h('div', { class: 'trv-header-g' }, blockActions(b), rq)));
    el.addEventListener('click', (ev) => {
      if (ev.target.closest('button, a')) return;
      chooseHeader(b.id);
    });
    return el;
  }

  /** Choose a heading: its remarks on the right (on phones, the sheet). */
  function chooseHeader(id) {
    state.entete = id;
    draw();
    if (state.mode === 'mobile') openSheet(true);
  }

  /**
   * The title and description of a section; also the attachment it carries: the context
   * image, beside its text, caption below; a PDF or archive as a card under the text. The
   * frame passes from one rendering to the next (like blocks).
   */
  function sectionAttachment(b) {
    const p = b.attachment && !b.attachment.deleted ? fileOf(b.attachment) : null;
    if (!p) return null;
    return renders.prendre(`s${b.id}|${p.id}`, () => {
      const caption = b.caption ? h('div', { class: 'trv-leg' }, renderInline(b.caption)) : null;
      if (/^image\//.test(p.type || '')) {
        // the image of a section opens in the deck's sequence (it counts there, at its
        // place); the bar: the remark only, a section is not decided
        return h('div', { class: 'trv-section-img' },
          imageFrame(tid, p, { taille: 'm', visio: () => {
            const images = documentImages(state.blocs);
            return { liste: images, index: imageRank(images, b.id), repondre: false, assemblage: videoWorkshop(b) };
          } }), caption);
      }
      return h('div', { class: 'trv-section-file' },
        fileCard(tid, p,
          { fiche: () => h('div', { class: 'trv-img' },
            h('div', { class: 'trv-sheet-card faint', text: p.name || tp('pieces.kind_file') }),
            h('span', { class: 'trv-num', text: `#${b.id}` })), num: b.id, legende: b.caption }));
    });
  }

  function sectionBody(b) {
    const d = headerBody(b);
    const attachment = sectionAttachment(b);
    const image = attachment && attachment.classList.contains('trv-section-img');
    return h('div', { class: `trv-section-c${image ? ' with-image' : ''}` },
      h('div', { class: 'trv-sect-tx' }, h('h2', { class: 'trv-section-t', text: headerTitle(b) }),
        d ? renderedText(b.id, d, `msg-body trv-md trv-section-d${reading() ? ' doc-body' : ''}`) : null),
      attachment);
  }

  /**
   * "Move…" of a block or section: the places window (v65 server, open thread); nothing
   * otherwise.
   */
  function moveButton(b) {
    if (!canFile() || b.archived) return null;
    const x = h('button', { class: 'trv-exp', type: 'button', dataset: { f: `d${b.id}` }, title: tp('te.move_dots'),
      'aria-label': isLiveSection(b) ? tp('te.move_sec_aria', { titre: headerTitle(b) }) : tp('te.move_block_aria', { id: b.id }) },
    ic('deplacer'), h('span', { text: tp('te.move_btn') }));
    x.addEventListener('click', (ev) => { ev.stopPropagation(); moveDialog(b.id); });
    return x;
  }

  // -- proposals (v65 server)

  /**
   * The actions of a block, beside its signature: its open proposals, and, in a deck to
   * decide, the ⋯ menu holding Correct, Move and history: the card only shows the human
   * deciding and commenting. A document to read keeps its actions inline.
   */
  function blockActions(b) {
    const g = [propositionsMark(b), reading() ? correctButton(b) : blockMenuButton(b),
      ...(reading() ? [moveButton(b)] : [])].filter(Boolean);
    return g.length ? h('span', { class: 'trv-gb' }, g) : null;
  }

  /**
   * The ⋯ menu of the block: Correct the text, Move…, History (version N). Only one open at
   * a time (`etat.menuBloc`); it closes on click elsewhere and on Escape.
   */
  function blockMenuButton(b) {
    const items = [
      canCorrect(b) ? { cle: 'corriger', ic: 'crayon', texte: tp('te.edit_text'), note: tp('te.applies_now'),
        agir: () => correctDialog(b.id) } : null,
      canFile() && !b.archived ? { cle: 'deplacer', ic: 'deplacer', texte: tp('te.move_dots'),
        agir: () => moveDialog(b.id) } : null,
      { cle: 'historique', ic: 'doc', texte: tp('te.history_ver', { v: b.version }),
        agir: () => historyDialog(b.id) },
    ].filter(Boolean);
    const opened = state.menuBloc === b.id;
    const what = isLiveSection(b) ? tp('trv.the_section', { nom: headerTitle(b) }) : tp('te.the_block', { id: b.id });
    const x = h('button', { class: `trv-menu3-b${opened ? ' on' : ''}`, type: 'button', dataset: { f: `x${b.id}` },
      'aria-label': tp('te.more_actions_on', { quoi: what }), 'aria-haspopup': 'true', 'aria-expanded': String(opened),
      title: tp('te.more_actions') }, ic('points'));
    x.addEventListener('click', (ev) => {
      ev.stopPropagation();
      state.menuBloc = opened ? null : b.id;
      draw();
    });
    if (!opened) return x;
    const menu = h('div', { class: 'trv-menu3', role: 'menu', 'aria-label': tp('te.more_actions_on', { quoi: what }) },
      items.map((it) => {
        const y = h('button', { class: 'trv-menu3-i', type: 'button', role: 'menuitem',
          dataset: { f: `x${b.id}-${it.cle}` } },
        ic(it.ic), h('span', { class: 'trv-menu3-t' }, h('span', { text: it.texte }),
          it.note ? h('small', { class: 'trv-menu3-n', text: it.note }) : null));
        y.addEventListener('click', (ev) => {
          ev.stopPropagation();
          state.menuBloc = null;
          draw();
          it.agir();
        });
        return y;
      }));
    return h('span', { class: 'trv-menu3-frame' }, x, menu);
  }

  /** The discreet sign of a block carrying open proposals: it opens them. */
  function propositionsMark(b) {
    const n = openOnesOf(b).length;
    if (!n || b.archived) return null;
    const x = h('button', { class: 'trv-prop', type: 'button', dataset: { f: `p${b.id}` }, title: tp('te.read_decide'),
      'aria-label': tp('te.props_block_aria', { p: proposalsLabel(n), id: b.id }) }, ic('proposition'), h('span', { text: proposalsLabel(n) }));
    x.addEventListener('click', (ev) => { ev.stopPropagation(); propositionDialog(b.id); });
    return x;
  }

  function correctButton(b) {
    if (!canCorrect(b)) return null;
    const x = h('button', { class: 'trv-exp', type: 'button', dataset: { f: `k${b.id}` }, title: tp('te.edit_tip'),
      'aria-label': isSection(b) ? tp('te.edit_sec_aria', { titre: headerTitle(b) }) : tp('te.edit_block_aria', { id: b.id }) },
    ic('crayon'), h('span', { text: tp('te.edit_btn') }));
    x.addEventListener('click', (ev) => { ev.stopPropagation(); correctDialog(b.id); });
    return x;
  }

  /**
   * "version N" of the signature opens the block history; in a deck to decide, history lives
   * in the block ⋯: the text is no longer clickable.
   */
  /** Previous verdict badge + inline diff when a decided block was updated in place. */
  function previousVerdictAndDiff(b) {
    const pv = b && b.previous_verdict;
    const hasDiff = b && b.type !== 'attachment' && typeof b.previous_content === 'string'
      && b.previous_content !== (b.content || '') && !state.masquerDiff;
    if (!pv && !hasDiff) return null;
    const nodes = [];
    if (pv && pv.status) {
      const ch = blockChoices(b).find((c) => c.cle === pv.status);
      const stLabel = ch ? ch.libelle : pv.status;
      nodes.push(h('div', { class: 'trv-prev-verdict' },
        h('span', { class: 'trv-prev-verdict-badge', text: tp('te.prev_verdict', { v: pv.version, st: stLabel }) })));
    }
    if (hasDiff) {
      const d = blockLineDiff(b.previous_content, b.content || '');
      if (d.lines.length) {
        const signs = { ajout: '+', retrait: '−', contexte: ' ', saut: '…' };
        const prevV = (pv && pv.version) || Math.max(1, (b.version || 2) - 1);
        nodes.push(h('details', { class: 'trv-diff trv-ver-diff', open: !!pv },
          h('summary', { class: 'trv-diff-b' },
            h('span', { class: 'trv-ver-diff-t', text: tp('te.ver_diff_label', { v: prevV }) }),
            h('span', { class: 'add-act', text: `+${d.ajouts}` }),
            h('span', { class: 're', text: `−${d.retraits}` })),
          d.lines.map((l) => h('div', { class: `trv-diff-l ${l.genre}` },
            h('span', { class: 'trv-diff-s', 'aria-hidden': 'true', text: signs[l.genre] }),
            h('span', { class: 'trv-diff-t', text: l.genre === 'saut' ? '' : l.texte })))));
      }
    }
    return nodes.length ? h('div', { class: 'trv-ver-banner' }, ...nodes) : null;
  }

  function versionsButton(b) {
    if (!reading()) return h('span', { text: `version ${b.version}` });
    const x = h('button', { class: 'trv-to', type: 'button', dataset: { f: `v${b.id}` }, title: tp('te.block_history'),
      'aria-label': tp('te.ver_hist_aria', { v: b.version, id: b.id }), text: `version ${b.version}` });
    x.addEventListener('click', (ev) => { ev.stopPropagation(); historyDialog(b.id); });
    return x;
  }

  /**
   * The history of a block: its versions, most recent first; the one a proposal wrote says
   * so.
   */
  function historyDialog(id) {
    const b0 = block(id);
    if (!b0) return;
    openWindow(tp('te.hist_dlg_title', { nom: windowName(b0) }), (box) => {
      box.addEventListener('submit', (ev) => ev.preventDefault());
      const list = h('ol', { class: 'trv-hist' }, h('li', { class: 'faint', text: tp('common.loading') }));
      const close = h('button', { class: 'btn', type: 'button', text: tp('common.close') });
      close.addEventListener('click', () => closeWindow());
      api('GET', versionsPath(tid, id)).then((r) => {
        if (!list.isConnected) return;
        const versionItems = (r && (r.versions || r.items)) || [];
        clear(list).append(...recentVersions(versionItems).map((v) => {
          const l = versionLine(v, nameIt, blockChoices(b0));
          const hasAttachment = v.attachment != null || v.piece_id != null;
          const text = ['add', 'edit'].includes(v.operation) ? (hasAttachment ? v.caption : v.content) : null;
          return h('li', { class: `trv-hist-l${l.proposition ? ' prop' : ''}` },
            h('span', { class: 'trv-hist-v', text: `v${v.version}` }),
            h('div', { class: 'trv-hist-c' },
              h('div', { class: 'trv-hist-q' }, h('b', { text: l.quoi }), h('span', { class: 'faint', text: when(v.at) })),
              l.proposition ? h('span', { class: 'trv-hist-p' }, ic('proposition'), l.proposition) : null,
              text ? h('details', { class: 'trv-hist-d' }, h('summary', { text: hasAttachment ? tp('te.see_caption') : tp('te.see_text') }),
                h('pre', { class: 'trv-fen-pre', text: text })) : null));
        }));
      }, (e) => { if (list.isConnected) clear(list).append(h('li', {}, errorBox(e))); });
      return [list, h('div', { class: 'trv-fen-a' }, close)];
    }, 'large');
  }

  /**
   * The context the viewer places under the image of a block (a bar under the image): the
   * choices of the shown block with their shortcut and color (none for a section or a panel
   * without choices), the remark on the block, and the card actions: the
   * same POST as from the screen, the block state reread after each action. Without writing
   * (closed thread, archived document), no bar at all.
   */
  function videoWorkshop(b) {
    if (!canWrite()) return null;
    return {
      choix: (id) => blockChoices(block(panelOf(id))).map((c, i, all) => (
        { cle: c.cle, libelle: c.libelle, raccourci: choiceShortcut(c, i, all), classe: statusClass(c.cle) })),
      peutEcrire: canWrite(),
      libelleRemarques: remarksLabel,
      lire: (id) => { const x = block(id); const p = block(panelOf(id)); return { statut: p ? p.status : null, remarques: x ? (x.remarks || []).length : 0 }; },
      note: (id) => state.notes.get(panelOf(id)) || null,
      decider: (id, key) => decide(panelOf(id), key, false),
      remarquer: (id, t) => sendRemark(id, null, t),
      touche: (k, id) => keyStroke(k, blockChoices(block(panelOf(id)))),
      classeDe: statusClass,
      miniature: (id) => thumbnail(tid, id, 's'),
      contexte: () => ({
        blocs: state.blocs || [],
        remarques: state.remarques || [],
        round: state.selectedRound || state.latestRound || 1,
      }),
    };
  }

  return { drawCenter, header, chooseHeader, sectionAttachment, sectionBody, blockActions, propositionsMark, previousVerdictAndDiff, versionsButton, historyDialog, videoWorkshop };
}
