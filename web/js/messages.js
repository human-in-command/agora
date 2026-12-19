/*
 * Odea v2 — the user's interface, messages.js:
 * Orchestrator for message rendering, KaTeX and Mermaid lazy loaders (with CSP-safe
 * CSSOM replay), wide-block scaling (`adjustScale`), and shared thread message store.
 * Markdown/refs, event pills, menus/hiding/erasure, cards, and stream pagination live in
 * sibling `messages-*.js` leaf modules.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $$, clear, h } from './core.js';
import { wireMarkdown } from './attachments.js';
import { tp } from './i18n-pure.js';
import { createRefsStore, mergeRefs } from './refs-pure.js';
import { createSummaryFlipStore } from './summary-flip-pure.js';
import { MERMAID_TOKENS, mermaidVariables } from './theme-pure.js';
import { openImage } from './viewer.js';
import { createMessageActions, eraseWindow, menuPoints } from './messages-actions.js';
import { announcementOf, createMessageCardRenderer, deliveryEl, stateAnnouncement,
  withdrawnOf } from './messages-card.js';
import { authorName, createEventPills, previewDepartureEl } from './messages-events.js';
import { createMarkdownEngine } from './messages-markdown.js';
import { createMessageStream } from './messages-stream.js';

// -- message store & resolved references --------------------------------------------------

/**
 * The loaded messages of the open thread: id -> message. Used to enrich a reply (`reply_to`)
 * with the name of the targeted session when its message is there.
 */
export let msgsById = new Map();
const resolvedRefs = createRefsStore();

/** Merges server-resolved reference titles from an API response into the in-memory cache. */
export function rememberRefs(refs, checkedTexts = []) {
  mergeRefs(resolvedRefs, refs, checkedTexts);
}

/** Merges `refs` and marks all message texts of a page as server-checked. */
export function rememberMessagePageRefs(page) {
  if (!page) return;
  const texts = [];
  for (const m of page.items || []) {
    if (m && m.content) texts.push(m.content);
    if (m && m.summary) texts.push(m.summary);
    const opts = (m && m.request && Array.isArray(m.request.options) && m.request.options)
      || (m && Array.isArray(m.options) && m.options) || null;
    if (opts) {
      for (const o of opts) {
        const optText = typeof o === 'string' ? o : (o && (o.label || o.text || o.title));
        if (optText) texts.push(String(optText));
      }
    }
  }
  rememberRefs(page.refs, texts);
}

// -- KaTeX lazy loader & CSP-safe formula renderer ----------------------------------------

/**
 * @typedef {{ renderToString: (src: string, opts?: Record<string, unknown>) => string }} KatexApi
 * @typedef {{ initialize: (cfg: unknown) => void, render: (id: string, code: string) => Promise<{ svg: string }> }} MermaidApi
 * @typedef {Window & { katex?: KatexApi, mermaid?: MermaidApi }} VendorWindow
 */

const KATEX_JS = '/static/vendor/katex/katex.min.js';
const KATEX_CSS = '/static/vendor/katex/katex.min.css';
let katexBundle = null;
const katexPending = new WeakMap();

function katexWhen() {
  if (katexBundle) return katexBundle;
  katexBundle = new Promise((res, replay) => {
    let expected = 2;
    const received = () => { if (--expected === 0) res(); };
    const link = document.createElement('link');
    link.rel = 'stylesheet';
    link.href = KATEX_CSS;
    link.onload = received;
    link.onerror = () => replay(new Error(tp('msg.err_katex_css')));
    document.head.appendChild(link);
    const s = document.createElement('script');
    s.src = KATEX_JS;
    s.onload = () => {
      const k = /** @type {VendorWindow} */ (window).katex;
      if (k && typeof k.renderToString === 'function') { received(); return; }
      replay(new Error(tp('msg.err_katex_no_api')));
    };
    s.onerror = () => replay(new Error(tp('msg.err_katex_missing')));
    document.head.appendChild(s);
  });
  katexBundle.catch(() => { katexBundle = null; });
  return katexBundle;
}

function waitingInMaths(content, display) {
  renderMaths();
  const carrier = h(display ? 'div' : 'span', { dataset: { kmath: content } },
    display ? h('pre', null, h('code', { text: content })) : '$' + content + '$');
  katexPending.set(carrier, content);
  return carrier;
}

let katexPass = Promise.resolve();
/** Asynchronous serialized pass: renders all pending `[data-kmath]` carriers. */
export function renderMaths() {
  katexPass = katexPass.then(passMaths).catch(() => {});
  return katexPass;
}

async function passMaths() {
  try { await katexWhen(); }
  catch (e) { return; }
  for (const carrier of $$('[data-kmath]')) {
    if (!carrier.isConnected) continue;
    const src = katexPending.get(carrier);
    if (!src) continue;
    const display = carrier.tagName === 'DIV';
    const rendered = contentMath(src, display);
    if (!rendered) continue;
    katexPending.delete(carrier);
    delete carrier.dataset.kmath;
    carrier.classList.add(display ? 'math-block' : 'math-inline');
    clear(carrier).appendChild(rendered);
    if (display && carrier.closest('.doc-body')) adjustScale(carrier);
    if (carrier.__defMaj) carrier.__defMaj();
  }
}

function mathEl(content, display) {
  const k = /** @type {VendorWindow} */ (window).katex;
  if (!k || typeof k.renderToString !== 'function') return null;
  const rendered = contentMath(content, display);
  return rendered && h(display ? 'div' : 'span',
    { class: display ? 'math-block' : 'math-inline' }, rendered);
}

function contentMath(content, display) {
  const k = /** @type {VendorWindow} */ (window).katex;
  let html;
  try {
    html = k.renderToString(content,
      { displayMode: !!display, throwOnError: false, trust: false, strict: true });
  } catch (e) {
    return null;
  }
  if (/<\s*\/?\s*script|javascript:|\son[a-z]+\s*=/i.test(html)) return null;
  html = html.replace(/\sstyle="([^"]*)"/g, ' data-kstyle="$1"');
  const tpl = document.createElement('template');
  tpl.innerHTML = html;
  for (const n of tpl.content.querySelectorAll('[data-kstyle]')) {
    const decls = n.getAttribute('data-kstyle');
    n.removeAttribute('data-kstyle');
    for (const decl of decls.split(';')) {
      const i = decl.indexOf(':');
      if (i > 0) /** @type {HTMLElement} */ (n).style.setProperty(decl.slice(0, i).trim(), decl.slice(i + 1).trim());
    }
  }
  return tpl.content;
}

// -- Mermaid lazy loader & CSP-safe SVG renderer ------------------------------------------

const themeMermaid = () => (document.documentElement.dataset.theme === 'clair' ? 'clair' : 'sombre');
let mermaidTheme = null;
let mermaidScript = null;
const sheetsMermaid = new Map();
const classCssMermaid = new Map();

function configMermaid() {
  const cs = getComputedStyle(document.documentElement);
  const j = {};
  for (const k of MERMAID_TOKENS) j[k] = cs.getPropertyValue('--' + k).trim();
  mermaidTheme = themeMermaid();
  return mermaidVariables(j, mermaidTheme === 'clair');
}

function mermaidWhen() {
  if (mermaidScript) return mermaidScript;
  mermaidScript = new Promise((res, replay) => {
    const s = document.createElement('script');
    s.src = '/static/vendor/mermaid/mermaid.min.js';
    s.onload = () => {
      const m = /** @type {VendorWindow} */ (window).mermaid;
      if (m && typeof m.initialize === 'function' && typeof m.render === 'function') {
        try { m.initialize(configMermaid()); res(m); return; } catch (e) { replay(e); }
      }
      replay(new Error(tp('msg.err_mermaid_no_api')));
    };
    s.onerror = () => replay(new Error(tp('msg.err_mermaid_missing')));
    document.head.appendChild(s);
  });
  mermaidScript.catch(() => { mermaidScript = null; });
  return mermaidScript;
}

function fingerprintMermaid(code) {
  let h1 = 5381, h2 = 52711;
  for (let i = 0; i < code.length; i++) {
    const c = code.charCodeAt(i);
    h1 = (Math.imul(h1, 33) ^ c) >>> 0;
    h2 = (h2 * 31 + c) >>> 0;
  }
  return h1.toString(36) + '-' + h2.toString(36);
}

/**
 * Temporarily redirects Mermaid's inline style writes and embedded `<style>` tags through
 * CSP-compliant CSSOM paths during a single render call, restoring prototypes right after.
 */
function setGuardMermaid(id) {
  const css = [];
  const inSvgOfRendered = (el) => {
    const rac = el && el.closest ? el.closest('svg') : null;
    return !!(rac && rac.id === id);
  };
  const clearStyle = (st) => {
    if (st.textContent) css.push(st.textContent);
    st.textContent = '';
  };
  const nativeSet = Element.prototype.setAttribute;
  const nsSetNative = Element.prototype.setAttributeNS;
  const insNative = Node.prototype.insertBefore;
  const appNative = Node.prototype.appendChild;
  const parseNative = DOMParser.prototype.parseFromString;
  Element.prototype.setAttribute = function (name, val) {
    if (name === 'style') { /** @type {HTMLElement} */ (this).style.cssText = val == null ? '' : String(val); return; }
    return nativeSet.call(this, name, val);
  };
  Element.prototype.setAttributeNS = function (ns, name, val) {
    if (name === 'style') { /** @type {HTMLElement} */ (this).style.cssText = val == null ? '' : String(val); return; }
    return nsSetNative.call(this, ns, name, val);
  };
  Node.prototype.insertBefore = function (n, ref) {
    if (n && n.nodeType === 1 && n.tagName === 'STYLE' && inSvgOfRendered(this)) clearStyle(n);
    return insNative.call(this, n, ref);
  };
  Node.prototype.appendChild = function (n) {
    if (n && n.nodeType === 1 && n.tagName === 'STYLE' && inSvgOfRendered(this)) clearStyle(n);
    return appNative.call(this, n);
  };
  DOMParser.prototype.parseFromString = function (txt, type) {
    const s = String(txt);
    if (!s.includes('style="')) return parseNative.call(this, s, type);
    const doc = parseNative.call(this, s.replace(/\sstyle="([^"]*)"/g, ' data-mstyle="$1"'), type);
    for (const n of doc.querySelectorAll('[data-mstyle]')) {
      n.style.cssText = n.getAttribute('data-mstyle');
      n.removeAttribute('data-mstyle');
    }
    return doc;
  };
  return {
    css,
    restaurer() {
      Element.prototype.setAttribute = nativeSet;
      Element.prototype.setAttributeNS = nsSetNative;
      Node.prototype.insertBefore = insNative;
      Node.prototype.appendChild = appNative;
      DOMParser.prototype.parseFromString = parseNative;
    },
  };
}

function adoptSheetMermaid(css, renderedId, cssClass) {
  if (!css.trim()) return;
  const reason = new RegExp('#' + renderedId + '(?![\\w-])', 'g');
  const rewritten = css.replace(reason, '.' + cssClass);
  if (!classCssMermaid.has(cssClass)) classCssMermaid.set(cssClass, new Set());
  classCssMermaid.get(cssClass).add(rewritten);
  if (!sheetsMermaid.has(rewritten)) {
    const sheet = new CSSStyleSheet();
    sheet.replaceSync(rewritten);
    sheetsMermaid.set(rewritten, sheet);
    document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
  }
}

function mermaidSvgEl(svg, guardCss, renderedId, cssClass) {
  if (!svg || typeof svg !== 'string' || !svg.trim()) throw new Error(tp('msg.err_mermaid_empty'));
  if (/<\s*\/?\s*script|javascript:|\son[a-z]+\s*=/i.test(svg))
    throw new Error(tp('msg.err_mermaid_guard'));
  const tpl = document.createElement('template');
  tpl.innerHTML = svg.replace(/\sstyle="([^"]*)"/g, ' data-mstyle="$1"');
  adoptSheetMermaid(guardCss.join('\n'), renderedId, cssClass);
  const style = tpl.content.querySelector('style');
  if (style) {
    adoptSheetMermaid(style.textContent || '', renderedId, cssClass);
    style.remove();
  }
  const root = /** @type {SVGElement | null} */ (tpl.content.firstElementChild);
  if (!root || root.tagName.toLowerCase() !== 'svg') throw new Error(tp('msg.err_mermaid_unexpected'));
  root.classList.add(cssClass);
  root.removeAttribute('id');
  const vb = root.getAttribute('viewBox');
  const m = vb && /^(\S+)\s+(\S+)\s+(\S+)\s+(\S+)$/.exec(vb);
  if (m) root.style.setProperty('width', Number(m[3]) + 'px');
  for (const n of tpl.content.querySelectorAll('[data-mstyle]')) {
    const decls = n.getAttribute('data-mstyle');
    n.removeAttribute('data-mstyle');
    for (const decl of decls.split(';')) {
      const i = decl.indexOf(':');
      if (i > 0) /** @type {SVGElement | HTMLElement} */ (n).style.setProperty(decl.slice(0, i).trim(), decl.slice(i + 1).trim());
    }
  }
  return root;
}

let mermaidPass = Promise.resolve();
/** Asynchronous serialized pass: renders all pending `.mermaid-block` containers. */
export function renderMermaid() {
  mermaidPass = mermaidPass.then(passMermaid).catch(() => {});
  return mermaidPass;
}
addEventListener('odea:theme', () => { renderMermaid(); });

const aRender = (b) => !b.dataset.metat || (b.dataset.metat === 'rendu' && b.dataset.mtheme !== themeMermaid());

async function passMermaid() {
  const blocks = $$('.mermaid-block').filter(aRender);
  if (!blocks.length) return;
  let mermaid;
  try { mermaid = await mermaidWhen(); }
  catch (e) { return; }
  if (mermaidTheme !== themeMermaid()) {
    try { mermaid.initialize(configMermaid()); } catch (e) { return; }
  }
  for (const block of blocks) {
    if (!aRender(block) || !block.isConnected) continue;
    block.dataset.metat = 'encours';
    const theme = mermaidTheme;
    const code = block.dataset.mcode || '';
    const name = fingerprintMermaid(code);
    const cssClass = 'mmd-' + name + '-' + theme, renderedId = 'mmd-' + name;
    const guard = setGuardMermaid(renderedId);
    try {
      const rendered = await mermaid.render(renderedId, code);
      guard.restaurer();
      const svg = mermaidSvgEl(rendered && rendered.svg, guard.css, renderedId, cssClass);
      const pre = block.querySelector('pre');
      if (pre) pre.remove();
      for (const previousOne of block.querySelectorAll(':scope > svg')) {
        const prevSvg = /** @type {SVGElement} */ (previousOne);
        if (prevSvg.style.zoom) svg.style.zoom = prevSvg.style.zoom;
        previousOne.remove();
      }
      block.appendChild(svg);
      block.dataset.metat = 'rendu';
      block.dataset.mtheme = theme;
      wireLargeDiagram(block);
      if (!block.closest('.doc-body') && !block.closest('#view-pourtoi')) {
        if (wideBlocksObs) wideBlocksObs.observe(block);
        if (!PHONE.matches && block.clientWidth > 0) adjustScale(block);
      }
    } catch (e) {
      guard.restaurer();
      block.dataset.metat = 'echec';
      const remainder = document.getElementById('d' + renderedId);
      if (remainder) remainder.remove();
      block.appendChild(h('div', { class: 'mermaid-err',
        text: tp('msg.diagram_not_rendered') + (e && e.message ? String(e.message).slice(0, 200) : tp('msg.mermaid_error')) }));
    }
  }
}

function wireLargeDiagram(block) {
  if (block.dataset.mgrand || !block.closest('.msg-body')) return;
  block.dataset.mgrand = '1';
  block.setAttribute('title', tp('msg.diagram_zoom_tip'));
  block.addEventListener('click', (ev) => {
    if (typeof window !== 'undefined' && typeof window.getSelection === 'function'
      && window.getSelection().toString().trim()) return;
    const svg = block.querySelector(':scope > svg');
    if (!svg) return;
    ev.stopPropagation();
    const vb = svg.viewBox && svg.viewBox.baseVal;
    const copy = svg.cloneNode(true);
    copy.setAttribute('xmlns', 'http://www.w3.org/2000/svg');
    copy.style.removeProperty('width');
    copy.style.removeProperty('max-width');
    if (vb && vb.width) { copy.setAttribute('width', String(vb.width)); copy.setAttribute('height', String(vb.height)); }
    copy.style.setProperty('background', getComputedStyle(block).backgroundColor);
    const cssClass = [...svg.classList].find((c) => classCssMermaid.has(c));
    const style = document.createElementNS('http://www.w3.org/2000/svg', 'style');
    style.textContent = (cssClass ? [...classCssMermaid.get(cssClass)].join('\n') : '')
      + '\nforeignObject { overflow: visible; } foreignObject div, foreignObject span { white-space: nowrap; }';
    copy.insertBefore(style, copy.firstChild);
    const url = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(new XMLSerializer().serializeToString(copy));
    const attachment = { id: 'diagramme', name: tp('msg.diagram') };
    openImage('diagramme', attachment, () => Promise.resolve(url), { liste: [attachment], repondre: false });
  });
}

// -- scale reduction of wide blocks -------------------------------------------------------

const SCALE_MIN = { tableau: 0.55, figure: 0.45 };

/**
 * Shrinks the content of the wide block `el` (table, Mermaid SVG, formula) so it fits its
 * width, without going below its floor.
 */
export function adjustScale(el) {
  const table = el.classList.contains('table-wrap');
  const target = table ? el.querySelector('table')
    : el.classList.contains('mermaid-block') ? el.querySelector('svg')
      : el.classList.contains('math-block') ? el.firstElementChild : null;
  if (!target) return;
  const min = table ? SCALE_MIN.tableau : SCALE_MIN.figure;
  target.style.zoom = '';
  let z = 1;
  for (let i = 0; i < 6 && el.scrollWidth > el.clientWidth + 1 && z > min; i++) {
    z = Math.max(min, z * (el.clientWidth / el.scrollWidth) - 0.005);
    target.style.zoom = String(z);
  }
}

const PHONE = window.matchMedia('(max-width: 640px)');
const wideBlocksObs = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver((entryList) => {
  for (const e of entryList) {
    const el = e.target;
    if (!el.isConnected) { wideBlocksObs.unobserve(el); continue; }
    if (el.clientWidth <= 0 || el.closest('.doc-body') || el.closest('#view-pourtoi')) continue;
    if (PHONE.matches) {
      const target = el.classList.contains('table-wrap') ? el.querySelector('table')
        : el.classList.contains('mermaid-block') ? el.querySelector('svg') : null;
      if (target) target.style.zoom = '';
    } else {
      adjustScale(el);
    }
  }
});

// -- module wiring & preserved public exports ---------------------------------------------

function renderLazyBlocks(root) {
  if (root.querySelector('.mermaid-block[data-mcode]')) renderMermaid();
  if (root.querySelector('[data-kmath]')) renderMaths();
}

const summaryFlipStore = createSummaryFlipStore(
  typeof sessionStorage !== 'undefined' ? sessionStorage : null,
);

const markdown = createMarkdownEngine({
  resolvedRefs,
  mathEl,
  waitingInMaths,
  observeWideBlock: wideBlocksObs ? (el) => wideBlocksObs.observe(el) : null,
});

export const { renderText, renderInline, refNodes, refPlainText } = markdown;

let cardApi;
let streamApi;

const actions = createMessageActions({
  getMsgsById: () => msgsById,
  authorName,
  msgHead: (m, deleteBtn) => cardApi.msgHead(m, deleteBtn),
  replyLine: (m, byId) => cardApi.replyLine(m, byId),
  refNodes,
  renderMessageEl: (m, byId, group, withdrawal) => cardApi.messageEl(m, byId, group, withdrawal),
  renderElementsOf: (items, byId) => streamApi.elementsOf(items, byId),
  renderLazyBlocks,
});

const eventPills = createEventPills({
  getMsgsById: () => msgsById,
  renderText,
  renderMessageEl: (m, byId, group, withdrawal) => cardApi.messageEl(m, byId, group, withdrawal),
});

cardApi = createMessageCardRenderer({
  getMsgsById: () => msgsById,
  summaryFlipStore,
  renderText,
  refNodes,
  renderLazyBlocks,
  pillEl: eventPills.pillEl,
  actions,
});

streamApi = createMessageStream({
  getMsgsById: () => msgsById,
  rememberMessagePageRefs,
  hiddenParam: actions.hiddenParam,
  pillDocumentState: eventPills.pillDocumentState,
  pillEl: eventPills.pillEl,
  addEvent: eventPills.addEvent,
  messageEl: cardApi.messageEl,
  renderMermaid,
});

/** Emptied when a thread loads (`loadThread`). */
export function clearMsgsById() {
  msgsById = new Map();
  eventPills.resetThreadDocs();
}

export const { refreshPillsDocuments } = eventPills;
export const { viewHidden, hiddenParam, recordParticipation } = actions;
export const { messageEl } = cardApi;
export const { loadMessages, elementsOf, addMessage } = streamApi;
export {
  announcementOf,
  authorName,
  deliveryEl,
  eraseWindow,
  menuPoints,
  previewDepartureEl,
  stateAnnouncement,
  withdrawnOf,
};

// `.md` text attachments are rendered by this engine (attachments.js textReader): wired here,
// the import stays one-way (messages -> attachments), and without wiring the reader falls back
// to escaped `pre`.
wireMarkdown(renderText);
