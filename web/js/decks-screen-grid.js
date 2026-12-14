/*
 * Agora v2 — decks-screen-grid.js: list/grid view switching, thumbnail preview cards,
 * desktop grid, and mobile grid rendering extracted from decks-screen.js.
 */

import { clear, h, when } from './core.js';
import { authorName, renderMermaid } from './messages.js';
import { icon, thumbnail } from './attachments.js';
import { rendered } from './attachments-pure.js';
import { tn, tp } from './i18n-pure.js';
import {
  summary, attachmentKey, accounts, isSection, filterId, summaryLabel, accountLabel,
  remarksLabel, blockSign, filteredView, fileOf, proposalsLabel, openOnesOf,
  textPreview, gridColumns, keepView, decideRestLabel,
} from './decks-pure.js';
import { STATUS_ICON, ic, localStorage, shortName } from './decks-screen-shared.js';

export function createDeckGrid({
  state, tid, center, stack, mToggle, mProg, mSom, mSec, filterM, actionsM,
  brs, renders, choice, words, isNatureReading, modeDoc, setCurrent, choose,
  draw, updateHelp, banner, draftBanner, header, pill, note, decision,
  propositionsMark, visible, aShow, openSheet,
}) {
  /**
   * Change view; `keep`: the person's choice (toggle, G), not opening a block in the list
   * from its thumbnail.
   */
  function setView(view, keep) {
    if (view === 'page') {
      state.modeForce = 'page';
    } else if (view === 'planche' || view === tp('te.sc_list')) {
      state.modeForce = 'planche';
      state.vue = tp('te.sc_list');
      if (keep) keepView(localStorage(), tp('te.sc_list'));
    } else if (view === tp('te.sc_grid') && !isNatureReading()) {
      state.modeForce = tp('te.sc_grid');
      state.vue = tp('te.sc_grid');
      if (keep) keepView(localStorage(), tp('te.sc_grid'));
    }
    if (modeDoc() === tp('te.sc_grid') && state.mode === 'mobile') state.filtre = 'tout';
    state.fin = false;
    updateHelp();
    draw(true);
    const id = state.courant;
    const el = id !== null ? (state.mode === 'mobile' ? stack : center).querySelector(`[data-bloc="${id}"]`) : null;
    if (el && el.scrollIntoView && state.mode === 'bureau') el.scrollIntoView({ block: 'nearest' });
  }

  /** Open a block in the list from its thumbnail (Enter, double click, tap). */
  function openInList(id) {
    setCurrent(id);
    setView(tp('te.sc_list'), false);
    choose(id, true);
  }

  /**
   * The summary at the head of the grid: decided / total, the bar, and what each choice
   * says.
   */
  function gridSummary() {
    const ch = choice();
    const b = summary(state.blocs, ch);
    const shares = [...ch.map((c) => accountLabel(c.cle, b.par[filterId(c.cle)], ch)), accountLabel('commente', b.par.commente, ch)];
    return h('div', { class: 'trv-g-summary' },
      h('b', { class: 'trv-g-summary-n' }, summaryLabel(b), h('small', { text: tp(b.total > 1 ? 'te.blocks_decided_many' : 'te.blocks_decided_one') })),
      h('div', { class: 'trv-prog', role: 'img', 'aria-label': tn('trv.blocks_decided_of', b.tranches, { total: b.total }) },
        b.parts.map((p) => h('i', { class: p.classe, style: `width:${p.pct}%` }))),
      h('span', { class: 'trv-g-summary-d' }, state.mode === 'mobile' ? null : `${shares.join(' · ')} · `,
        h('b', { text: accountLabel('to_review', b.par.to_review, ch) })),
      state.mode === 'mobile' ? mToggle : null);
  }

  /**
   * The face of a thumbnail: the image (m thumbnail), page 1 of a PDF, the start of a text;
   * its kind top left.
   */
  function thumbnailPreview(b) {
    const p = b.attachment || {};
    if (b.type !== 'attachment') {
      const a = textPreview(b);
      return h('div', { class: 'trv-v-ap md' }, h('span', { class: 'trv-v-genre', text: tp('te.kind_text') }),
        a.titre ? h('b', { text: a.titre }) : null, h('p', { text: a.extrait }));
    }
    return renders.prendre(`g${attachmentKey(b)}`, () => {
      const image = /^image\//.test(p.type || '') && !p.deleted;
      const pdf = p.type === 'application/pdf' && !p.deleted;
      // a video shows its server thumbnail and the play sign; a sound, its speaker; both
      // play with the block open
      const media = p.deleted ? null : rendered(fileOf(p));
      const video = media === 'video';
      const kind = p.deleted ? tp('docs.st_deleted') : image ? String(p.type).replace('image/', '').replace('jpeg', 'jpg') : pdf ? 'pdf'
        : video ? tp('te.kind_video') : media === 'audio' ? 'audio' : p.type === 'application/zip' ? 'zip' : tp('docs.file_noun');
      const ap = h('div', { class: `trv-v-ap ${image || pdf || video ? 'img' : 'file'}${video ? ' vid' : ''}` }, h('span', { class: 'trv-v-genre', text: kind }));
      if (image || pdf || video) {
        const img = h('img', { class: 'trv-v-img', alt: '', draggable: 'false' });
        ap.appendChild(img);
        if (video) ap.appendChild(h('span', { class: 'pfc-reading', 'aria-hidden': 'true' }, icon('lecture', '22')));
        thumbnail(tid, p.id, 'm', 1).then((u) => { img.src = u; ap.classList.add('pret'); }, () => {
          if (video) { img.remove(); return; }
          ap.classList.replace('img', 'file');
          img.remove();
          ap.appendChild(icon(pdf ? 'pdf' : 'fichier', '28'));
        });
      } else {
        ap.append(icon(kind === 'zip' ? 'archive' : kind === 'audio' ? 'audio' : 'fichier', '28'), h('span', { class: 'trv-v-name', text: p.name || 'fichier' }));
      }
      return ap;
    });
  }

  /**
   * A thumbnail: its status as a tag (choice color) and edge, discarded dimmed; the chosen
   * thumbnail carries the decision buttons of the list and the remark (desktop).
   */
  function blockThumbnail(b) {
    const ch = choice();
    const s = b.archived ? { cle: 'archive', libelle: tp('te.archived_cap') } : (blockSign(b, ch) || { cle: 'to_review', libelle: tp('trv.st_to_see') });
    const chosen = b.id === state.courant && state.entete === null;
    const n = (b.remarks || []).length;
    const np = openOnesOf(b).length;
    // a text carries its title at the head of the thumbnail; an attachment, its caption at
    // the foot
    const signs = [
      np && !b.archived ? h('span', { class: 'trv-v-prop', title: proposalsLabel(np), 'aria-label': proposalsLabel(np) }, ic('proposition'), String(np)) : null,
      n ? h('span', { class: 'trv-v-rq', 'aria-label': remarksLabel(n) }, ic('bulle'), String(n)) : null,
      brs.a(b.id) ? h('i', { class: 'trv-rq-br', title: tp('te.unsent_remark_tip') }) : null];
    const sig = h('span', { class: 'trv-v-s', text: `${authorName(b.author)} · ${when(b.modified_at || b.created_at)} · v${b.version}` });
    const art = h('article', { class: `trv-v st-${s.cle}${chosen ? ' foc' : ''}${b.status === 'discarded' && !b.archived ? ' ecarte' : ''}${b.archived ? ' archive' : ''}`,
      dataset: { bloc: b.id, f: `c${b.id}` }, tabindex: '-1', 'aria-label': `${tp('te.block_n', { id: b.id })}, ${s.libelle.toLowerCase()}` },
    h('div', { class: 'trv-v-frame' }, thumbnailPreview(b),
      h('span', { class: `trv-v-st st-${s.cle}` }, STATUS_ICON[s.cle] ? ic(STATUS_ICON[s.cle]) : pill(s.cle), h('span', { class: 'trv-v-st-l', text: s.libelle })),
      h('span', { class: 'trv-num trv-v-num', text: `#${b.id}` })),
    h('div', { class: 'trv-v-p' },
      b.type === 'attachment' ? [h('div', { class: 'trv-v-t' }, h('b', { text: shortName(b) }), signs), sig]
        : h('div', { class: 'trv-v-t' }, sig, signs),
      chosen && state.mode === 'bureau' ? [note(b), decision(b), np ? h('div', { class: 'trv-v-g' }, propositionsMark(b)) : null] : null));
    art.addEventListener('click', (ev) => {
      if (ev.target.closest('button, a')) return;
      if (state.mode === 'mobile') openInList(b.id); else choose(b.id, false);
    });
    art.addEventListener('dblclick', (ev) => {
      if (ev.target.closest('button, a') || state.mode !== 'bureau') return;
      openInList(b.id);
    });
    return art;
  }

  /**
   * The grid in `zone`: the summary, then sections as full-width intertitles and their
   * thumbnails.
   */
  function drawGrid(v, zone) {
    const scroll = zone.scrollTop;
    clear(zone);
    zone.appendChild(gridSummary());
    if (!state.blocs.length) {
      zone.appendChild(h('p', { class: 'faint trv-empty', text: tp('te.no_blocks_yet', { ce: words().Ce }) }));
      return;
    }
    for (const ban of [banner(v), draftBanner(v)]) if (ban) zone.appendChild(ban);
    const g = h('div', { class: 'trv-grid', style: `--cols:${gridColumns(state.mode)}` });
    for (const s of v.sections) {
      if (s.entete) g.appendChild(h('div', { class: 'trv-g-title' }, header(s.entete, s)));
      for (const b of s.blocs) g.appendChild(isSection(b) ? h('div', { class: 'trv-g-title' }, header(b)) : blockThumbnail(b));
    }
    zone.appendChild(g);
    zone.scrollTop = scroll;
    renderMermaid();
  }

  /** The thumbnail ids of each section, for the arrows. */
  const gridGroups = () => visible().sections.map((s) => s.blocs.filter((b) => !isSection(b)).map((b) => b.id));

  /** The columns the grid shows (fewer on a narrow desktop). */
  function viewsColumns() {
    const g = (state.mode === 'mobile' ? stack : center).querySelector('.trv-grid');
    const n = g ? getComputedStyle(g).gridTemplateColumns.split(' ').filter(Boolean).length : 0;
    return n || gridColumns(state.mode);
  }

  /**
   * The phone in grid: two columns, status as an icon; at the bottom, the discussion and
   * "Decide the N to see", which switches to cards.
   */
  function drawMobileGrid(v) {
    mProg.hidden = true;
    mSom.hidden = true;
    mSec.hidden = true;
    clear(mSec);
    const ban = [banner(v), draftBanner(v)].filter(Boolean);
    clear(filterM);
    filterM.hidden = true;
    stack.dataset.bloc = '';
    drawGrid({ ...v }, stack);
    if (ban.length) stack.insertBefore(h('div', { class: 'trv-g-ban' }, ban), stack.children[1] || null);
    const n = (state.remarques || []).length;
    const remainder = accounts(aShow(), choice()).to_review;
    const bDisc = h('button', { class: 'btn trv-m-disc', type: 'button', dataset: { f: 'o-disc' }, 'aria-label': `${tp('te.disc_of', { du: words().du })} : ${remarksLabel(n)}` },
      ic('bulle'), h('span', { text: n ? `${tp('te.discussion')} · ${n}` : tp('te.discussion') }));
    bDisc.addEventListener('click', () => { state.cible = null; state.sigCompo = ''; openSheet(true); });
    const bTr = h('button', { class: 'btn primary trv-m-decide', type: 'button', dataset: { f: 'o-trancher' } },
      h('span', { text: decideRestLabel(remainder) }));
    bTr.addEventListener('click', () => {
      state.filtre = remainder ? 'to_review' : 'tout';
      const first = filteredView(aShow(), state.filtre, choice()).cartes[0];
      state.garde = null;
      state.courant = first ? first.id : null;
      setView(tp('te.sc_list'), false);
    });
    clear(actionsM).append(h('div', { class: 'trv-g-footer' }, bDisc, bTr));
  }

  return { setView, openInList, drawGrid, gridGroups, viewsColumns, drawMobileGrid };
}
