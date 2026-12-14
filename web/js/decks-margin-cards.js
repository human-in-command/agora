/*
 * Agora v2 — decks-margin-cards.js: margin remark cards, version-change diff
 * strip, inline reply composer, resolve/reopen controls, and new-passage remark
 * composer extracted from decks-margin.js.
 */

import { tp } from './i18n-pure.js';
import { api, clear, h, sessionStyle, when } from './core.js';
import { authorName, renderText } from './messages.js';
import { initials } from './one-to-one-thread-pure.js';
import {
  toResolve, resolutionPath, quoteTooLong, messagesLabel, modifiedLabel, resolvedLabel,
  onBlockLabel, tooLongLabel, squeeze, modifiedInLabel,
} from './decks-pure.js';

/** The type of a human author in the identities of the new contract. */
const IDENTITY_HUMAN = 'human';

export function createMarginCards({
  state, tid, hostName, cardsMargin, ic, abbreviate, shortName, block, words,
  canWrite, visible, draw, drawMargin, place, redrawCards, showRefusal, sendRemark,
  historyDialog, agentDialog, closeInput, openView, choosePassage,
}) {
  const openBefores = new Set();

  /** The yellow band of a card: "Passage changed in vN", and the before on demand. */
  function editStrip(f) {
    const x = f.modif;
    const opened = openBefores.has(f.cle);
    const view = h('button', { class: 'trv-pc-link trv-mod-view', type: 'button', 'aria-expanded': opened ? 'true' : 'false',
      text: opened ? tp('tm.hide_before') : tp('tm.show_before') });
    view.addEventListener('click', (ev) => {
      ev.stopPropagation();
      if (opened) openBefores.delete(f.cle); else openBefores.add(f.cle);
      redrawCards();
    });
    let before = null;
    if (opened) {
      // the changed or removed sentences, struck through; the text that stayed the same, as
      // "…"
      const chunkList = [];
      let i = 0;
      for (const [d, z] of x.barres) {
        if (/\S/.test(x.avant.slice(i, d))) chunkList.push(' … ');
        chunkList.push(h('s', { text: x.avant.slice(d, z) }));
        i = z;
      }
      if (/\S/.test(x.avant.slice(i))) chunkList.push(' …');
      const versions = h('button', { class: 'trv-pc-link', type: 'button', text: tp('tm.see_versions') });
      versions.addEventListener('click', (ev) => { ev.stopPropagation(); historyDialog(f.bloc); });
      before = h('div', { class: 'trv-mod-before' }, h('b', { text: tp('tm.before_v', { v: x.depuis }) }), h('p', {}, ...chunkList), versions);
    }
    return h('div', { class: 'trv-mod-strip' },
      h('div', { class: 'trv-mod-tag' }, ic('crayon'), modifiedInLabel(x.v), h('span', { text: x.debut === null ? tp('tm.removed') : tp('tm.in_yellow') })),
      view, before);
  }

  function avatar(a) {
    const human = !!a && a.agent_type === IDENTITY_HUMAN;
    return h('span', { class: `trv-av${human ? ' humain' : ''}`, 'aria-hidden': 'true',
      style: !human && a && a.session_code ? sessionStyle(a.session_code, a.repo) : null, text: initials(authorName(a)) });
  }
  function remarkHead(r) {
    const human = !!r.author && r.author.agent_type === IDENTITY_HUMAN;
    return h('div', { class: 'trv-pc-h' }, avatar(r.author), h('b', { class: human ? 'humain' : null, text: authorName(r.author) }),
      h('span', { class: 'trv-pc-t', text: when(r.created_at) }));
  }
  const rBody = (r) => h('div', { class: 'msg-body trv-pc-b' }, renderText(r.body));

  /** "Reply…" under the chosen card: a remark on the same passage. */
  function answerZone(f) {
    if (state.reponse !== f.cle) {
      const b = h('button', { class: 'trv-pc-repb', type: 'button', text: tp('tm.reply_dots') });
      b.addEventListener('click', (ev) => {
        ev.stopPropagation();
        state.reponse = f.cle;
        state.passage = f.cle;
        drawMargin();
        place();
        const ta = cardsMargin.querySelector('.trv-pc.actif textarea');
        if (ta) ta.focus({ preventScroll: true });
      });
      return b;
    }
    const ta = h('textarea', { class: 'trv-pc-ta', rows: '2', placeholder: tp('tm.reply_ph'), 'aria-label': tp('tm.reply_aria') });
    ta.value = state.reponses.get(f.cle) || '';
    ta.addEventListener('input', () => { state.reponses.set(f.cle, ta.value); });
    const err = h('div', { class: 'cmp-stat', role: 'alert' });
    const no = h('button', { class: 'btn small', type: 'button', text: tp('common.cancel') });
    const ok = h('button', { class: 'btn small primary', type: 'button', text: tp('tm.reply_btn') });
    no.addEventListener('click', (ev) => { ev.stopPropagation(); state.reponse = null; drawMargin(); place(); });
    ok.addEventListener('click', async (ev) => {
      ev.stopPropagation();
      const text = ta.value.trim();
      if (!text) { ta.focus(); return; }
      ok.disabled = true;
      clear(err);
      try {
        await sendRemark(f.bloc, f.ancre, text);
        state.reponses.delete(f.cle);
        state.reponse = null;
        draw();
      } catch (e) {
        ok.disabled = false;
        showRefusal(err, e);
        place();
      }
    });
    ta.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); ok.click(); }
      if (ev.key === 'Escape') { ev.preventDefault(); no.click(); }
    });
    return h('div', { class: 'trv-pc-answer' }, ta,
      h('div', { class: 'trv-pc-footer' }, h('span', { class: 'faint' }, h('kbd', { text: 'Ctrl' }), ' ', h('kbd', { text: tp('tm.key_enter') })), no, ok), err);
  }

  /** "Resolved": the card is resolved (or reopened) remark by remark. */
  async function resolveThread(f, action, button) {
    const ids = toResolve(f.remarques, action);
    if (!ids.length) return;
    if (button) button.disabled = true;
    let refusal = null;
    for (const id of ids) {
      try {
        const rep = await api('POST', resolutionPath(tid, id, action));
        if (state.demonte) return;
        const rr = (rep && rep.remark) || {};
        const update = (x) => (x.id === id ? { ...x, resolved_at: rr.resolved_at || null, resolved_by: rr.resolved_by || null } : x);
        state.remarques = (state.remarques || []).map(update);
        state.blocs = state.blocs.map((b) => ((b.remarks || []).some((x) => x.id === id) ? { ...b, remarks: b.remarks.map(update) } : b));
      } catch (e) {
        refusal = e;
        break;
      }
    }
    state.deplies.delete(f.cle);
    if (action === 'resolve' && state.passage === f.cle) state.passage = null;
    draw();
    if (button) button.disabled = false;
    if (refusal) {
      const c = [...hostName.querySelectorAll('.trv-pc[data-p]')].find((x) => x.dataset.p === f.cle && x.offsetParent !== null);
      const err = c && c.querySelector(':scope > .cmp-stat');
      if (err) { showRefusal(err, refusal); place(); }
    }
  }
  function resolveButton(f, action) {
    const b = h('button', { class: 'trv-pc-link', type: 'button' }, ic(action === 'reopen' ? 'refaire' : 'ok'), action === 'reopen' ? tp('tm.reopen') : tp('tm.resolve'));
    b.addEventListener('click', (ev) => { ev.stopPropagation(); resolveThread(f, action, b); });
    return b;
  }

  /** The line of a resolved card: "Resolved by X · date", which unfolds to reread; "Reopen". */
  function resolvedLine(f) {
    const expanded = state.deplies.has(f.cle);
    const fold = h('button', { class: 'trv-pc-fold', type: 'button', 'aria-expanded': expanded ? 'true' : 'false',
      title: expanded ? tp('tm.collapse') : tp('tm.reread_remark') },
    ic('ok'), h('span', { class: 'l', text: resolvedLabel(f.resolue_par, f.resolue_le ? when(f.resolue_le) : '') }),
    !expanded && f.genre === 'passage' ? h('span', { class: 'c', text: `« ${abbreviate(f.ancre.quote, 80)} »` }) : null);
    fold.addEventListener('click', (ev) => {
      ev.stopPropagation();
      if (expanded) state.deplies.delete(f.cle); else state.deplies.add(f.cle);
      redrawCards();
    });
    return h('div', { class: 'trv-pc-res' }, fold, canWrite() ? resolveButton(f, 'reopen') : null);
  }

  /**
   * A card of the margin (or of the sheet, on phones): what it targets, the first remark,
   * the following ones as replies. Chosen on desktop: "Reply…" and "What the agent
   * receives".
   */
  function threadCard(f, tel) {
    if (f.resolue && !state.deplies.has(f.cle)) {
      return h('article', { class: 'trv-pc resolved', dataset: { p: f.cle }, 'aria-label': `${resolvedLabel(f.resolue_par, '')} : ${messagesLabel(f.remarques.length)}` },
        resolvedLine(f), h('div', { class: 'cmp-stat', role: 'alert' }));
    }
    const edit = f.genre === 'passage' && (f.etat === 'modified' || f.etat === 'modifie');
    const lost = f.genre === 'passage' && !edit && !f.trouve;
    // the passage found in the current version says what changed in a band, in place of the
    // rest
    const strip = edit && f.modif && !f.resolue ? editStrip(f) : null;
    const b = f.bloc != null ? block(f.bloc) : null;
    let tag = null;
    if (f.genre === 'global' || (f.genre === 'bloc' && visible().cartes.length < 2)) tag = h('div', { class: 'trv-pc-tag' }, ic('doc'), tp('tm.on_whole', { le: words().le }));
    else if (f.genre === 'bloc') tag = h('div', { class: 'trv-pc-tag' }, ic('bulle'), onBlockLabel(f.bloc, b ? shortName(b, true) : ''));
    else if (edit && !strip) tag = h('div', { class: 'trv-pc-tag edit' }, ic('crayon'), tp('trv.passage_mod'), h('span', { text: modifiedLabel(f.version) }));
    const quoted = f.genre === 'passage' && ((edit && !strip) || lost || tel || f.resolue)
      ? h('div', { class: 'trv-pc-quoted', text: `« ${abbreviate(f.ancre.quote, 240)} »` }) : null;
    const [r0, ...next] = f.remarques;
    let link = null;
    if (edit && b && !strip) {
      link = h('button', { class: 'trv-pc-link', type: 'button', text: tp('tm.see_versions') });
      link.addEventListener('click', (ev) => { ev.stopPropagation(); historyDialog(f.bloc); });
    }
    // "Resolve": only if the server tells the state of each remark (v67)
    const resolve = !f.resolue && f.resoluble && canWrite() ? resolveButton(f, 'resolve') : null;
    let act = null;
    if (!tel) {
      const agent = h('button', { class: 'trv-pc-link', type: 'button' }, ic('terminal'), tp('tm.agent_view'));
      agent.addEventListener('click', (ev) => { ev.stopPropagation(); agentDialog(f); });
      act = h('div', { class: 'trv-pc-act' }, f.genre === 'passage' && canWrite() && !f.resolue ? answerZone(f) : null,
        resolve, h('span', { class: 'trv-pc-sp' }), agent);
    } else if (resolve && (state.feuilleVue === f.cle || f.genre !== 'passage')) {
      act = h('div', { class: 'trv-pc-act tel' }, resolve);
    }
    const art = h('article', { class: `trv-pc${f.genre === 'global' ? ' glob' : ''}${edit ? (strip ? ' edit-v' : ' edit') : ''}${f.resolue ? ' resolved deplie' : ''}${!tel && f.cle === state.passage ? ' actif' : ''}`,
      dataset: { p: f.cle }, tabindex: tel ? null : '0',
      'aria-label': `${f.genre === 'passage' ? tp('tm.on_quote', { q: abbreviate(f.ancre.quote, 60) }) : tp('docs.remark_title')} : ${messagesLabel(f.remarques.length)}` },
    f.resolue ? resolvedLine(f) : null, tag, quoted, remarkHead(r0), rBody(r0),
    next.map((r) => h('div', { class: 'trv-pc-rep' }, remarkHead(r), rBody(r))), strip, link, act, h('div', { class: 'cmp-stat', role: 'alert' }));
    if (!tel) {
      art.addEventListener('keydown', (ev) => {
        if (ev.target !== art || (ev.key !== 'Enter' && ev.key !== ' ')) return;
        ev.preventDefault();
        choosePassage(f.cle);
      });
    } else if (state.feuilleVue === 'tout' && f.genre === 'passage') {
      art.classList.add('openable');
      art.addEventListener('click', () => openView(f.cle));
    }
    return art;
  }

  /** The input of a remark on the selected passage, facing it (desktop). */
  function freshCard() {
    const n = state.neuve;
    if (n.el) return n.el;
    const tooMany = quoteTooLong(n.ancre);
    const ta = h('textarea', { class: 'trv-pc-ta', rows: '3', placeholder: tp('tm.new_ph'), 'aria-label': tp('tm.new_aria') });
    ta.value = n.texte || '';
    ta.addEventListener('input', () => { n.texte = ta.value; });
    const err = h('div', { class: 'cmp-stat', role: 'alert' });
    const no = h('button', { class: 'btn small', type: 'button', text: tp('common.cancel') });
    no.addEventListener('click', () => closeInput());
    const ok = h('button', { class: 'btn small primary', type: 'button', text: tp('tm.comment_btn'), disabled: tooMany });
    ok.addEventListener('click', async () => {
      const text = ta.value.trim();
      if (!text || tooMany) { ta.focus(); return; }
      ok.disabled = true;
      clear(err);
      try {
        await sendRemark(n.bloc, n.ancre, text);
        if (state.neuve === n) state.neuve = null;
        state.passage = `p${n.bloc}|${squeeze(n.ancre.quote).t}`;
        draw();
      } catch (e) {
        ok.disabled = false;
        showRefusal(err, e);
        place();
      }
    });
    ta.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); ok.click(); }
      if (ev.key === 'Escape') { ev.preventDefault(); if (!ta.value.trim()) closeInput(); else ta.blur(); }
    });
    n.el = h('article', { class: 'trv-pc neuve', dataset: { p: 'neuve' } },
      h('div', { class: 'trv-pc-tag' }, ic('commenter'), tp('tm.on_passage')),
      h('div', { class: 'trv-pc-quoted', text: `« ${abbreviate(n.ancre.quote, 140)} »` }),
      ta,
      h('div', { class: 'trv-pc-footer' }, h('span', { class: `faint${tooMany ? ' trop' : ''}` },
        ...(tooMany ? [tooLongLabel()] : [h('kbd', { text: 'Ctrl' }), ' ', h('kbd', { text: tp('tm.key_enter') })])), no, ok),
      h('div', { class: 'trv-pc-note' }, ic('terminal'), tp('tm.quiet_note')), err);
    return n.el;
  }

  return { threadCard, freshCard };
}
