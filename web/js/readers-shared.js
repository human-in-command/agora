/*
 * Odea v2 — the user's interface, readers-shared.js:
 * vendored library lazy loaders (PDF.js, Mammoth, SheetJS, JSZip, Highlight.js), base64 and
 * MIME helpers, strict DOM HTML sanitizer (`buildDomClean`), and Markdown renderer wiring
 * shared across the attachment reader modules (`readers.js`, `readers-office.js`,
 * `readers-text-archives.js`).
 *
 * Leaf module: never imports `readers.js`, `readers-office.js` or `readers-text-archives.js`.
 */

import { innerPath } from './paths-pure.js';
import { tp } from './i18n-pure.js';
import { h } from './core.js';
import { nameExtension } from './readers-pure.js';

const VENDOR_BASE = '/static/vendor/lecteurs/';
const scriptsCharges = new Map();
let promiseJsPdf = null;
var renderMarkdownFn = null;

export function wireMarkdownReader(fn) {
  renderMarkdownFn = typeof fn === 'function' ? fn : null;
}

export function getRenderMarkdownFn() {
  return renderMarkdownFn;
}

function loadScriptUmd(file, readGlobal) {
  if (!scriptsCharges.has(file)) {
    const p = new Promise((ok, ko) => {
      const already = readGlobal();
      if (already) { ok(already); return; }
      const s = document.createElement('script');
      s.src = VENDOR_BASE + file;
      s.async = true;
      s.onload = () => {
        const g = readGlobal();
        if (g) ok(g); else ko(new Error(tp('lect.lib_unavailable', { fichier: file })));
      };
      s.onerror = () => ko(new Error(tp('lect.lib_load_err', { fichier: file })));
      document.head.appendChild(s);
    });
    p.catch(() => scriptsCharges.delete(file));
    scriptsCharges.set(file, p);
  }
  return scriptsCharges.get(file);
}

export async function loadPdfJs() {
  if (!promiseJsPdf) {
    promiseJsPdf = import(`${VENDOR_BASE}pdf.min.mjs`).then((mod) => {
      mod.GlobalWorkerOptions.workerSrc = `${VENDOR_BASE}pdf.worker.min.mjs`;
      return mod;
    });
    promiseJsPdf.catch(() => { promiseJsPdf = null; });
  }
  return promiseJsPdf;
}

export const loadMammoth = () => loadScriptUmd('mammoth.browser.min.js', () => globalThis.mammoth);
export const loadXlsx = () => loadScriptUmd('xlsx.full.min.js', () => globalThis.XLSX);
export const loadJsZip = () => loadScriptUmd('jszip.min.js', () => globalThis.JSZip);
export const loadHighlight = () => loadScriptUmd('highlight.min.js', () => globalThis.hljs);

export function bytesToBase64(u8) {
  let bin = '';
  const step = 0x8000;
  for (let i = 0; i < u8.length; i += step) {
    bin += String.fromCharCode(...u8.subarray(i, i + step));
  }
  return btoa(bin);
}

export function imageMimeByName(name) {
  const ext = nameExtension(name);
  return ({ png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif',
    webp: 'image/webp', svg: 'image/svg+xml' })[ext] || 'image/png';
}

// -- Strict DOM sanitizing (Mammoth / EPUB / Highlight) ------------------------------------

const DOC_TAGS = new Set([
  'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'p', 'ul', 'ol', 'li', 'blockquote',
  'pre', 'code', 'strong', 'b', 'em', 'i', 'u', 's', 'sup', 'sub', 'br', 'hr',
  'table', 'thead', 'tbody', 'tr', 'th', 'td', 'span', 'div', 'section', 'article',
]);

function cloneClean(node) {
  if (node.nodeType === Node.TEXT_NODE) return document.createTextNode(node.textContent || '');
  if (node.nodeType !== Node.ELEMENT_NODE) return null;
  const tag = node.tagName.toLowerCase();
  if (tag === 'script' || tag === 'style' || tag === 'iframe' || tag === 'object') return null;
  if (tag === 'img') {
    const src = node.getAttribute('src') || '';
    if (!/^data:image\/(png|jpe?g|gif|webp);base64,/i.test(src)) return null;
    return h('img', { src, alt: node.getAttribute('alt') || '' });
  }
  if (tag === 'a') {
    const href = (node.getAttribute('href') || '').trim();
    const ok = /^https?:\/\/|^mailto:|^#/i.test(href);
    const el = ok
      ? h('a', { href, rel: 'noopener noreferrer',
        target: href.startsWith('#') || innerPath(href, globalThis.location?.origin) !== null ? null : '_blank' })
      : h('span');
    for (const c of node.childNodes) { const x = cloneClean(c); if (x) el.appendChild(x); }
    return el;
  }
  const tagTarget = DOC_TAGS.has(tag) ? tag : 'span';
  const attrs = {};
  if (tagTarget === 'th' || tagTarget === 'td') {
    for (const k of ['colspan', 'rowspan']) {
      const v = node.getAttribute(k);
      if (v && /^\d+$/.test(v)) attrs[k] = v;
    }
  }
  const cls = (node.getAttribute('class') || '').split(/\s+/).filter((c) => /^hljs-[\w-]+$/.test(c));
  if (cls.length) attrs.class = cls.join(' ');
  const el = h(tagTarget, attrs);
  for (const c of node.childNodes) {
    const x = cloneClean(c);
    if (x) el.appendChild(x);
  }
  return el;
}

export function buildDomClean(rawHtml, conteneurTag = 'div', cssClass = '') {
  const doc = new DOMParser().parseFromString(`<body>${rawHtml}</body>`, 'text/html');
  const root = h(conteneurTag, cssClass ? { class: cssClass } : null);
  for (const c of doc.body.childNodes) {
    const x = cloneClean(c);
    if (x) root.appendChild(x);
  }
  return root;
}
