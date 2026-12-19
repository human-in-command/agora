/*
 * Odea v2 — the user's interface, decks-screen-draw.js:
 * the drawing of the deck screen: focus kept across a redraw, the draft banners, the top of the screen, the menu and its actions, the filters, and the rendering of the three zones.
 *
 * Native ES module, no build tool; entry point and loading rules: decks-screen.js.
 */

import { clear, h } from './core.js';
import { authorName, renderText } from './messages.js';
import { readableSize, SIZE_MAX } from './attachments-pure.js';
import { pageCategory, isAttachedDocument } from './documents-pure.js';
import { downloadMarkdown } from './documents.js';
import { filterBanner, currentBlock, hiddenDrafts, statusClass, textKey, accounts, panelContents, filtersOf, usefulFilters, keptBeforeFilter, keptRenders, leftToReview } from './decks-pure.js';
import { tp } from './i18n-pure.js';
import { openOnesOf } from './decks-pure.js';
import { maxDocumentVersion } from './decks-pure.js';

/** the drawing of the deck screen: focus kept across a redraw, the draft banners, the top of the screen, the menu and its actions, the filters, and the rendering of the three zones. */
export function createDeckDraw({
  local, isPastRound, state, modeDoc, boardCols, laidOut, choice, brs, left, center, stack, actionsM, mSom, bModal, hostName, composition, docId, signalDoc, drawActions, drawReviewBar, reading, grid, visible, drawBack, updateHelp, drawLeft, drawCenter, drawMobile, paintCardPassages, drawRemarks, title, onTitle, words, thread, toggle, mToggle, colsBar, sizeBar, bDiff, isNatureReading, seg, aShow, segG, choose, openSheet, focusInput, bMenu, menu, read, canWrite, chooseFiles, detachAction, confirmArchiver, canFile, sectionDialog, openThread, togglePin, listAction, goNext, reclassify,
}) {
  function fingerprint() {
    return [local.threadState || '', isPastRound() ? 1 : 0, state.filtre, state.depuisRetour ? 1 : 0, modeDoc(), boardCols(), laidOut() ? 1 : 0, state.masquerDiff ? 1 : 0, [...state.saisieCarte].join('.'), choice().map((c) => c.cle).join(','), state.archives, state.doc && state.doc.archived_at ? 1 : 0, state.courant, state.garde, state.entete, state.cible, state.mode, state.fin, state.plusTard.size, state.menuBloc, [...state.remOuvertes].join('.'),
      (state.remarques || []).map((r) => `${r.id}${r.resolved_at ? 'r' : ''}`).join(','), state.remErreur ? 1 : 0, ...state.blocs.map((b) =>
      `${b.id}:${b.version}:${b.beside ? 1 : 0}:${b.status}:${b.previous_verdict ? b.previous_verdict.version : ''}:${b.archived ? 1 : 0}:${(b.remarks || []).length}:${state.notes.get(b.id) || ''}:${state.envoi.has(b.id) ? 1 : 0}:${brs.a(b.id) ? 1 : 0}:${openOnesOf(b).join('.')}`)].join('|');
  }

  // -- focus: each element a rendering recreates carries a key (`data-f`); the element that
  // had focus gets it back after rendering (it used to fall back onto the page).
  // `etat.focus`: the target wanted by an action.
  const renderedZones = [left, center, stack, actionsM, mSom, bModal];
  function focusKey() {
    const a = document.activeElement;
    if (!a || !renderedZones.some((z) => z.contains(a))) return null;
    const el = /** @type {HTMLElement|null} */ (a.closest('[data-f]'));
    if (!el) return null;
    const c = /** @type {HTMLElement|null} */ (el.closest('.trv-card'));
    const txt = (el.tagName === 'TEXTAREA' || el.tagName === 'INPUT') ? /** @type {HTMLTextAreaElement|HTMLInputElement} */ (el) : null;
    return {
      f: el.dataset.f,
      repli: c && c !== el ? c.dataset.f : (state.courant !== null ? `c${state.courant}` : null),
      selStart: txt && typeof txt.selectionStart === 'number' ? txt.selectionStart : null,
      selEnd: txt && typeof txt.selectionEnd === 'number' ? txt.selectionEnd : null,
    };
  }
  // Focus never scrolls by itself (Chrome centers the element): at most "nearest", and not
  // for a mouse action.
  function setFocus(target, scroll) {
    if (!target) return;
    const found = (f) => (f ? hostName.querySelector(`[data-f="${f}"]`) : null);
    let el = found(target.f);
    if (!el || el.disabled || el.offsetParent === null) el = found(target.repli);
    if (!el || el === document.activeElement) return;
    el.focus({ preventScroll: true });
    if (target.selStart !== null && target.selStart !== undefined && typeof el.setSelectionRange === 'function') {
      try { el.setSelectionRange(target.selStart, target.selEnd ?? target.selStart); } catch (e) {}
    }
    if (scroll && target.defiler !== false && el.scrollIntoView) el.scrollIntoView({ block: 'nearest' });
  }

  /** Flush any modified block or document textarea values into drafts before a DOM re-render. */
  function syncLiveDrafts() {
    for (const ta of hostName.querySelectorAll('textarea[data-bloc]')) {
      const bid = Number(ta.dataset.bloc);
      if (Number.isFinite(bid) && ta.value !== ta._lastVal) {
        ta._lastVal = ta.value;
        brs.garder(bid, ta.value);
      }
    }
    const compTa = composition.querySelector('textarea.trv-composition-text');
    if (compTa && compTa.value !== compTa._lastVal) {
      compTa._lastVal = compTa.value;
      if (state.cible != null) brs.garder(state.cible, compTa.value);
      else brs.garderDocument(docId, compTa.value);
    }
  }

  // The heavy bodies of a block (loaded image, rendered Markdown and its diagrams) pass from
  // one rendering to the next: recreated, the scroll put back on the shortened column capped
  // out, then the browser's anchoring restarted it ("it goes up, it goes down").
  const renders = keptRenders();
  const renderedText = (id, text, cssClass) => renders.prendre(textKey(id, cssClass, text),
    () => h('div', { class: cssClass }, renderText(text)));

  /**
   * The breadcrumb sign follows each decision and remark, without rereading the document.
   */
  function updateRest() {
    const n = leftToReview(state.doc, state.blocs);
    if (n === null || n === state.doc.to_review) return;
    state.doc = { ...state.doc, to_review: n };
    signalDoc();
  }

  // -- rendering
  function draw(force) {
    syncLiveDrafts();
    updateRest();
    drawActions();
    drawReviewBar();
    hostName.classList.toggle('lire', reading());
    hostName.classList.toggle(tp('te.sc_grid'), grid());
    hostName.classList.toggle('board-multi', !reading() && !grid() && state.mode === 'bureau' && boardCols() > 1);
    const v = visible();
    const list = v.cartes.map((b) => b.id);
    state.courant = currentBlock(list, state.courant, state.garde);
    const sig = fingerprint();
    drawBack();
    drawTop();
    updateHelp();
    const wanted = state.focus;
    state.focus = null;
    if (!force && sig === state.sig) { setFocus(wanted, true); return; }
    const before = focusKey();
    state.sig = sig;
    renders.rendre(() => { if (state.mode === 'bureau') { drawLeft(); drawCenter(v); } else drawMobile(v); });
    if (!reading()) paintCardPassages(state.mode === 'bureau' ? center : stack);
    drawRemarks();
    setFocus(wanted || before, !!wanted);
  }

  function drawTop() {
    const d = state.doc;
    if (!d) return;
    title.textContent = d.title;
    title.title = d.title;
    const vmax = maxDocumentVersion(state.blocs);
    onTitle.textContent = [`${words().Nom} #${d.id}${vmax > 1 ? ` · v${vmax}` : ''}`, thread && thread.subject, d.owner && authorName(d.owner)]
      .filter(Boolean).join(' · ');
    for (const x of [toggle, mToggle, colsBar]) x.hidden = true;
    const hasImages = (state.blocs || []).some((b) => b && b.type === 'attachment');
    sizeBar.hidden = laidOut() || !hasImages || state.mode !== 'bureau';
    bDiff.hidden = !(vmax > 1);
    bDiff.classList.toggle('on', !state.masquerDiff);
    if (isNatureReading()) { seg.hidden = true; return; }
    seg.hidden = false;
    const c = accounts(aShow(), choice());
    const sigSeg = `${state.filtre}|${JSON.stringify(filtersOf(choice()))}|${JSON.stringify(c)}`;
    if (seg.dataset.sig === sigSeg) return;
    seg.dataset.sig = sigSeg;
    clear(segG).append(...filters(c, () => {}));
  }

  /** The buttons of the "Show" selector (header on desktop, menu on phones). */
  function filters(c, before) {
    return usefulFilters(filtersOf(choice()), c, state.filtre).map(([key, lib]) => {
      const b = h('button', { class: `trv-filter${state.filtre === key ? ' on' : ''}`, type: 'button',
        'aria-pressed': String(state.filtre === key), dataset: { filtre: key }, title: tp('te.show_filter_tip', { lib: lib.toLowerCase() }) },
      h('span', { text: lib }), h('b', { class: 'trv-chip-n', text: String(c[key]) }));
      b.addEventListener('click', () => { before(); setFilter(key); });
      return b;
    });
  }

  /** The banner of the set filter: what it shows, or why nothing, and "Show all". */
  function banner(v) {
    const x = filterBanner(state.filtre, v.cartes.length, accounts(aShow(), choice()).tout, filtersOf(choice()));
    if (!x) return null;
    const b = h('button', { class: 'btn trv-bandeau-b', type: 'button', text: x.action });
    b.addEventListener('click', () => setFilter('tout'));
    return h('div', { class: `trv-banner${x.vide ? ' vide' : ''}`, role: 'status' }, h('span', { text: x.texte }), b);
  }

  /**
   * The banner of a draft waiting on a block the filter hides: "Go back to it" removes the
   * filter and opens that block with its input.
   */
  function draftBanner(v) {
    const x = hiddenDrafts(state.filtre, v.cartes.flatMap(panelContents).map((b) => b.id), state.blocs.map((b) => b.id), brs.blocs());
    if (!x) return null;
    const b = h('button', { class: 'btn trv-bandeau-b', type: 'button', text: x.action, dataset: { f: 'revenir' },
      'aria-label': tp('te.back_block_aria', { id: x.id }) });
    b.addEventListener('click', () => returnValue(x.id));
    return h('div', { class: 'trv-banner trv-banner-br', role: 'status' }, h('span', { text: x.texte }), b);
  }

  function returnValue(id) {
    state.depuisRetour = false;
    state.filtre = 'tout';
    state.fin = false;
    choose(id, true);
    if (state.mode === 'mobile') openSheet(true); else focusInput();
  }

  function drawMenu() {
    bMenu.setAttribute('aria-expanded', String(state.menu));
    menu.hidden = !state.menu;
    if (!state.menu) return;
    const arch = h('button', { class: `chip trv-arch${state.archives ? ' on' : ''}`, type: 'button', 'aria-pressed': String(state.archives),
      text: state.archives ? tp('te.hide_archived') : tp('te.show_archived') });
    arch.addEventListener('click', () => { state.archives = !state.archives; state.menu = false; drawMenu(); read(); });
    const dl = reading() ? h('button', { class: 'chip trv-arch', type: 'button', text: tp('de.download_md'),
      title: tp('te.save_text_of', { du: words().du }) }) : null;
    if (dl) dl.addEventListener('click', () => {
      state.menu = false;
      drawMenu();
      const content = state.blocs.filter((b) => b.type !== 'attachment').map((b) => b.content || '').join('\n\n');
      downloadMarkdown({ content: content, title: state.doc && state.doc.title, id: docId });
    });
    const mFilters = state.mode === 'mobile' && !reading() ? h('div', { class: 'trv-menu-filters' },
      h('span', { class: 'trv-seg-l', text: tp('te.show') }),
      h('div', { class: 'trv-seg-g', role: 'group', 'aria-label': tp('te.show_blocks_aria') },
        filters(accounts(aShow(), choice()), () => { state.menu = false; drawMenu(); }))) : null;
    // add a file to the document (on phones, the only access)
    const addition = canWrite() ? h('button', { class: 'chip trv-arch trv-ajout-m', type: 'button', text: tp('te.add_file_dots'),
      title: tp('te.add_file_tip', { au: words().au, max: readableSize(SIZE_MAX) }) }) : null;
    if (addition) addition.addEventListener('click', () => { state.menu = false; drawMenu(); chooseFiles(); });
    // "Archive" becomes "Archive for everyone…", confirmed on the origin thread;
    // on an attached thread, replace it with "Detach from this thread".
    const attached = isAttachedDocument(state.doc);
    const archiver = attached
      ? h('button', { class: 'chip trv-arch', type: 'button', text: tp('docs.detach_from_thread'),
        title: tp('docs.detach_tip') })
      : (canWrite() ? h('button', { class: 'chip trv-arch', type: 'button', text: tp('dt.archive_all_dots'),
        title: tp('te.arch_all_tip', { le: words().Le }) }) : null);
    if (archiver) archiver.addEventListener('click', () => (attached ? detachAction(null) : confirmArchiver()));
    // add a section, where one is
    const section = canFile() ? h('button', { class: 'chip trv-arch', type: 'button', text: tp('te.add_section_dots'),
      title: tp('te.add_section_tip') }) : null;
    if (section) section.addEventListener('click', () => { state.menu = false; drawMenu(); sectionDialog(); });
    clear(menu).append(...[...menuActions(), mFilters, dl, section, addition, archiver, arch].filter(Boolean));
  }

  /**
   * the list actions in the ⋯ menu: those the phone bar does not show, Mark "new" again, Put
   * back in my list, It is a note / It is for me.
   */
  function menuActions() {
    const d = state.doc;
    if (!d || d.archived_at) return [];
    const cat = pageCategory(d);
    const filed = !!(state.humain && state.humain.state === 'filed');
    const tel = state.mode === 'mobile';
    const item = (text, help, run) => {
      const b = h('button', { class: 'chip trv-arch trv-liste-m', type: 'button', text: text, title: help });
      b.addEventListener('click', () => { state.menu = false; drawMenu(); run(); });
      return b;
    };
    const out = [];
    if (openThread()) {
      const ep = !!d.pinned_at;
      const bEp = item(ep ? tp('te.pinned_unpin') : tp('te.pin_in_thread'),
        ep ? tp('te.pin_on_touch_tip')
          : tp('de.pin_off_tip'),
        togglePin);
      bEp.classList.toggle('on', ep);
      bEp.setAttribute('aria-pressed', String(ep));
      out.push(bEp);
    }
    if (!filed) {
      out.push(item(tp('te.file_no_reply'), tp('te.file_no_reply_tip'), () => listAction('file')));
    }
    if (tel && cat === 'pour_toi' && !filed && state.suivant) {
      out.push(item(tp('te.next_btn'), tp('te.next_tip', { titre: state.suivant.title }), goNext));
    }
    if (filed) out.push(item(tp('dt.put_back'), tp('te.put_back_tip'), () => listAction('unfile')));
    if (cat !== 'trancher') {
      if (!filed && (!state.humain || state.humain.state !== 'new')) {
        out.push(item(tp('te.mark_new_quoted'), tp('te.mark_new_tip'), () => listAction('new')));
      }
      // a not-filed note already has "It's for me" in the bar
      if (cat !== 'note') out.push(item(tp('te.is_agent_note'), tp('te.is_agent_note_tip'), () => reclassify('agents')));
      else if (filed) out.push(item(tp('dt.is_for_me'), tp('te.for_me_tip'), () => reclassify('human')));
    }
    return out;
  }

  /**
   * Changing filter loses neither the chosen block nor its draft: the block comes back as
   * soon as a filter shows it; hidden, it stays on the right.
   */
  function setFilter(key) {
    state.garde = keptBeforeFilter(state.courant, state.garde);
    state.filtre = key;
    state.fin = false;
    state.courant = state.garde;
    draw();
  }

  function pill(status) {
    return h('span', { class: `trv-sd st-${status === 'none' ? 'none' : statusClass(status)}`, 'aria-hidden': 'true' });
  }

  return { syncLiveDrafts, renders, renderedText, draw, banner, draftBanner, drawMenu, pill };
}
