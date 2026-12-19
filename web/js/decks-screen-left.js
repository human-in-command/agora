/*
 * Odea v2 — the user's interface, decks-screen-left.js:
 * the left column of the deck screen: the list of blocks and sections, the contents, the status marks, and the swipe on a row.
 *
 * Native ES module, no build tool; entry point and loading rules: decks-screen.js.
 */

import { clear, h } from './core.js';
import { summary, blockChoices, statusClass, depositMove, isHeader, isSection, isLiveSection, filterId, accountLabel, remarksLabel, blockSign } from './decks-pure.js';
import { tn, tp } from './i18n-pure.js';
import { proposalsLabel, openOnesOf } from './decks-pure.js';
import { ic, shortName } from './decks-screen-shared.js';

/** the left column of the deck screen: the list of blocks and sections, the contents, the status marks, and the swipe on a row. */
export function createDeckLeft({
  reading, visible, hostName, left, docId, words, state, brs, choose, grid, choice, pill, showBlock, canFile, file, doSignal,
}) {
  function drawLeft() {
    if (reading()) {
      const cards = visible().cartes;
      // a single block, the contents follow the titles of its text (drawTitles, after
      // the page)
      if (cards.length < 2) return;
      hostName.classList.remove('read-alone');
      left.hidden = false;
      // a title saying what this menu lists, names without numbers, the block being read lit
      // up (followReading); the blocks of a section under its title, foldable
      const som = h('nav', { class: 'trv-som', 'aria-labelledby': `trv-som-t${docId}` },
        h('div', { class: 'trv-som-k', id: `trv-som-t${docId}`, text: tp('te.in_ce', { ce: words().ce }) }));
      const item = (x) => {
        const n = (x.remarks || []).length;
        const l = h('button', { class: `trv-som-b${x.id === state.lu ? ' on' : ''}${x.archived ? ' archive' : ''}`, type: 'button',
          'aria-current': x.id === state.lu ? 'location' : null, title: `#${x.id} · ${shortName(x, true)}`, dataset: { f: `m${x.id}`, bloc: x.id } },
        h('span', { class: 'n', text: shortName(x, true) }),
        brs.a(x.id) ? draftMark() : null,
        n ? h('span', { class: 't', 'aria-label': remarksLabel(n), text: String(n) }) : null);
        l.addEventListener('click', () => choose(x.id, true));
        wireSwipe(l, x);
        return l;
      };
      for (const s of visible().sections) {
        som.appendChild(s.entete ? tocGroup(s, s.blocs.map(item), s.entete.id === state.lu, 'location')
          : h('div', { class: 'trv-som-gl' }, s.blocs.map(item)));
      }
      const scroll = left.scrollTop;
      // the action (File) is in the top bar, no longer in this column
      clear(left).append(som);
      left.scrollTop = scroll;
      return;
    }
    hostName.classList.remove('read-alone');
    // in grid, the summary goes at the head of thumbnails and the grid serves as contents
    if (grid()) { clear(left); return; }
    left.hidden = false;
    const ch = choice();
    const b = summary(state.blocs, ch);
    const bar = h('div', { class: 'trv-prog', role: 'img', 'aria-label': tn('trv.blocks_decided_of', b.tranches, { total: b.total }) },
      b.parts.map((p) => h('i', { class: p.classe, style: `width:${p.pct}%` })));
    // counters, not buttons: filtering goes through "Show"
    // "N commented" next to the choices, before "to see"
    const counters = h('div', { class: 'trv-cpt' }, [...ch.map((c) => c.cle), 'commente', 'to_review'].map((s) =>
      h('span', { class: `trv-pill st-${statusClass(s)}` }, pill(s),
        accountLabel(s, b.par[s === 'to_review' || s === 'commente' ? s : filterId(s)], ch))));
    // "In this document", the cards under their section title, each group foldable
    const som = h('nav', { class: 'trv-som', 'aria-labelledby': `trv-som-t${docId}` },
      h('div', { class: 'trv-som-k', id: `trv-som-t${docId}`, text: tp('te.in_ce', { ce: words().ce }) }));
    const item = (x) => {
      const l = h('button', { class: `trv-som-b${x.id === state.courant && state.entete === null ? ' on' : ''}${x.archived ? ' archive' : ''}`,
        type: 'button', 'aria-current': x.id === state.courant && state.entete === null ? 'true' : null, title: shortName(x),
        dataset: { f: `m${x.id}`, bloc: x.id } },
      isSection(x) ? ic('section') : pill(x.archived ? 'archive' : ((blockSign(x, blockChoices(x)) || {}).cle || x.status || 'none')),
      h('span', { class: 'n', text: `#${x.id} · ${shortName(x)}` }),
      brs.a(x.id) ? draftMark() : null,
      openOnesOf(x).length && !x.archived ? h('span', { class: 'trv-som-p', title: proposalsLabel(openOnesOf(x).length),
        'aria-label': proposalsLabel(openOnesOf(x).length) }) : null);
      l.addEventListener('click', () => (isHeader(x) ? showBlock(x.id) : choose(x.id, true)));
      wireSwipe(l, x);
      return l;
    };
    for (const s of visible().sections) {
      som.appendChild(s.entete ? tocGroup(s, s.blocs.map(item), state.entete === s.entete.id, 'true')
        : h('div', { class: 'trv-som-gl' }, s.blocs.map(item)));
    }
    const scroll = left.scrollTop;
    const vis = visible();
    const showToc = (vis.cartes || []).length >= 2 || (vis.sections || []).length >= 2;
    left.hidden = !showToc;
    hostName.classList.toggle('no-toc', !showToc);
    if (!showToc) { clear(left); return; }
    // Single progress counter lives in the bottom bar: keep only the clean outline here.
    clear(left).append(som);
    left.scrollTop = scroll;
  }

  /** The sign of a remark typed and not yet sent. */
  function draftMark() {
    return h('span', { class: 'trv-draft', title: tp('te.unsent_remark_tip'), text: tp('te.draft_low') });
  }

  /**
   * A contents group: the section title (it shows it), the chevron that folds its blocks,
   * then its blocks. The fold lives for the life of the screen, without redrawing.
   */
  function tocGroup(s, items, isActive, current) {
    const id = s.entete.id;
    const folded = state.replies.has(id);
    const n = s.blocs.filter((b) => !isHeader(b)).length;
    const list = h('div', { class: 'trv-som-gl', id: `trv-som-g${docId}-${id}`, hidden: folded });
    list.append(...items);
    const fold = h('button', { class: 'trv-som-fold', type: 'button', 'aria-expanded': String(!folded), 'aria-controls': list.id,
      'aria-label': tp(folded ? 'te.expand_sec' : 'te.collapse_sec', { titre: s.titre }), title: tp(folded ? 'te.expand' : 'tm.collapse') }, ic('pli'));
    const bTitle = h('button', { class: `trv-som-b trv-som-st${isActive ? ' on' : ''}${s.entete.archived ? ' archive' : ''}`, type: 'button',
      'aria-current': isActive ? current : null, title: s.titre, dataset: { f: `m${id}`, bloc: id } },
    h('span', { class: 'n', text: s.titre }), n ? h('span', { class: 't', 'aria-label': tn('docs.blocks', n), text: String(n) }) : null);
    bTitle.addEventListener('click', () => (reading() ? choose(id, true) : showBlock(id)));
    wireSwipe(bTitle, s.entete);
    const g = h('div', { class: `trv-som-g${folded ? ' replie' : ''}` },
      h('div', { class: 'trv-som-gt' }, items.length ? fold : h('span', { class: 'trv-som-fold', 'aria-hidden': 'true' }), bTitle), list);
    fold.addEventListener('click', () => {
      const r = !state.replies.has(id);
      if (r) state.replies.add(id); else state.replies.delete(id);
      list.hidden = r;
      g.classList.toggle('replie', r);
      fold.setAttribute('aria-expanded', String(!r));
      fold.setAttribute('aria-label', tp(r ? 'te.expand_sec' : 'te.collapse_sec', { titre: s.titre }));
      fold.title = tp(r ? 'te.expand' : 'tm.collapse');
    });
    return g;
  }

  /**
   * Drag a contents line onto another (desktop, v65 server): a block files after the target;
   * a section leaves with its blocks after the targeted section.
   */
  function wireSwipe(el, b) {
    if (!canFile() || b.archived || state.mode !== 'bureau') return;
    const what = { id: b.id, section: isLiveSection(b) };
    el.draggable = true;
    el.addEventListener('dragstart', (ev) => {
      state.glisse = what;
      if (ev.dataTransfer) { ev.dataTransfer.effectAllowed = 'move'; ev.dataTransfer.setData('text/plain', `#${b.id}`); }
      el.classList.add('swipe');
    });
    el.addEventListener('dragend', () => {
      state.glisse = null;
      el.classList.remove('swipe');
      for (const x of left.querySelectorAll('.cible')) x.classList.remove('cible');
    });
    el.addEventListener('dragover', (ev) => {
      if (!depositMove(state.glisse, what)) return;
      ev.preventDefault();
      if (ev.dataTransfer) ev.dataTransfer.dropEffect = 'move';
      el.classList.add('cible');
    });
    el.addEventListener('dragleave', () => el.classList.remove('cible'));
    el.addEventListener('drop', (ev) => {
      el.classList.remove('cible');
      const d = depositMove(state.glisse, what);
      if (!d) return;
      ev.preventDefault();
      const id = state.glisse.id;
      state.glisse = null;
      file(id, d.after, !!d.with_blocks).then((refusal) => { if (refusal) doSignal(refusal); });
    });
  }

  return { drawLeft };
}
