/*
 * Odea v2 — the user's interface, readers.js:
 * 100% pure front-end universal viewer entry point for rich attachments (`inlineReaderCard`,
 * `openReaderAttachment`, `wireMarkdownReader`).
 *
 * Format-specific mounters live in `readers-office.js` (PDF, Word, Spreadsheets, PowerPoint)
 * and `readers-text-archives.js` (ODF, EPUB, ZIP, code, diff, JSON, SVG, Markdown); vendored
 * script loaders and strict DOM sanitization live in `readers-shared.js`.
 */

import { tp } from './i18n-pure.js';
import { clear, errorBox, h, readFile, doSessionName, when } from './core.js';
import { attachmentPath, readableSize } from './attachments-pure.js';
import { detectAttachmentReader } from './readers-pure.js';
import { wireMarkdownReader } from './readers-shared.js';
import { mountDocx, mountPdf, mountPptx, mountSpreadsheet } from './readers-office.js';
import {
  mountCode, mountDiff, mountEpub, mountJson, mountMarkdownRich, mountOdf, mountSvg,
  mountZip,
} from './readers-text-archives.js';

export { wireMarkdownReader };

// ==================== UNIVERSAL ENTRY POINT ====================

const bytesCache = new Map();
const BYTES_CACHE_MAX = 24;

function readBytesAttachment(tid, id) {
  const key = `${tid}/${id}`;
  let p = bytesCache.get(key);
  if (!p) {
    if (bytesCache.size >= BYTES_CACHE_MAX) {
      const keyFirst = bytesCache.keys().next().value;
      bytesCache.delete(keyFirst);
    }
    p = readFile(attachmentPath(tid, id)).then((b) => b.arrayBuffer());
    bytesCache.set(key, p);
    p.catch(() => bytesCache.delete(key));
  }
  return p;
}

async function mountModeReader(info, attachmentName, buffer, ctx) {
  if (info.mode === 'pdf') return mountPdf(buffer, ctx);
  if (info.mode === 'docx') return mountDocx(buffer, ctx);
  if (info.mode === 'tableur') return mountSpreadsheet(buffer, attachmentName, ctx);
  if (info.mode === 'pptx') return mountPptx(buffer, ctx);
  if (info.mode === 'odf') return mountOdf(buffer, ctx);
  if (info.mode === 'epub') return mountEpub(buffer, ctx);
  if (info.mode === 'zip') return mountZip(buffer, ctx);
  const text = new TextDecoder('utf-8', { fatal: false }).decode(buffer);
  if (info.mode === 'svg') return mountSvg(buffer, text, ctx);
  if (info.mode === 'json') return mountJson(text, info, ctx);
  if (info.mode === 'diff') return mountDiff(text, ctx);
  if (info.mode === 'markdown') return mountMarkdownRich(text, ctx);
  return mountCode(text, info, ctx);
}

/**
 * Renders directly in place (`enLigne: true`) the full interactive reader of an attachment,
 * already open without a prior click, with an "⤢ Agrandir" button to switch to a full-screen
 * modal if wanted.
 */
export function inlineReaderCard(tid, attachment, opts = {}) {
  const info = detectAttachmentReader(attachment);
  if (!info) return null;

  const fileName = attachment.name || attachment.nom || '';
  const fileSize = attachment.size ?? attachment.size_bytes ?? attachment.taille ?? 0;
  const fileAuthor = attachment.author || attachment.auteur;

  const status = h('div', { class: 'attachment-stat', role: 'status' });
  const tools = h('div', { class: 'lct-tools' });
  const body = h('div', { class: 'lct-inline-body' },
    h('div', { class: 'lct-state', role: 'status', text: tp('lect.loading_file', { nom: fileName }) }));

  const chunksMeta = [
    readableSize(fileSize),
    opts.num ? `#${opts.num}` : null,
    !opts.compact && fileAuthor ? doSessionName(fileAuthor) : null,
    !opts.compact && attachment.created_at ? when(attachment.created_at) : null,
  ].filter(Boolean).join(' · ');

  const dl = opts.telecharger ? () => opts.telecharger(status) : null;
  const enlargeBtn = h('button', {
    class: 'btn small', type: 'button', text: tp('lect.enlarge'),
    title: tp('lect.open_fullscreen', { nom: fileName }),
    onclick: (ev) => {
      ev.stopPropagation();
      openReaderAttachment(tid, attachment, { telecharger: dl ? () => dl() : null });
    },
  });
  const btnDl = dl ? h('button', {
    class: 'btn small', type: 'button', text: tp('de.download'),
    title: tp('pieces.save_file', { nom: fileName }),
    onclick: (ev) => { ev.stopPropagation(); dl(); },
  }) : null;

  const top = h('header', { class: 'lct-inline-top' },
    h('div', { class: 'lct-info' },
      h('span', { class: 'lct-badge', text: info.etiquette }),
      h('div', { class: 'lct-titles' },
        h('div', { class: 'lct-name', text: fileName, title: fileName }),
        chunksMeta ? h('div', { class: 'lct-meta', text: chunksMeta }) : null)),
    tools,
    h('div', { class: 'lct-actions' }, enlargeBtn, btnDl));

  const root = h('section', {
    class: `lct-inline${opts.compact ? ' compact' : ''}`,
    dataset: { mode: info.mode },
    'aria-label': `${info.etiquette} ${fileName}`,
  },
  top,
  opts.legende ? h('p', { class: 'pfc-leg lct-inline-leg', text: opts.legende }) : null,
  body,
  status);

  let gone = false;
  let obsVis = null;
  const startUp = async () => {
    if (gone) return;
    gone = true;
    if (obsVis) { obsVis.disconnect(); obsVis = null; }
    try {
      const buffer = await readBytesAttachment(tid, attachment.id);
      await mountModeReader(info, fileName, buffer, {
        outils: tools,
        corps: body,
        estOuvert: () => true,
        enLigne: true,
      });
    } catch (e) {
      clear(body).appendChild(h('div', { class: 'lct-state' }, errorBox(e)));
    }
  };

  if (typeof IntersectionObserver !== 'undefined') {
    obsVis = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting)) startUp();
    }, { rootMargin: '1200px 0px' });
    obsVis.observe(root);
    if (typeof requestAnimationFrame === 'function') {
      requestAnimationFrame(() => {
        if (!gone && root.isConnected) {
          const r = root.getBoundingClientRect();
          if (r.top < (window.innerHeight || 900) + 1200) startUp();
        }
      });
    }
  } else {
    startUp();
  }

  return root;
}

let openReader = null;

/** Opens `piece` in the full-screen viewer suited to its format. */
export async function openReaderAttachment(tid, attachment, opts = {}) {
  const info = detectAttachmentReader(attachment);
  if (!info) return false;
  if (openReader) openReader.fermer();

  const fileName = attachment.name || attachment.nom || '';
  const fileSize = attachment.size ?? attachment.size_bytes ?? attachment.taille ?? 0;
  const fileAuthor = attachment.author || attachment.auteur;

  const focusBefore = /** @type {HTMLElement|null} */ (document.activeElement);
  let alive = true;
  let cleanMode = null;

  const tools = h('div', { class: 'lct-tools' });
  const body = h('div', { class: 'lct-body' },
    h('div', { class: 'lct-state', role: 'status', text: tp('lect.opening_file', { nom: fileName }) }));

  const chunksMeta = [
    readableSize(fileSize),
    fileAuthor ? doSessionName(fileAuthor) : null,
    attachment.created_at ? when(attachment.created_at) : null,
  ].filter(Boolean).join(' · ');

  const btnDl = opts.telecharger ? h('button', {
    class: 'btn small', type: 'button', text: tp('de.download'),
    title: tp('pieces.save_file', { nom: fileName }),
    onclick: () => opts.telecharger(attachment),
  }) : null;
  const closeBtn = h('button', {
    class: 'btn small', type: 'button', text: tp('lect.close_x'),
    title: tp('lect.close_viewer'),
  });

  const top = h('header', { class: 'lct-top' },
    h('div', { class: 'lct-info' },
      h('span', { class: 'lct-badge', text: info.etiquette }),
      h('div', { class: 'lct-titles' },
        h('div', { class: 'lct-name', text: fileName, title: fileName }),
        chunksMeta ? h('div', { class: 'lct-meta', text: chunksMeta }) : null)),
    tools,
    h('div', { class: 'lct-actions' }, btnDl, closeBtn));

  const veil = h('div', { class: 'lct-veil', role: 'dialog', 'aria-modal': 'true', 'aria-label': fileName },
    h('div', { class: 'lct-frame' }, top, body));

  const close = () => {
    if (!alive) return;
    alive = false;
    openReader = null;
    if (cleanMode) { try { cleanMode(); } catch (e) { /* ignore */ } }
    document.removeEventListener('keydown', onEscape, true);
    document.documentElement.classList.remove('lct-open');
    veil.remove();
    if (focusBefore && typeof focusBefore.focus === 'function') focusBefore.focus({ preventScroll: true });
  };
  const onEscape = (ev) => {
    if (ev.key === 'Escape') {
      ev.preventDefault();
      ev.stopPropagation();
      close();
    }
  };

  closeBtn.addEventListener('click', close);
  openReader = { fermer: close };
  document.documentElement.classList.add('lct-open');
  document.body.appendChild(veil);
  document.addEventListener('keydown', onEscape, true);
  closeBtn.focus({ preventScroll: true });

  try {
    const buffer = await readBytesAttachment(tid, attachment.id);
    if (!alive) return true;
    const ctx = { outils: tools, corps: body, estOuvert: () => alive, enLigne: false };
    cleanMode = await mountModeReader(info, fileName, buffer, ctx);
  } catch (e) {
    if (alive) clear(body).appendChild(h('div', { class: 'lct-state' }, errorBox(e)));
  }
  return true;
}
