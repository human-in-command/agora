/*
 * Agora v2 — documents-remarks.js:
 * Document layer reading utilities: wide-block horizontal scroll affordance
 * (`setAffordanceScroll`), permanent deposit deletion confirmation (`suppression`),
 * Markdown download (`downloadMarkdown`), document remark composer (`composeRemark`),
 * and document remarks thread loader/refresher (`loadRemarks`, `refreshRemarks`).
 *
 * Native ES module, no build tool; leaf module re-exported by documents.js.
 */

import { $, $$, afterAction, api, clear, errorBox, h } from './core.js';
import { missedTick } from './core-pure.js';
import { forPicker, lengthWarning } from './composer.js';
import { deletable, deleteLabel, deletionPath, deletionQuestion, deletionRefusal } from './documents-pure.js';
import { markdownFileName } from './download-pure.js';
import { ptPost } from './for-you.js';
import { tn, tp } from './i18n-pure.js';
import { adjustScale, hiddenParam, messageEl, renderMermaid } from './messages.js';

/**
 * Sets (or replays) horizontal scroll fade affordances on wide blocks of `container`
 * (tables, Mermaid diagrams, formulas, code blocks).
 */
export function setAffordanceScroll(container) {
  if (!container) return;
  const targets = $$('.table-wrap, .mermaid-block, .math-block, pre', container)
    .filter((el) => el.tagName !== 'PRE' || !el.closest('.mermaid-block'));
  for (const el of targets) {
    if (!el.__defMaj) {
      let frame = el.parentElement;
      if (!frame || !frame.classList.contains('scroll-frame')) {
        frame = h('div', { class: 'scroll-frame' });
        el.replaceWith(frame);
        frame.appendChild(el);
      }
      const g = h('span', { class: 'scroll-fade g', 'aria-hidden': 'true' });
      const d = h('span', { class: 'scroll-fade d', 'aria-hidden': 'true' });
      frame.append(g, d);
      el.__defMaj = () => {
        const can = el.scrollWidth > el.clientWidth + 1;
        const startAt = el.scrollLeft <= 1;
        const aLaEnd = el.scrollLeft + el.clientWidth >= el.scrollWidth - 1;
        g.classList.toggle('show', can && !startAt);
        d.classList.toggle('show', can && !aLaEnd);
      };
      el.addEventListener('scroll', el.__defMaj, { passive: true });
    }
    if (el.closest('.doc-body')) adjustScale(el);
    el.__defMaj();
  }
}

/**
 * Delete a deposit (document or attachment): button + confirmation panel calling
 * `DELETE` and invoking `after()` on success.
 */
export function suppression(tid, l, after, { texte: text = false } = {}) {
  const error = h('div', { class: 'doc-del-err', role: 'alert' });
  const yes = h('button', { class: 'btn small danger', type: 'button', text: tp('docs.del_perm') });
  const no = h('button', { class: 'btn small', type: 'button', text: tp('common.cancel') });
  const panel = h('div', { class: 'doc-del card confirm', hidden: true },
    h('p', { class: 'doc-del-q', text: deletionQuestion(l) }),
    h('div', { class: 'doc-del-act' }, yes, no), error);
  const button = text
    ? h('button', { class: 'btn small danger doc-del-b', type: 'button', text: deleteLabel(l) })
    : h('button', { class: 'doc-del-b', type: 'button', text: '✕',
      title: deleteLabel(l), 'aria-label': `${deleteLabel(l)} « ${l.titre} »` });
  if (!deletable(l)) button.hidden = true;
  button.addEventListener('click', (ev) => {
    ev.stopPropagation();
    clear(error);
    panel.hidden = !panel.hidden;
  });
  no.addEventListener('click', () => { panel.hidden = true; clear(error); });
  yes.addEventListener('click', async () => {
    yes.disabled = true;
    clear(error);
    try {
      await api('DELETE', deletionPath(tid, l.genre, l.id));
    } catch (e) {
      yes.disabled = false;
      const light = deletionRefusal(e);
      error.appendChild(light ? h('div', { class: 'error-line', role: 'alert', text: light }) : errorBox(e));
      return;
    }
    after();
  });
  return { bouton: button, panneau: panel };
}

/** Saves the Markdown content of the document as UTF-8 via Blob download. */
export function downloadMarkdown(d) {
  const blob = new Blob([d.content || ''], { type: 'text/markdown;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = h('a', { href: url, download: markdownFileName(d.title, d.id) });
  a.style.display = 'none';
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

const FOLD_REM = 'agora.rem-replie';
function foldedRemark() { try { return localStorage.getItem(FOLD_REM) === '1'; } catch (e) { return false; } }
function keepFold(v) {
  try { if (v) localStorage.setItem(FOLD_REM, '1'); else localStorage.removeItem(FOLD_REM); } catch (e) { /* in memory */ }
}

const REM_STORE = 'agora.rem.';
function remarkDraft(did) { try { return localStorage.getItem(REM_STORE + did) || ''; } catch (e) { return ''; } }
function keepRemark(did, v) {
  try { if (v) localStorage.setItem(REM_STORE + did, v); else localStorage.removeItem(REM_STORE + did); } catch (e) { /* in memory */ }
}

/** Foldable remark composer placed under a document in the thread layer. */
export function composeRemark(d) {
  const error = h('div', { class: 'cmp-stat', role: 'alert' });
  const ack = h('div', { class: 'cmp-stat', role: 'status' });
  const ta = h('textarea', { class: 'cmp-text doc-rem-text', rows: '4',
    placeholder: tp('docs.remark_ph') });
  ta.value = remarkDraft(d.id);
  ta.addEventListener('input', () => keepRemark(d.id, ta.value));
  const warning = lengthWarning(ta);
  const send = h('button', { class: 'btn primary', type: 'button', text: tp('docs.send') });
  const forWhom = forPicker(d.thread_id);
  async function post() {
    const text = ta.value.trim();
    if (!text) { ta.focus(); return; }
    send.disabled = true;
    clear(ack);
    clear(error);
    const ok = await ptPost(d.thread_id, text, error, d.id, forWhom.sel.value);
    send.disabled = false;
    if (!ok) return;
    ta.value = '';
    keepRemark(d.id, '');
    warning.maj();
    clear(ack).appendChild(h('span', { class: 'doc-rem-ok' }, tp('docs.sent_dash'),
      h('a', { href: `/threads/${d.thread_id}`, text: tp('docs.see_in_thread') })));
  }
  send.addEventListener('click', post);
  ta.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); send.click(); }
  });
  const fold = h('button', { class: 'doc-rem-fold', type: 'button' });
  const body = h('div', { class: 'doc-rem-corps' },
    ta, warning,
    h('div', { class: 'cmp-act' },
      h('span', { class: 'cmp-hint', text: tp('docs.remark_hint', { tid: d.thread_id }) }),
      h('span', { class: 'pt-fill' }),
      forWhom, send),
    error);
  const card = h('div', { class: 'card doc-remark' },
    h('div', { class: 'section-title' }, h('span', { text: tp('docs.remark_title') }), fold),
    body,
    ack);
  const setFold = (folded) => {
    card.classList.toggle('replie', folded);
    body.hidden = folded;
    fold.textContent = folded ? tp('docs.open_up') : tp('docs.fold_down');
    fold.setAttribute('aria-expanded', String(!folded));
    fold.title = folded ? tp('docs.open_remark_tip') : tp('docs.fold_remark_tip');
  };
  setFold(foldedRemark());
  fold.addEventListener('click', () => {
    const folded = !card.classList.contains('replie');
    setFold(folded);
    keepFold(folded);
    if (!folded) ta.focus();
  });
  return card;
}

/**
 * Fetches thread messages referencing this document (`viewed_doc == d.id`) and replies to
 * them, paginating backwards up to 10 pages of 200.
 */
async function documentRemarks(d, opts) {
  const read = [];
  let before = Number.MAX_SAFE_INTEGER;
  for (let i = 0; i < 10; i++) {
    const page = await api('GET', `/api/v3/threads/${d.thread_id}/messages?limit=200&before=${before}${hiddenParam(d.thread_id)}`, undefined, opts);
    const items = page.items || [];
    read.push(...items);
    if (!items.length || !page.has_more) break;
    const oldMore = items.reduce((a, b) => (a.id < b.id ? a : b));
    if (oldMore.created_at < d.created_at) break;
    before = oldMore.id;
  }
  read.sort((a, b) => a.id - b.id);
  const guard = new Set();
  const out = [];
  for (const m of read) {
    if (m.kind === 'system') continue;
    if (m.viewed_doc === d.id || (m.reply_to && guard.has(m.reply_to))) {
      guard.add(m.id);
      out.push(m);
    }
  }
  return { items: out, byId: new Map(read.map((m) => [m.id, m])) };
}

/** Places (or replaces) the list of remarks in its card by fingerprint. */
export async function loadRemarks(card, opts) {
  const d = card.__doc;
  let r;
  try {
    r = await documentRemarks(d, opts);
  } catch (e) {
    if (missedTick(e)) return;
    if (e.status !== 401 && !card.dataset.sig) clear(card).append(
      h('div', { class: 'section-title' }, h('span', { text: tp('docs.remarks_title') })), errorBox(e));
    return;
  }
  if (!card.isConnected) return;
  const sig = r.items.map((m) => `${m.id}:${m.deleted ? 1 : 0}:${m.hidden ? 1 : 0}:${m.content ? 1 : 0}`).join(',');
  if (card.dataset.sig === sig) return;
  card.dataset.sig = sig;
  const count = r.items.filter((m) => m.viewed_doc === d.id).length;
  clear(card).append(
    h('div', { class: 'section-title' }, h('span', { text: tp('docs.remarks_title') }),
      h('span', { class: 'sub', text: count ? tn('docs.remarks', count)
        + (r.items.length > count ? ` · ${tn('docs.new_replies', r.items.length - count)}` : '') : '' })),
    r.items.length
      ? h('div', { class: 'messages doc-rem-liste' }, r.items.map((m) => messageEl(m, r.byId)))
      : h('div', { class: 'faint doc-rem-empty', text: tp('docs.no_remarks_yet') }));
  setAffordanceScroll(card);
  renderMermaid().then(() => setAffordanceScroll(card));
}

export function refreshRemarks() {
  const card = $('.layer-doc .doc-remarks');
  if (card && card.__doc) return loadRemarks(card);
  return null;
}

afterAction('document', () => refreshRemarks());
addEventListener('agora:masques', () => refreshRemarks());
