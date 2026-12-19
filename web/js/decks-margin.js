/*
 * Odea v2 — the user's interface, decks-margin.js: in a document to read, the commented
 * passages highlighted in the text and the remark cards of the margin, moved out of
 * decks-screen.js as they were. `mountMargin` receives the state and the elements of the
 * screen; pure rules stay in decks-pure.js.
 */

import { tp } from './i18n-pure.js';
import { api, clear, errorBox, h } from './core.js';
import { renderText } from './messages.js';
import { archivedDocumentMessage } from './documents-pure.js';
import {
  remarkPath, remarkBody, messagesLabel, placeMargin, remarkList, replaceBlock, mergeBlockRemark,
  locate, squeeze, situate, segmentsText, headerBody, isSection, versionsPath, compare,
  splitYellow, withdrawalLabel, carry, referenceVersion,
} from './decks-pure.js';
import { createMarginCards } from './decks-margin-cards.js';

const TEXT_BLOCKS = 'p, li, td, th, h1, h2, h3, h4, h5, h6, pre, blockquote, dt, dd, tr, div, figcaption, summary';
const OUTSIDE_TEXT = 'svg, style, script, button, .trv-rpr, .trv-withdrawal';

export function mountMargin({ etat: state, tid, docId, hote: hostName, centre: center, colTexte: textCol, lu: wasRead, margeTete: headMargin, margeCartes: cardsMargin, ic, abreger: abbreviate, nomCourt: shortName, bloc: block, lecture: reading, mots: words, peutEcrire: canWrite, visibles: visible, zoneLecture: readingZone, lire: read, dessiner: draw, dessinerRemarques: drawRemarks, dialogueAgent: agentDialog, dialogueHistorique: historyDialog, fermerSaisie: closeInput, ouvrirVue: openView }) {
  // -- commenting along the text
  /**
   * The rendered text of a block body: its text nodes (outside diagrams, buttons and
   * markers) and their place in the text (decks-pure).
   */
  function textModel(body) {
    const nodeList = [];
    const segs = [];
    let parent = null;
    const w = document.createTreeWalker(body, NodeFilter.SHOW_TEXT, {
      acceptNode: (n) => (n.parentElement && n.parentElement.closest(OUTSIDE_TEXT) ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT),
    });
    for (let n = w.nextNode(); n; n = w.nextNode()) {
      const tn = /** @type {Text} */ (n), b = tn.parentElement.closest(TEXT_BLOCKS);
      segs.push({ t: tn.data, saut: b !== parent });
      parent = b;
      nodeList.push(tn);
    }
    return { ...segmentsText(segs), noeuds: nodeList };
  }
  // the space between two block elements (rows of a table, of a list) is not highlighted
  const betweenBlocks = (n, attachment) => !/\S/.test(attachment) && (/\n/.test(attachment) || /^(TABLE|THEAD|TBODY|TR|UL|OL|DL)$/.test(n.parentNode.nodeName));

  /**
   * Wraps [debut, fin) of the text in `<mark>`s (one per touched node). Passages are placed
   * from last to first: a cut node keeps its beginning, earlier places stay right.
   */
  function wrap(m, start, end, run) {
    const marks = [];
    if (!(end > start)) return marks;
    for (let i = m.noeuds.length - 1; i >= 0; i--) {
      const d = m.debuts[i];
      if (d >= end) continue;
      const n = m.noeuds[i];
      const L = n.data.length;
      if (d + L <= start) break;
      const a = Math.max(start, d) - d;
      const b = Math.min(end, d + L) - d;
      if (b <= a || !n.parentNode || betweenBlocks(n, n.data.slice(a, b))) continue;
      let x = n;
      if (b < L) x.splitText(b);
      if (a > 0) x = x.splitText(a);
      const mk = run();
      x.parentNode.insertBefore(mk, x);
      mk.appendChild(x);
      marks.unshift(mk);
    }
    return marks;
  }

  /** Places `el` at position `pos` of the text: after character pos - 1. */
  function insert(m, pos, el) {
    for (let i = m.noeuds.length - 1; i >= 0; i--) {
      const n = m.noeuds[i];
      if (m.debuts[i] >= pos || !n.parentNode || betweenBlocks(n, n.data)) continue;
      const o = Math.min(pos - m.debuts[i], n.data.length);
      if (o < n.data.length) n.splitText(o);
      n.parentNode.insertBefore(el, n.nextSibling);
      return;
    }
    const first = m.noeuds.find((n) => n.parentNode && !betweenBlocks(n, n.data));
    if (first) first.parentNode.insertBefore(el, first);
  }

  /** The marker of a commented passage, on phones: a bubble and the number of messages. */
  function marker(f) {
    const edit = f.etat === 'modified' || f.etat === 'modifie';
    return h('button', { class: `trv-rpr${edit ? ' edit' : ''}`, type: 'button', dataset: { p: f.cle },
      'aria-label': `${tp(edit ? 'trv.passage_mod' : 'tm.on_passage')} : ${messagesLabel(f.remarques.length)}` },
    ic(edit ? 'crayon' : 'bulle'), String(f.remarques.length));
  }

  // the place of each card: its first highlight, its marker, or the mark of a modified
  // passage
  const positioned = new Map();
  /**
   * Highlights the commented passages of the page (and the selection being commented); a
   * modified passage is not highlighted, an empty mark says where it stood. The rendered
   * text is kept from one rendering to the next: what was placed there is removed first.
   */
  function paintPassages(zone) {
    positioned.clear();
    const tel = state.mode === 'mobile';
    for (const el of zone.querySelectorAll('.trv-bl[data-bloc]')) {
      const body = el.querySelector(':scope > .trv-text > .doc-body, :scope > .trv-section-c > .trv-sect-tx > .doc-body');
      if (!body) continue;
      for (const x of body.querySelectorAll('.trv-rpr, .trv-here, .trv-withdrawal')) x.remove();
      const old = body.querySelectorAll('mark.trv-pas, mark.trv-mod');
      if (old.length) {
        for (const mk of old) mk.replaceWith(...mk.childNodes);
        body.normalize();
      }
      const id = Number(el.dataset.bloc);
      const threads = state.fils.filter((f) => f.bloc === id && f.genre === 'passage');
      const freshOne = state.neuve && state.neuve.bloc === id ? state.neuve : null;
      const b = block(id);
      for (const f of threads) f.modif = null;
      if (!threads.length && !freshOne && !aCompare(b)) continue;
      const m = textModel(body);
      const tight = squeeze(m.texte);
      const ops = /** @type {Array<{ k: number, el?: Element, cle?: string, debut?: number, fin?: number, passage?: boolean, mod?: boolean }>} */ ([]);
      // what the current version changed (null while history is not read)
      const mod = blockChanges(b, m);
      for (const f of threads) {
        if (mod && (f.etat === 'modified' || f.etat === 'modifie') && !f.resolue) f.modif = modifiedPassage(b, f, m, mod);
        const pos = (f.etat !== 'modified' && f.etat !== 'modifie') ? situate(m.texte, f.ancre, tight) : (f.modif && f.modif.debut !== null ? f.modif : null);
        f.trouve = !!pos;
        if (f.resolue) {
          // resolved: neither highlight nor marker; on desktop, its folded line stays facing
          f.pos = null;
          const k = pos ? pos.debut : locate(m.texte, f.ancre, tight);
          if (!tel) ops.push({ k: k === null ? 0 : k, cle: f.cle, el: h('span', { class: 'trv-here', dataset: { p: f.cle }, 'aria-hidden': 'true' }) });
          continue;
        }
        if (pos) {
          f.pos = pos.debut;
          ops.push({ k: pos.debut, debut: pos.debut, fin: pos.fin, cle: f.cle, passage: true });
          if (tel) ops.push({ k: pos.fin, el: marker(f), cle: f.cle });
        } else {
          f.pos = locate(m.texte, f.ancre, tight);
          ops.push({ k: f.pos === null ? 0 : f.pos, cle: f.cle,
            el: tel ? marker(f) : h('span', { class: 'trv-here', dataset: { p: f.cle }, 'aria-hidden': 'true' }) });
        }
      }
      if (freshOne) {
        // the text changed (V2) while writing: the selection is found again by its quote,
        // not its place
        const here = freshOne.texteBloc === m.texte ? null : situate(m.texte, freshOne.ancre, tight);
        if (here) { freshOne.debut = here.debut; freshOne.fin = here.fin; }
        freshOne.texteBloc = m.texte;
        // a passage like the others against the yellow, which no longer erases it
        ops.push({ k: freshOne.debut, debut: freshOne.debut, fin: freshOne.fin, cle: 'neuve', passage: true });
      }
      if (mod) setChanges(ops, mod.cmp);
      // from last to first; at the same place, the highlight before the mark
      ops.sort((a, b) => (b.k - a.k) || ((a.el ? 1 : 0) - (b.el ? 1 : 0)));
      let limit = Infinity;
      for (const o of ops) {
        if (o.el) {
          insert(m, o.k, o.el);
          if (o.cle && !positioned.has(o.cle)) positioned.set(o.cle, o.el);
          continue;
        }
        const marks = wrap(m, o.debut, Math.min(o.fin, limit), () => h('mark', {
          class: `${o.cle ? 'trv-pas' : ''}${o.mod ? ' trv-mod' : ''}${o.cle === 'neuve' ? ' neuve' : ''}${o.cle && o.cle === state.passage ? ' actif' : ''}`.trim(),
          dataset: o.cle ? { p: o.cle } : {} }));
        limit = Math.min(limit, o.debut);
        if (marks.length && o.cle) positioned.set(o.cle, marks[0]);
      }
    }
  }

  // -- what a new version changed. The history of a block (the versions route) is read once
  // per current version; the old text is rendered off page, like the current one, to compare
  // what is read.
  const histories = new Map();
  const oldOnes = new Map();
  let reread = 0;
  /** A text block with more than one version and possibly something to compare. */
  function aCompare(b) {
    return !state.masquerDiff && !!b && b.type !== 'attachment' && !b.archived && b.version > 1 && referenceVersion(b, state.remarques) !== null;
  }
  function versionsOf(b) {
    const x = histories.get(b.id);
    if (x && x.version === b.version) return x.versions;
    const y = { version: b.version, versions: null };
    histories.set(b.id, y);
    api('GET', versionsPath(tid, b.id)).then((r) => { y.versions = (r && (r.versions || r.items)) || []; }, () => { y.versions = []; })
      .then(() => {
        if (state.demonte || histories.get(b.id) !== y || !y.versions.length || reread) return;
        reread = requestAnimationFrame(() => {
          reread = 0;
          if (state.demonte || !reading()) return;
          paintPassages(readingZone());
          if (state.mode === 'bureau') { drawMargin(); place(); } else { state.sigRem = ''; drawRemarks(); }
        });
      });
    return null;
  }
  /** The rendered text of version `v` of the block, {texte, sauts}; null if history lacks it. */
  function oldText(b, v, versions) {
    const key = `${b.id}|${v}`;
    if (oldOnes.has(key)) return oldOnes.get(key);
    const x = versions.find((y) => y.version === v);
    const raw = x && typeof x.content === 'string'
      ? (isSection(b) ? headerBody({ type: b.type, content: x.content }) : x.content)
      : null;
    const rendered = raw !== null ? textModel(h('div', { class: 'msg-body doc-body' }, renderText(raw))) : null;
    const t = rendered ? { texte: rendered.texte, sauts: rendered.sauts } : null;
    oldOnes.set(key, t);
    return t;
  }
  /** The comparison of the block with its reference version (decks-pure); null if there is
     nothing, or not yet. */
  function blockChanges(b, m) {
    if (!aCompare(b)) return null;
    const versions = versionsOf(b);
    if (!versions) return null;
    let ref = referenceVersion(b, state.remarques);
    if (ref === 'precedente') ref = referenceVersion(b, state.remarques, versions);
    const previousOne = ref === null ? null : oldText(b, ref, versions);
    return previousOne ? { ref, versions, cmp: compare(previousOne, m) } : null;
  }
  /**
   * A commented passage the current version changed: where it stands now (`debut`, `fin`,
   * null if it disappeared) and what it was (`avant`, the changed sentences located in
   * `barres`).
   */
  function modifiedPassage(b, f, m, mod) {
    const anchorRef = Number.isInteger(f.version) ? oldText(b, f.version, mod.versions) : null;
    const paAt = anchorRef && situate(anchorRef.texte, f.ancre);
    if (!paAt) return null;
    const cmp = f.version === mod.ref ? mod.cmp : compare(anchorRef, m);
    const p = carry(cmp, paAt.debut, paAt.fin);
    if (!p) return null;
    const bars = p.avant.map((k) => [Math.max(cmp.A[k].debut, paAt.debut) - paAt.debut, Math.min(cmp.A[k].fin, paAt.fin) - paAt.debut]);
    return { debut: p.debut, fin: p.debut === null ? null : p.fin, v: b.version, depuis: f.version, avant: anchorRef.texte.slice(paAt.debut, paAt.fin), barres: bars };
  }
  /**
   * The yellow in the text: added or changed sentences (they cut a passage's highlight and
   * keep its key), the pills of removed sentences.
   */
  function setChanges(ops, cmp) {
    const step = ops.filter((o) => o.passage);
    const { jaunes: yellows, morceaux: chunkList } = splitYellow(step, cmp.marques);
    for (const x of yellows) ops.push({ k: x.debut, debut: x.debut, fin: x.fin, cle: x.cle, mod: true });
    // the highlight of a passage, deprived of its yellow sentences
    step.forEach((o, i) => ops.splice(ops.indexOf(o), 1, ...chunkList[i].map(([d, f]) => ({ ...o, k: d, debut: d, fin: f }))));
    for (const r of cmp.retraits) {
      ops.push({ k: r.pos, cle: null, el: h('span', { class: 'trv-withdrawal', title: r.textes.join(' '), text: withdrawalLabel(r.n) }) });
    }
  }

  /** The element facing which a card stands: its passage, else its block; nothing for a
     global remark. */
  function threadElement(f) {
    if (!f || f.genre === 'global') return null;
    return positioned.get(f.cle) || readingZone().querySelector(`.trv-bl[data-bloc="${f.bloc}"]`);
  }
  /** Cards in text order, remarks on the whole document first. */
  function order(threads) {
    const others = threads.filter((f) => f.genre !== 'global').map((f, i) => ({ f, i, el: threadElement(f) }));
    others.sort((a, b) => {
      if (a.el && b.el && a.el !== b.el) return (a.el.compareDocumentPosition(b.el) & Node.DOCUMENT_POSITION_FOLLOWING) ? -1 : 1;
      if (!a.el !== !b.el) return a.el ? -1 : 1;
      return a.i - b.i;
    });
    return [...threads.filter((f) => f.genre === 'global'), ...others.map((x) => x.f)];
  }

  function showRefusal(err, e) {
    const light = archivedDocumentMessage(e, words());
    clear(err).appendChild(light ? h('div', { class: 'error-line', role: 'alert', text: light }) : errorBox(e));
    if (light) read();
  }

  /**
   * A remark leaves: on the block (with the targeted passage) or on the whole document. In
   * silent mode (`silent: true`), it is recorded without waking the agent at each note;
   * the "Send my feedback to the thread" button sends the single summary.
   */
  async function sendRemark(blockId, anchor, text, opts = null) {
    const body = remarkBody(text, anchor, { silent: true, ...(opts || {}) });
    const r = await api('POST', remarkPath(tid, docId, blockId), body);
    if (state.demonte || !r || !r.remark) return r;
    const x = blockId ? block(blockId) : null;
    const updated = mergeBlockRemark(x, r.block || null, r.remark);
    if (updated) state.blocs = replaceBlock(state.blocs, updated);
    state.remarques = [...(state.remarques || []), remarkList(r.remark)];
    state.passeNotes = (state.passeNotes || 0) + 1;
    return r;
  }

  function redrawCards() {
    if (state.mode === 'bureau') { drawMargin(); place(); } else { state.sigRem = ''; drawRemarks(); }
  }

  const { threadCard, freshCard } = createMarginCards({
    state, tid, hostName, cardsMargin, ic, abbreviate, shortName, block, words,
    canWrite, visible, draw, drawMargin, place, redrawCards, showRefusal, sendRemark,
    historyDialog, agentDialog, closeInput, openView, choosePassage,
  });

  /** The desktop margin: its header, its cards (placed by placer). */
  function drawMargin() {
    const n = (state.remarques || []).length;
    const a = document.activeElement, taEl = a && a.tagName === 'TEXTAREA' && cardsMargin.contains(a) ? /** @type {HTMLTextAreaElement} */ (a) : null;
    const pEl = taEl ? /** @type {HTMLElement|null} */ (taEl.closest('[data-p]')) : null, guard = pEl ? pEl.dataset.p : null;
    // the reply in progress, recreated, keeps its cursor and selection
    const cursor = guard && taEl ? /** @type {[number, number, 'forward'|'backward'|'none', number]} */ ([taEl.selectionStart, taEl.selectionEnd, taEl.selectionDirection, taEl.scrollTop]) : null;
    clear(headMargin).append(h('span', { class: 'trv-kicker' }, tp('docs.remarks_title'), h('span', { class: 'trv-mg-n', text: ` · ${n}` })),
      h('span', { class: 'faint', text: tp('tm.beside_passage') }));
    const cards = order(state.fils).map((f) => threadCard(f, false));
    if (state.neuve) cards.push(freshCard());
    clear(cardsMargin).append(...cards);
    if (state.remErreur && !n) cardsMargin.append(errorBox(state.remErreur));
    else if (!cards.length) {
      cardsMargin.append(h('p', { class: 'faint trv-mg-empty', text: canWrite()
        ? tp('tm.empty_write', { le: words().le })
        : tp('tm.empty_ro', { ce: words().ce }) }));
    }
    if (guard) {
      const c = [...cardsMargin.querySelectorAll('[data-p]')].find((x) => /** @type {HTMLElement} */ (x).dataset.p === guard);
      const ta = c && c.querySelector('textarea');
      if (ta) {
        ta.focus({ preventScroll: true });
        if (ta !== taEl && cursor) { ta.setSelectionRange(cursor[0], cursor[1], cursor[2]); ta.scrollTop = cursor[3]; }
      }
    }
  }

  /**
   * the card of the sent remark in view. The margin shares the page scroll: a remark on the
   * whole document is placed at the top of the margin, one on a block facing it; reading
   * further down does not see them (the user said they could not see the message they sent
   * because it ended up at the very top). The scroll follows the card, which lights up like
   * a chosen passage; already visible, it does not move.
   */
  function viewRemarkSent(rem) {
    if (state.demonte || state.mode !== 'bureau' || !reading()) return;
    const key = rem.block == null ? `g${rem.id}`
      : rem.anchor ? `p${rem.block}|${squeeze(rem.anchor.quote).t}` : `b${rem.id}`;
    const card = [...cardsMargin.children].find((x) => x.dataset.p === key);
    if (!card) return;
    choosePassage(key);
    const seen = center.getBoundingClientRect();
    const r = card.getBoundingClientRect();
    if (r.top >= seen.top && r.bottom <= seen.bottom) return;
    center.scrollTo({ top: Math.max(0, center.scrollTop + r.top - seen.top - 8),
      behavior: 'smooth' });
  }

  let placement = 0;
  function schedulePlacement() { if (!placement) placement = requestAnimationFrame(() => { placement = 0; place(); }); }
  /** Each card facing its passage, the chosen one exactly, without overlap
     (decks-pure.placeMargin). */
  function place() {
    if (state.demonte || !reading() || state.mode !== 'bureau' || !cardsMargin.isConnected) return;
    const base = cardsMargin.getBoundingClientRect().top;
    const els = [...cardsMargin.children].filter((x) => x.classList.contains('trv-pc'));
    for (const b of cardsMargin.querySelectorAll('.trv-pc-b')) b.classList.toggle('coupe', b.scrollHeight > b.clientHeight + 1);
    const byKey = new Map(state.fils.map((f) => [f.cle, f]));
    const isActive = state.neuve ? 'neuve' : state.passage;
    const items = els.map((el) => {
      const key = el.dataset.p;
      const f = byKey.get(key);
      const glob = !!f && f.genre === 'global';
      const a = key === 'neuve' ? positioned.get('neuve') : (glob ? null : threadElement(f));
      return { y: a && a.isConnected ? a.getBoundingClientRect().top - base - 7 : 0, h: el.offsetHeight, glob, actif: key === isActive };
    });
    // the card being written (new remark or reply) keeps its place
    const tops = placeMargin(items, 12, 10, !!state.neuve || (!!state.reponse && state.reponse === state.passage));
    let bottom = 0;
    els.forEach((el, i) => { el.style.top = `${Math.round(tops[i])}px`; bottom = Math.max(bottom, tops[i] + items[i].h); });
    cardsMargin.style.minHeight = `${Math.ceil(bottom + 16)}px`;
  }
  const followSize = typeof ResizeObserver === 'function' ? new ResizeObserver(() => schedulePlacement()) : null;
  if (followSize) { followSize.observe(textCol); followSize.observe(cardsMargin); }

  /** The passage and its card light up together; choosing a card aligns it with its passage. */
  function withKey(root, sel, key) { return [...root.querySelectorAll(sel)].filter((x) => x.dataset.p === key); }
  function lightPassage(key, on) { for (const x of withKey(wasRead, '[data-p]', key)) x.classList.toggle('on', on); }
  function choosePassage(key) {
    if (state.passage === key) return;
    state.passage = key;
    for (const x of wasRead.querySelectorAll('[data-p]')) x.classList.toggle('actif', !!key && x.dataset.p === key);
    place();
  }

  function stopMargin() {
      cancelAnimationFrame(placement);
      if (followSize) followSize.disconnect();
  }

  return { modeleTexte: textModel, peindrePassages: paintPassages, ordonner: order, montrerRefus: showRefusal, envoyerRemarque: sendRemark, carteFil: threadCard, dessinerMarge: drawMargin, voirRemarqueEnvoyee: viewRemarkSent, placer: place, allumerPassage: lightPassage, choisirPassage: choosePassage, arreterMarge: stopMargin };
}
