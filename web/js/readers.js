/*
 * Agora v2 — the user's interface, readers.js:
 * 100% pure front-end universal viewer for all attachments:
 *  - PDF (.pdf) via vendored PDF.js (continuous scrolling, selectable text, full-text
 *    search, page jump and zoom);
 *  - Word (.docx) via vendored Mammoth + strict DOM sanitizing + table of contents;
 *  - Spreadsheets (.xlsx, .xls, .ods, .csv, .tsv) via vendored SheetJS (tabs, instant
 *    filter, sort by column);
 *  - PowerPoint (.pptx) via JSZip + pure OOXML extractor (proportional canvas, shapes,
 *    lists, tables, embedded images, notes and thumbnails);
 *  - OpenDocument (.odt, .odp), EPUB and .zip archives (interactive explorer with direct
 *    preview of entries) via JSZip;
 *  - Highlighted code (Highlight.js), unified Diff/Patch, tree JSON, Markdown and secured
 *    SVG (isolated in <img> without script execution).
 *
 * No CDN: all scripts live in /static/vendor/lecteurs/ and are only loaded at the first file
 * opened of their family.
 */

import { tn, tp } from './i18n-pure.js';
import { appendAll, clear, errorBox, h, readFile, doSessionName, when } from './core.js';
import { attachmentPath, readableSize } from './attachments-pure.js';
import {
  parseDiff, parsePptxPresentation, detectAttachmentReader, nameExtension,
  extractOdfModel, extractPptxSlideModel, filterAndSortTable, readXmlPure,
  normalizeSpreadsheetSheet, parseRelsXml, resolveZipPath,
} from './readers-pure.js';

const VENDOR_BASE = '/static/vendor/lecteurs/';
const scriptsCharges = new Map();
let promiseJsPdf = null;
var renderMarkdownFn = null;

export function wireMarkdownReader(fn) {
  renderMarkdownFn = typeof fn === 'function' ? fn : null;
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

async function loadPdfJs() {
  if (!promiseJsPdf) {
    promiseJsPdf = import(`${VENDOR_BASE}pdf.min.mjs`).then((mod) => {
      mod.GlobalWorkerOptions.workerSrc = `${VENDOR_BASE}pdf.worker.min.mjs`;
      return mod;
    });
    promiseJsPdf.catch(() => { promiseJsPdf = null; });
  }
  return promiseJsPdf;
}
const loadMammoth = () => loadScriptUmd('mammoth.browser.min.js', () => globalThis.mammoth);
const loadXlsx = () => loadScriptUmd('xlsx.full.min.js', () => globalThis.XLSX);
const loadJsZip = () => loadScriptUmd('jszip.min.js', () => globalThis.JSZip);
const loadHighlight = () => loadScriptUmd('highlight.min.js', () => globalThis.hljs);

function bytesToBase64(u8) {
  let bin = '';
  const step = 0x8000;
  for (let i = 0; i < u8.length; i += step) {
    bin += String.fromCharCode(...u8.subarray(i, i + step));
  }
  return btoa(bin);
}

function imageMimeByName(name) {
  const ext = nameExtension(name);
  return ({ png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif',
    webp: 'image/webp', svg: 'image/svg+xml' })[ext] || 'image/png';
}

// -- Strict DOM sanitizing (Mammoth / EPUB / Highlight) -------------------------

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
      ? h('a', { href, target: href.startsWith('#') ? null : '_blank', rel: 'noopener noreferrer' })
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

function buildDomClean(rawHtml, conteneurTag = 'div', cssClass = '') {
  const doc = new DOMParser().parseFromString(`<body>${rawHtml}</body>`, 'text/html');
  const root = h(conteneurTag, cssClass ? { class: cssClass } : null);
  for (const c of doc.body.childNodes) {
    const x = cloneClean(c);
    if (x) root.appendChild(x);
  }
  return root;
}

// ==================== 1. PDF READER (PDF.js) ====================

async function mountPdf(buffer, { outils: tools, corps: body, estOuvert: isOpen, enLigne: online = false }) {
  const pdfjs = await loadPdfJs();
  if (!isOpen()) return null;
  // pdf.js moves the bytes it is given to its worker, which empties them here: it gets a copy.
  const task = pdfjs.getDocument({ data: new Uint8Array(buffer.slice(0)), isEvalSupported: false });
  const pdf = await task.promise;
  if (!isOpen()) { pdf.destroy(); return null; }

  const total = pdf.numPages;
  const pageFirst = await pdf.getPage(1);
  if (!isOpen()) { pdf.destroy(); return null; }
  const vpUnite = pageFirst.getViewport({ scale: 1 });
  const conteneurWidth = (body && body.clientWidth) ? body.clientWidth : 0;
  let scale = online && conteneurWidth > 160
    ? Math.min(1.15, Math.max(0.5, Math.round(((conteneurWidth - 28) / vpUnite.width) * 100) / 100))
    : (online ? 0.95 : 1.25);

  let currentPage = 1;
  const viewsPages = [];
  let pagesTexts = null;
  let rechResults = [];
  let idxRech = -1;

  const stream = h('div', { class: 'lct-pdf-stream' });
  const scroller = h('div', { class: 'lct-body lct-pdf-scroll' }, stream);
  clear(body).appendChild(scroller);

  const lblPage = h('span', { class: 'lct-counter', text: `1 / ${total}` });
  const lblZoom = h('span', { class: 'lct-counter', text: `${Math.round(scale * 100)} %` });
  const btnPrec = h('button', { class: 'btn small', type: 'button', text: '◀', title: tp('lect.prev_page') });
  const nextBtn = h('button', { class: 'btn small', type: 'button', text: '▶', title: tp('lect.next_page') });
  const lessBtn = h('button', { class: 'btn small', type: 'button', text: '−', title: tp('lect.zoom_out') });
  const moreBtn = h('button', { class: 'btn small', type: 'button', text: '+', title: tp('lect.zoom_in') });
  const rech = h('input', { class: 'lct-rech', type: 'search', placeholder: tp('lect.search_ph'),
    'aria-label': tp('lect.search_pdf_aria') });
  const rechInfo = h('span', { class: 'lct-counter' });

  let zoomManuel = false;
  const fitBox = (box, wPx, hPx) => {
    box.style.width = `${wPx}px`;
    if (online && !zoomManuel) {
      box.style.maxWidth = '100%';
      box.style.height = 'auto';
      box.style.aspectRatio = `${vpUnite.width} / ${vpUnite.height}`;
    } else {
      box.style.maxWidth = 'none';
      box.style.height = `${hPx}px`;
      box.style.aspectRatio = '';
    }
  };

  const goPage = (num) => {
    const n = Math.min(total, Math.max(1, num));
    currentPage = n;
    lblPage.textContent = `${n} / ${total}`;
    const el = viewsPages[n - 1] && viewsPages[n - 1].boite;
    if (el) scroller.scrollTo({ top: Math.max(0, el.offsetTop - 12), behavior: 'smooth' });
  };

  const paintPage = async (entry) => {
    if (!entry || entry.rendueEchelle === scale || entry.enCours || !isOpen()) return;
    entry.enCours = true;
    try {
      const page = await pdf.getPage(entry.num);
      if (!isOpen()) return;
      const vp = page.getViewport({ scale: scale });
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      const canvas = h('canvas', { class: 'lct-pdf-canvas' });
      canvas.width = Math.floor(vp.width * dpr);
      canvas.height = Math.floor(vp.height * dpr);
      fitBox(entry.boite, Math.floor(vp.width), Math.floor(vp.height));
      const ctx = canvas.getContext('2d');
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      await page.render({ canvasContext: ctx, viewport: vp }).promise;

      const layerTxt = h('div', { class: 'lct-pdf-txt' });
      const tc = await page.getTextContent();
      for (const item of tc.items) {
        if (!item.str) continue;
        const tx = pdfjs.Util.transform(vp.transform, item.transform);
        const fontHeight = Math.hypot(tx[2], tx[3]);
        if (!(fontHeight > 1)) continue;
        const sp = h('span', { text: item.str });
        sp.style.left = `${tx[4]}px`;
        sp.style.top = `${tx[5] - fontHeight * 0.85}px`;
        sp.style.fontSize = `${fontHeight}px`;
        layerTxt.appendChild(sp);
      }
      clear(entry.boite).append(
        canvas,
        layerTxt,
        h('span', { class: 'lct-pdf-num', text: `${entry.num} / ${total}` }),
      );
      entry.rendueEchelle = scale;
    } finally {
      entry.enCours = false;
    }
  };

  const obs = typeof IntersectionObserver !== 'undefined' ? new IntersectionObserver((entries) => {
    for (const e of entries) {
      if (!e.isIntersecting) continue;
      const idx = Number(e.target.dataset.page) - 1;
      if (viewsPages[idx]) paintPage(viewsPages[idx]);
    }
  }, { root: scroller, rootMargin: '600px 0px' }) : null;

  const rebuildStream = () => {
    if (obs) obs.disconnect();
    viewsPages.length = 0;
    clear(stream);
    const wDef = Math.floor(vpUnite.width * scale);
    const hDef = Math.floor(vpUnite.height * scale);
    for (let i = 1; i <= total; i += 1) {
      const box = h('div', { class: 'lct-pdf-page', dataset: { page: String(i) } },
        h('span', { class: 'lct-pdf-num', text: `${i} / ${total}` }));
      fitBox(box, wDef, hDef);
      const entry = { num: i, boite: box, rendueEchelle: 0, enCours: false };
      viewsPages.push(entry);
      stream.appendChild(box);
      if (obs) obs.observe(box);
    }
    lblZoom.textContent = `${Math.round(scale * 100)} %`;
    // Paint the first two pages right away even if the parent container is still laying out
    if (viewsPages[0]) paintPage(viewsPages[0]);
    if (viewsPages[1]) paintPage(viewsPages[1]);
  };

  scroller.addEventListener('scroll', () => {
    const middle = scroller.scrollTop + scroller.clientHeight * 0.35;
    for (const p of viewsPages) {
      if (p.boite.offsetTop + p.boite.offsetHeight >= middle) {
        currentPage = p.num;
        lblPage.textContent = `${currentPage} / ${total}`;
        break;
      }
    }
  }, { passive: true });

  btnPrec.addEventListener('click', () => goPage(currentPage - 1));
  nextBtn.addEventListener('click', () => goPage(currentPage + 1));
  lessBtn.addEventListener('click', () => { zoomManuel = true; scale = Math.max(0.5, Math.round((scale - 0.25) * 100) / 100); rebuildStream(); });
  moreBtn.addEventListener('click', () => { zoomManuel = true; scale = Math.min(3, Math.round((scale + 0.25) * 100) / 100); rebuildStream(); });

  const searchInPdf = async (next = false) => {
    const q = rech.value.trim().toLowerCase();
    for (const p of viewsPages) p.boite.classList.remove('cible');
    if (!q) { rechResults = []; idxRech = -1; rechInfo.textContent = ''; return; }
    if (!pagesTexts) {
      rechInfo.textContent = tp('lect.indexing');
      pagesTexts = [];
      for (let i = 1; i <= total; i += 1) {
        const pg = await pdf.getPage(i);
        const tc = await pg.getTextContent();
        pagesTexts.push(tc.items.map((x) => x.str).join(' ').toLowerCase());
      }
    }
    if (!next || !rechResults.length) {
      rechResults = [];
      pagesTexts.forEach((txt, idx) => { if (txt.includes(q)) rechResults.push(idx + 1); });
      idxRech = rechResults.length ? 0 : -1;
    } else {
      idxRech = (idxRech + 1) % rechResults.length;
    }
    if (!rechResults.length) {
      rechInfo.textContent = tp('lect.zero_pages');
      return;
    }
    const target = rechResults[idxRech];
    rechInfo.textContent = `p. ${target} (${idxRech + 1}/${rechResults.length})`;
    viewsPages[target - 1].boite.classList.add('cible');
    goPage(target);
  };
  rech.addEventListener('input', () => searchInPdf(false));
  rech.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); searchInPdf(true); }
  });

  clear(tools).append(btnPrec, lblPage, nextBtn, lessBtn, lblZoom, moreBtn, rech, rechInfo);
  rebuildStream();

  return () => { if (obs) obs.disconnect(); pdf.destroy(); };
}

// ==================== 2. WORD READER (.docx via Mammoth) ====================

async function mountDocx(buffer, { outils: tools, corps: body, estOuvert: isOpen, enLigne: online = false }) {
  const mammoth = await loadMammoth();
  if (!isOpen()) return null;
  const res = await mammoth.convertToHtml({ arrayBuffer: buffer });
  if (!isOpen()) return null;

  const pageDoc = buildDomClean(res.value || `<p>${tp('lect.empty_doc')}</p>`, 'article', 'lct-page-doc');
  const titles = [...pageDoc.querySelectorAll('h1, h2, h3')];
  const rech = h('input', { class: 'lct-rech', type: 'search', placeholder: tp('lect.filter_ph'),
    'aria-label': tp('lect.search_doc_aria') });
  const counter = h('span', { class: 'lct-counter' });
  rech.addEventListener('input', () => {
    const q = rech.value.trim().toLowerCase();
    let seenOnes = 0;
    for (const block of pageDoc.children) {
      const ok = !q || block.textContent.toLowerCase().includes(q);
      block.hidden = !ok;
      if (ok) seenOnes += 1;
    }
    counter.textContent = q ? tn('lect.blocks', seenOnes) : '';
  });
  clear(tools).append(rech, counter);

  const main = h('div', { class: 'lct-main' }, pageDoc);
  if (!online && titles.length >= 2) {
    const nav = h('nav', { class: 'lct-nav', 'aria-label': tp('lect.toc_aria') },
      h('div', { class: 'lct-nav-t', text: tp('lect.toc') }));
    titles.forEach((tEl, idx) => {
      const btn = h('button', { class: 'lct-nav-item', type: 'button' },
        h('span', { class: 'lct-nav-num', text: `${idx + 1}.` }),
        h('span', { text: tEl.textContent.trim().slice(0, 70) }));
      btn.addEventListener('click', () => {
        main.scrollTo({ top: Math.max(0, tEl.offsetTop - 16), behavior: 'smooth' });
      });
      nav.appendChild(btn);
    });
    clear(body).appendChild(h('div', { class: 'lct-split' }, nav, main));
  } else {
    clear(body).appendChild(main);
  }
  return null;
}

// ==================== 3. SPREADSHEET READER (SheetJS / CSV / TSV) ====================

const LINES_BY_SLICE = 600;

async function mountSpreadsheet(buffer, fileName, { outils: tools, corps: body, estOuvert: isOpen }) {
  const XLSX = await loadXlsx();
  if (!isOpen()) return null;
  const ext = nameExtension(fileName);
  const wb = (ext === 'csv' || ext === 'tsv')
    ? XLSX.read(new TextDecoder('utf-8').decode(buffer), { type: 'string', FS: ext === 'tsv' ? '\t' : undefined })
    : XLSX.read(buffer, { type: 'array' });

  const sheetsNames = wb.SheetNames || [];
  if (!sheetsNames.length) {
    clear(body).appendChild(h('div', { class: 'lct-state', text: tp('lect.no_sheets') }));
    return null;
  }

  let idxSheet = 0;
  let search = '';
  let sortColumn = null;
  let sortDirection = null;
  let limit = LINES_BY_SLICE;

  const rech = h('input', { class: 'lct-rech', type: 'search', placeholder: tp('lect.filter_rows_ph'),
    'aria-label': tp('lect.filter_rows_aria') });
  const summary = h('span', { class: 'lct-counter' });
  clear(tools).append(rech, summary);

  const tabsBar = h('div', { class: 'lct-tabs-bar', hidden: sheetsNames.length <= 1 });
  const wrapTable = h('div', { class: 'lct-table-wrap' });
  clear(body).append(tabsBar, wrapTable);

  const readSheetCurrent = () => {
    const sh = wb.Sheets[sheetsNames[idxSheet]];
    const raw = XLSX.utils.sheet_to_json(sh, { header: 1, raw: false, defval: '' });
    return normalizeSpreadsheetSheet(raw);
  };

  let model = readSheetCurrent();

  const drawTabs = () => {
    clear(tabsBar);
    tabsBar.hidden = sheetsNames.length <= 1;
    sheetsNames.forEach((name, idx) => {
      tabsBar.appendChild(h('button', {
        class: `chip${idx === idxSheet ? ' on' : ''}`, type: 'button', text: name,
        'aria-pressed': String(idx === idxSheet),
        onclick: () => {
          idxSheet = idx;
          sortColumn = null;
          sortDirection = null;
          limit = LINES_BY_SLICE;
          model = readSheetCurrent();
          drawTabs();
          drawTable();
        },
      }));
    });
  };

  const drawTable = () => {
    clear(wrapTable);
    if (!model.colonnes) {
      summary.textContent = tp('lect.empty_sheet');
      wrapTable.appendChild(h('div', { class: 'lct-state', text: tp('lect.sheet_is_empty') }));
      return;
    }
    const filtered = filterAndSortTable(model.lignes, search, sortColumn, sortDirection);
    const nbTxt = filtered.length !== model.lignes.length ? `${filtered.length} / ${model.lignes.length}` : String(filtered.length);
    summary.textContent = tp(filtered.length > 1 ? 'lect.rows_cols_many' : 'lect.rows_cols_one', { n: nbTxt, cols: model.colonnes });

    const trHead = h('tr', null, h('th', { class: 'col-num', text: '#' }));
    model.entetes.forEach((ent, c) => {
      const isActive = sortColumn === c && sortDirection;
      const fl = isActive ? (sortDirection === 'asc' ? ' ▲' : ' ▼') : '';
      const th = h('th', { class: isActive ? 'sort' : null, text: `${ent}${fl}`, title: tp('lect.sort_col') });
      th.addEventListener('click', () => {
        if (sortColumn !== c) { sortColumn = c; sortDirection = 'asc'; }
        else if (sortDirection === 'asc') sortDirection = 'desc';
        else { sortColumn = null; sortDirection = null; }
        drawTable();
      });
      trHead.appendChild(th);
    });

    const tbody = h('tbody');
    for (const l of filtered.slice(0, limit)) {
      const tr = h('tr', null, h('td', { class: 'col-num', text: String(l.num) }));
      for (const val of l.cellules) tr.appendChild(h('td', { text: val, title: val.length > 36 ? val : null }));
      tbody.appendChild(tr);
    }
    wrapTable.appendChild(h('table', { class: 'lct-table' }, h('thead', null, trHead), tbody));

    if (filtered.length > limit) {
      wrapTable.appendChild(h('div', { class: 'lct-state' },
        h('button', {
          class: 'btn small', type: 'button',
          text: tp('lect.show_more_rows', { n: Math.min(LINES_BY_SLICE, filtered.length - limit), vu: limit, total: filtered.length }),
          onclick: () => { limit += LINES_BY_SLICE; drawTable(); },
        })));
    }
  };

  rech.addEventListener('input', () => {
    search = rech.value;
    limit = LINES_BY_SLICE;
    drawTable();
  });

  drawTabs();
  drawTable();
  return null;
}

// ==================== 4. POWERPOINT READER (.pptx via JSZip) ====================

async function mountPptx(buffer, { outils: tools, corps: body, estOuvert: isOpen, enLigne: online = false }) {
  const JSZip = await loadJsZip();
  if (!isOpen()) return null;
  const zip = await JSZip.loadAsync(buffer);
  if (!isOpen()) return null;

  const readTxt = async (filePath) => {
    const f = zip.file(filePath);
    return f ? f.async('string') : '';
  };
  const cacheMedia = new Map();
  const readMediaUrl = async (filePath) => {
    if (cacheMedia.has(filePath)) return cacheMedia.get(filePath);
    const f = zip.file(filePath);
    if (!f) return '';
    const u8 = await f.async('uint8array');
    const url = `data:${imageMimeByName(filePath)};base64,${bytesToBase64(u8)}`;
    cacheMedia.set(filePath, url);
    return url;
  };

  const presXml = await readTxt('ppt/presentation.xml');
  const presRels = await readTxt('ppt/_rels/presentation.xml.rels');
  const namesAll = Object.keys(zip.files);
  const meta = parsePptxPresentation(presXml, presRels, namesAll);

  if (!meta.slides.length) {
    clear(body).appendChild(h('div', { class: 'lct-state', text: tp('lect.no_slides') }));
    return null;
  }

  const diapos = [];
  for (const ch of meta.slides) {
    const folder = ch.split('/').slice(0, -1).join('/');
    const fileName = ch.split('/').pop();
    const pathRels = `${folder}/_rels/${fileName}.rels`;
    const [xml, relsXml] = await Promise.all([readTxt(ch), readTxt(pathRels)]);
    const rels = parseRelsXml(relsXml, folder);
    const targetNotes = Object.values(rels).find((v) => /notesSlides\/notesSlide\d+\.xml$/i.test(v)) || '';
    const notesXml = targetNotes ? await readTxt(targetNotes) : '';
    diapos.push(extractPptxSlideModel(xml, rels, { cx: meta.cx, cy: meta.cy }, notesXml));
  }
  if (!isOpen()) return null;

  let idx = 0;
  const lbl = h('span', { class: 'lct-counter' });
  const btnPrec = h('button', { class: 'btn small', type: 'button', text: tp('lect.prev_short') });
  const nextBtn = h('button', { class: 'btn small', type: 'button', text: tp('lect.next_short') });
  clear(tools).append(btnPrec, lbl, nextBtn);

  const nav = !online ? h('nav', { class: 'lct-nav', 'aria-label': tp('lect.slides_aria') },
    h('div', { class: 'lct-nav-t', text: tp('lect.slides_count', { n: diapos.length }) })) : null;
  const main = h('div', { class: 'lct-main' });
  if (nav) {
    clear(body).appendChild(h('div', { class: 'lct-split' }, nav, main));
  } else {
    clear(body).appendChild(main);
  }

  const btnNavs = nav ? diapos.map((d, i) => {
    const b = h('button', { class: 'lct-nav-item', type: 'button', onclick: () => go(i) },
      h('span', { class: 'lct-nav-num', text: `${i + 1}.` }),
      h('span', { text: d.titre || tp('lect.slide_n', { n: i + 1 }) }));
    nav.appendChild(b);
    return b;
  }) : [];

  const go = async (newItem) => {
    idx = Math.min(diapos.length - 1, Math.max(0, newItem));
    const myTurn = idx;
    lbl.textContent = `Slide ${idx + 1} / ${diapos.length}`;
    btnPrec.disabled = idx === 0;
    nextBtn.disabled = idx === diapos.length - 1;
    btnNavs.forEach((b, i) => b.classList.toggle('on', i === idx));

    const d = diapos[idx];
    const positionedAll = d.elements.length > 0 && d.elements.every((e) => !!e.cadre);
    const canvas = h('div', { class: `lct-slide-canvas${positionedAll ? '' : ' flux'}` });
    if (meta.ratio > 0.5 && meta.ratio < 3) canvas.style.aspectRatio = String(meta.ratio);

    if (!d.elements.length) {
      canvas.appendChild(h('div', { class: 'lct-state', text: tp('lect.empty_slide') }));
    }

    for (const el of d.elements) {
      const block = h('div', { class: `lct-slide-block${positionedAll && el.cadre ? ' pos' : ''} role-${el.role || 'corps'}` });
      if (positionedAll && el.cadre) {
        block.style.left = `${el.cadre.xPct}%`;
        block.style.top = `${el.cadre.yPct}%`;
        block.style.width = `${el.cadre.wPct}%`;
        block.style.maxHeight = `${Math.max(12, 100 - el.cadre.yPct)}%`;
      }
      if (el.genre === 'texte') {
        for (const p of el.paragraphes) {
          const pEl = h('div', { class: `lct-slide-p${p.puce ? ' chip-tag' : ''}`, text: p.texte });
          if (p.niveau > 0) pEl.style.marginLeft = `${p.niveau * 16}px`;
          if (p.gras && el.role === 'corps') pEl.style.fontWeight = '650';
          block.appendChild(pEl);
        }
      } else if (el.genre === 'image') {
        const url = await readMediaUrl(el.chemin);
        if (myTurn !== idx || !isOpen()) return;
        if (url) block.appendChild(h('img', { class: 'lct-slide-img', src: url, alt: '' }));
      } else if (el.genre === 'table') {
        const tb = h('table', { class: 'lct-slide-table' });
        el.rangees.forEach((r, ri) => {
          const tr = h('tr');
          for (const c of r) tr.appendChild(h(ri === 0 ? 'th' : 'td', { text: c }));
          tb.appendChild(tr);
        });
        block.appendChild(tb);
      }
      canvas.appendChild(block);
    }

    const scene = h('div', { class: 'lct-slide-scène' }, canvas);
    if (d.notes) {
      scene.appendChild(h('div', { class: 'lct-slide-notes' },
        h('div', { class: 'lct-slide-notes-t', text: tp('lect.speaker_notes') }),
        h('div', { text: d.notes })));
    }
    clear(main).appendChild(scene);
  };

  btnPrec.addEventListener('click', () => go(idx - 1));
  nextBtn.addEventListener('click', () => go(idx + 1));
  const onKeyboard = (ev) => {
    if (ev.target && ev.target.matches && ev.target.matches('input, textarea')) return;
    if (ev.key === 'ArrowLeft') { ev.preventDefault(); go(idx - 1); }
    else if (ev.key === 'ArrowRight') { ev.preventDefault(); go(idx + 1); }
  };
  const keyboardTarget = online ? body : document;
  if (online && body) body.tabIndex = 0;
  keyboardTarget.addEventListener('keydown', onKeyboard);
  await go(0);
  return () => keyboardTarget.removeEventListener('keydown', onKeyboard);
}

// ==================== 5. ODF (.odt / .odp) & EPUB & ZIP READER ====================

async function renderBlocksOdf(blocks, zip) {
  const frag = document.createDocumentFragment();
  for (const b of blocks) {
    if (b.genre === 'titre') frag.appendChild(h(`h${b.niveau}`, { text: b.texte }));
    else if (b.genre === 'paragraphe') frag.appendChild(h('p', { text: b.texte }));
    else if (b.genre === 'liste') frag.appendChild(h('ul', null, b.items.map((it) => h('li', { text: it }))));
    else if (b.genre === 'table') {
      const tb = h('table', { class: 'lct-slide-table' });
      b.rangees.forEach((r, ri) => tb.appendChild(h('tr', null, r.map((c) => h(ri === 0 ? 'th' : 'td', { text: c })))));
      frag.appendChild(tb);
    } else if (b.genre === 'image' && zip) {
      const f = zip.file(b.chemin);
      if (f) {
        const u8 = await f.async('uint8array');
        frag.appendChild(h('img', { src: `data:${imageMimeByName(b.chemin)};base64,${bytesToBase64(u8)}`, alt: '' }));
      }
    }
  }
  return frag;
}

async function mountOdf(buffer, { outils: tools, corps: body, estOuvert: isOpen }) {
  const JSZip = await loadJsZip();
  if (!isOpen()) return null;
  const zip = await JSZip.loadAsync(buffer);
  const f = zip.file('content.xml');
  if (!f) {
    clear(body).appendChild(h('div', { class: 'lct-state', text: tp('lect.odf_no_content') }));
    return null;
  }
  const xml = await f.async('string');
  const model = extractOdfModel(xml);
  if (model.type === 'slides' && model.pages.length) {
    let idx = 0;
    const lbl = h('span', { class: 'lct-counter' });
    const btnP = h('button', { class: 'btn small', type: 'button', text: '◀' });
    const btnS = h('button', { class: 'btn small', type: 'button', text: '▶' });
    clear(tools).append(btnP, lbl, btnS);
    const zone = h('div', { class: 'lct-main' });
    clear(body).appendChild(zone);
    const go = async (n) => {
      idx = Math.min(model.pages.length - 1, Math.max(0, n));
      lbl.textContent = `Slide ${idx + 1} / ${model.pages.length}`;
      const pageEl = h('article', { class: 'lct-page-doc' });
      pageEl.appendChild(await renderBlocksOdf(model.pages[idx].blocs, zip));
      clear(zone).appendChild(pageEl);
    };
    btnP.addEventListener('click', () => go(idx - 1));
    btnS.addEventListener('click', () => go(idx + 1));
    await go(0);
    return null;
  }
  const pageDoc = h('article', { class: 'lct-page-doc' });
  pageDoc.appendChild(await renderBlocksOdf(model.blocs, zip));
  clear(body).appendChild(h('div', { class: 'lct-main' }, pageDoc));
  return null;
}

async function mountEpub(buffer, { outils: tools, corps: body, estOuvert: isOpen }) {
  const JSZip = await loadJsZip();
  if (!isOpen()) return null;
  const zip = await JSZip.loadAsync(buffer);
  const contFile = zip.file('META-INF/container.xml');
  const contXml = contFile ? await contFile.async('string') : '';
  const rootfile = contXml ? (readXmlPure(contXml).enfants && (function search(n) {
    for (const e of n.enfants || []) {
      if (e.local === 'rootfile' && e.attrs['full-path']) return e.attrs['full-path'];
      const r = search(e);
      if (r) return r;
    }
    return '';
  }(readXmlPure(contXml)))) : '';

  let chapters = [];
  if (rootfile && zip.file(rootfile)) {
    const folder = rootfile.split('/').slice(0, -1).join('/');
    const opf = readXmlPure(await zip.file(rootfile).async('string'));
    const manifest = {};
    const browse = (n, fn) => { for (const e of n.enfants || []) { fn(e); browse(e, fn); } };
    browse(opf, (e) => {
      if (e.local === 'item' && e.attrs.id && e.attrs.href) {
        manifest[e.attrs.id] = resolveZipPath(folder, e.attrs.href);
      }
    });
    browse(opf, (e) => {
      if (e.local === 'itemref' && e.attrs.idref && manifest[e.attrs.idref]) {
        chapters.push(manifest[e.attrs.idref]);
      }
    });
  }
  if (!chapters.length) {
    chapters = Object.keys(zip.files).filter((n) => /\.(xhtml|html|htm)$/i.test(n)).sort();
  }
  if (!chapters.length) {
    clear(body).appendChild(h('div', { class: 'lct-state', text: tp('lect.epub_no_chapters') }));
    return null;
  }

  let idx = 0;
  const lbl = h('span', { class: 'lct-counter' });
  const btnP = h('button', { class: 'btn small', type: 'button', text: tp('lect.prev_chapter') });
  const btnS = h('button', { class: 'btn small', type: 'button', text: tp('lect.next_chapter') });
  clear(tools).append(btnP, lbl, btnS);
  const main = h('div', { class: 'lct-main' });
  clear(body).appendChild(main);

  const show = async (n) => {
    idx = Math.min(chapters.length - 1, Math.max(0, n));
    lbl.textContent = `${idx + 1} / ${chapters.length}`;
    btnP.disabled = idx === 0;
    btnS.disabled = idx === chapters.length - 1;
    const f = zip.file(chapters[idx]);
    const html = f ? await f.async('string') : '';
    clear(main).appendChild(buildDomClean(html, 'article', 'lct-page-doc'));
    main.scrollTop = 0;
  };
  btnP.addEventListener('click', () => show(idx - 1));
  btnS.addEventListener('click', () => show(idx + 1));
  await show(0);
  return null;
}

const ZIP_ENTRY_MAX = 15 * 1024 * 1024;

async function mountZip(buffer, { outils: tools, corps: body, estOuvert: isOpen }) {
  const JSZip = await loadJsZip();
  if (!isOpen()) return null;
  const zip = await JSZip.loadAsync(buffer);
  const entryList = Object.values(zip.files).filter((f) => !f.dir).sort((a, b) => a.name.localeCompare(b.name));
  clear(tools).appendChild(h('span', { class: 'lct-counter', text: tn('pieces.files', entryList.length) }));

  if (!entryList.length) {
    clear(body).appendChild(h('div', { class: 'lct-state', text: tp('lect.empty_zip') }));
    return null;
  }

  const nav = h('nav', { class: 'lct-nav', 'aria-label': tp('lect.zip_files_aria') },
    h('div', { class: 'lct-nav-t', text: tp('lect.zip_contents') }));
  const main = h('div', { class: 'lct-main' },
    h('div', { class: 'lct-state', text: tp('lect.zip_pick') }));
  clear(body).appendChild(h('div', { class: 'lct-split' }, nav, main));

  const btns = [];
  const openEntry = async (f, btn) => {
    btns.forEach((x) => x.classList.toggle('on', x === btn));
    const estimatedSize = f._data && f._data.uncompressedSize ? f._data.uncompressedSize : 0;
    if (estimatedSize > ZIP_ENTRY_MAX) {
      clear(main).appendChild(h('div', { class: 'lct-state',
        text: tp('lect.zip_too_large', { taille: readableSize(estimatedSize) }) }));
      return;
    }
    const ext = nameExtension(f.name);
    if (['png', 'jpg', 'jpeg', 'gif', 'webp', 'svg'].includes(ext)) {
      const u8 = await f.async('uint8array');
      if (u8.length > ZIP_ENTRY_MAX) return;
      clear(main).appendChild(h('div', { class: 'lct-svg-scène' },
        h('div', { class: 'lct-svg-frame' },
          h('img', { class: 'lct-svg-img', src: `data:${imageMimeByName(f.name)};base64,${bytesToBase64(u8)}`, alt: f.name }))));
      return;
    }
    const u8 = await f.async('uint8array');
    if (u8.length > ZIP_ENTRY_MAX) return;
    const sample = u8.subarray(0, 512);
    const binary = sample.some((b) => b === 0);
    if (binary) {
      clear(main).appendChild(h('div', { class: 'lct-state',
        text: tp('lect.zip_binary', { nom: f.name, taille: readableSize(u8.length) }) }));
      return;
    }
    const txt = new TextDecoder('utf-8', { fatal: false }).decode(u8);
    clear(main).appendChild(await renderBlockCode(txt.slice(0, 300000), f.name));
  };

  entryList.forEach((f) => {
    const b = h('button', { class: 'lct-nav-item', type: 'button', title: f.name },
      h('span', { text: f.name }));
    b.addEventListener('click', () => openEntry(f, b));
    btns.push(b);
    nav.appendChild(b);
  });
  if (entryList.length > 0) {
    const defaultIdx = Math.max(0, entryList.findIndex((f) => /(^|\/)readme(\.[a-z0-9]+)?$/i.test(f.name)));
    await openEntry(entryList[defaultIdx], btns[defaultIdx]);
  }
  return null;
}

// ==================== 6. CODE, DIFF, JSON, MARKDOWN & SVG ====================

async function renderBlockCode(text, fileName, forceLanguage = null, wrap = false) {
  const lines = String(text || '').replace(/\r\n?/g, '\n').split('\n');
  if (lines.length > 1 && lines[lines.length - 1] === '') lines.pop();
  const frame = h('div', { class: `lct-code-frame${wrap ? ' wrap' : ''}` });

  // Beyond 3,000 lines, direct display without heavy highlighting
  if (lines.length <= 3000) {
    try {
      const hljs = await loadHighlight();
      const joinedCode = lines.join('\n');
      const res = (forceLanguage && hljs.getLanguage(forceLanguage))
        ? hljs.highlight(joinedCode, { language: forceLanguage, ignoreIllegals: true })
        : hljs.highlightAuto(joinedCode);
      const linesHtml = res.value.split('\n');
      const tb = h('table', { class: 'lct-code-table' });
      const tbody = h('tbody');
      linesHtml.forEach((hl, i) => {
        const tdSrc = buildDomClean(hl || ' ', 'td', 'lct-code-src');
        tbody.appendChild(h('tr', null, h('td', { class: 'lct-code-ln', text: String(i + 1) }), tdSrc));
      });
      tb.appendChild(tbody);
      frame.appendChild(tb);
      return frame;
    } catch (e) { /* numbered plain text fallback */ }
  }

  const tb = h('table', { class: 'lct-code-table' });
  const tbody = h('tbody');
  lines.slice(0, 6000).forEach((l, i) => {
    tbody.appendChild(h('tr', null,
      h('td', { class: 'lct-code-ln', text: String(i + 1) }),
      h('td', { class: 'lct-code-src', text: l || ' ' })));
  });
  tb.appendChild(tbody);
  frame.appendChild(tb);
  return frame;
}

function textCopyButton(text) {
  const b = h('button', { class: 'btn small', type: 'button', text: tp('lect.copy') });
  b.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(text);
      b.textContent = tp('lect.copied');
      setTimeout(() => { b.textContent = tp('lect.copy'); }, 1600);
    } catch (e) { b.textContent = tp('lect.copy_denied'); }
  });
  return b;
}

async function mountCode(text, info, { outils: tools, corps: body }) {
  let wrap = false;
  const btnWrap = h('button', { class: 'btn small', type: 'button', text: tp('lect.word_wrap'),
    'aria-pressed': 'false' });
  const paint = async () => {
    const el = await renderBlockCode(text, info.ext, info.langage, wrap);
    clear(body).appendChild(el);
  };
  btnWrap.addEventListener('click', () => {
    wrap = !wrap;
    btnWrap.setAttribute('aria-pressed', String(wrap));
    const frame = body.querySelector('.lct-code-frame');
    if (frame) frame.classList.toggle('wrap', wrap);
  });
  const nbLines = text.split('\n').length;
  clear(tools).append(
    h('span', { class: 'lct-counter', text: tn('lect.lines', nbLines) }),
    btnWrap,
    textCopyButton(text),
  );
  await paint();
  return null;
}

function mountDiff(text, { outils: tools, corps: body }) {
  const files = parseDiff(text);
  const moreEarly = files.reduce((s, f) => s + f.ajouts, 0);
  const lessEarly = files.reduce((s, f) => s + f.retraits, 0);
  clear(tools).append(
    h('span', { class: 'lct-counter', text: `${tn('pieces.files', files.length)} · +${moreEarly} / −${lessEarly}` }),
    textCopyButton(text),
  );
  const container = h('div', { class: 'lct-main' });
  for (const f of files) {
    const tb = h('table', { class: 'lct-code-table' });
    const tbody = h('tbody');
    for (const l of f.lignes) {
      const prefix = l.type === 'add' ? '+ ' : l.type === 'del' ? '- ' : '  ';
      tbody.appendChild(h('tr', { class: `lct-diff-tr ${l.type}` },
        h('td', { class: 'lct-code-ln', text: l.ancien }),
        h('td', { class: 'lct-code-ln', text: l.nouveau }),
        h('td', { class: 'lct-code-src', text: l.type === 'hunk' || l.type === 'meta' ? l.texte : `${prefix}${l.texte}` })));
    }
    tb.appendChild(tbody);
    container.appendChild(h('section', { class: 'lct-diff-file' },
      h('div', { class: 'lct-diff-header' },
        h('span', { text: f.fichier }),
        h('span', { class: 'lct-diff-stats' },
          h('span', { class: 'lct-diff-more', text: `+${f.ajouts}` }),
          h('span', { class: 'lct-diff-less', text: `−${f.retraits}` }))),
      tb));
  }
  clear(body).appendChild(container);
  return null;
}

function buildNodeJson(key, val, depth = 0) {
  const preference = key !== null ? [h('span', { class: 'lct-json-key', text: JSON.stringify(key) }), document.createTextNode(': ')] : [];
  if (val === null) return h('div', null, ...preference, h('span', { class: 'lct-json-null', text: 'null' }));
  if (typeof val === 'boolean') return h('div', null, ...preference, h('span', { class: 'lct-json-bool', text: String(val) }));
  if (typeof val === 'number') return h('div', null, ...preference, h('span', { class: 'lct-json-num', text: String(val) }));
  if (typeof val === 'string') return h('div', null, ...preference, h('span', { class: 'lct-json-str', text: JSON.stringify(val) }));
  const isTab = Array.isArray(val);
  const entryList = isTab ? val.map((x, i) => [i, x]) : Object.entries(val);
  if (!entryList.length) {
    return h('div', null, ...preference, h('span', { class: 'lct-json-null', text: isTab ? '[]' : '{}' }));
  }
  const summary = isTab ? `[ ${tn('lect.json_items', entryList.length)} ]`
    : `{ ${tn('lect.json_keys', entryList.length)} }`;
  const det = h('details', { class: 'lct-json-node', open: depth < 2 },
    h('summary', null, ...preference, h('span', { text: summary })));
  for (const [k, v] of entryList.slice(0, 500)) {
    det.appendChild(buildNodeJson(isTab ? k : k, v, depth + 1));
  }
  if (entryList.length > 500) {
    det.appendChild(h('div', { class: 'lct-json-null', text: tp('lect.json_more', { n: entryList.length - 500 }) }));
  }
  return det;
}

async function mountJson(text, info, { outils: tools, corps: body }) {
  let payload;
  let parseError = null;
  try {
    if (info.ext === 'jsonl') {
      payload = text.split(/\r?\n/).filter((l) => l.trim()).map((l) => JSON.parse(l));
    } else {
      payload = JSON.parse(text);
    }
  } catch (e) {
    parseError = e.message;
  }
  if (parseError) return mountCode(text, { ext: 'json', langage: 'json' }, { outils: tools, corps: body });

  let rawMode = false;
  const btnMode = h('button', { class: 'btn small', type: 'button', text: tp('lect.raw_code') });
  const expandBtn = h('button', { class: 'btn small', type: 'button', text: tp('lect.expand_all') });
  const paint = async () => {
    if (rawMode) {
      btnMode.textContent = tp('lect.tree_view');
      expandBtn.hidden = true;
      clear(body).appendChild(await renderBlockCode(JSON.stringify(payload, null, 2), 'data.json', 'json'));
    } else {
      btnMode.textContent = tp('lect.raw_code');
      expandBtn.hidden = false;
      clear(body).appendChild(h('div', { class: 'lct-json-tree' }, buildNodeJson(null, payload, 0)));
    }
  };
  btnMode.addEventListener('click', () => { rawMode = !rawMode; paint(); });
  expandBtn.addEventListener('click', () => {
    const dets = [...body.querySelectorAll('.lct-json-node')];
    const open = dets.some((d) => !d.open);
    dets.forEach((d) => { d.open = open; });
    expandBtn.textContent = open ? tp('lect.collapse_all') : tp('lect.expand_all');
  });
  clear(tools).append(expandBtn, btnMode, textCopyButton(JSON.stringify(payload, null, 2)));
  await paint();
  return null;
}

async function mountSvg(buffer, text, { outils: tools, corps: body }) {
  let viewCode = false;
  let lightBackground = false;
  let zoom = 1;
  const u8 = new Uint8Array(buffer);
  const url = `data:image/svg+xml;base64,${bytesToBase64(u8)}`;

  const btnCode = h('button', { class: 'btn small', type: 'button', text: tp('lect.xml_code') });
  const backgroundBtn = h('button', { class: 'btn small', type: 'button', text: tp('lect.light_bg') });
  const lessBtn = h('button', { class: 'btn small', type: 'button', text: '−' });
  const moreBtn = h('button', { class: 'btn small', type: 'button', text: '+' });

  const paint = async () => {
    if (viewCode) {
      btnCode.textContent = tp('lect.svg_preview');
      backgroundBtn.hidden = true; lessBtn.hidden = true; moreBtn.hidden = true;
      clear(body).appendChild(await renderBlockCode(text, 'image.svg', 'xml'));
    } else {
      btnCode.textContent = tp('lect.xml_code');
      backgroundBtn.hidden = false; lessBtn.hidden = false; moreBtn.hidden = false;
      const img = h('img', { class: 'lct-svg-img', src: url, alt: tp('lect.svg_preview') });
      const mVb = /viewBox\s*=\s*["']\s*[-\d.]+\s+[-\d.]+\s+([\d.]+)\s+([\d.]+)/i.exec(text);
      const mW = /<svg[^>]*\bwidth\s*=\s*["']\s*([\d.]+)\s*(?:px)?\s*["']/i.exec(text);
      const svgWidth = mW ? Number(mW[1]) : (mVb ? Number(mVb[1]) : 560);
      if (svgWidth > 0) img.style.width = `min(100%, ${Math.max(160, Math.round(svgWidth))}px)`;
      img.style.transform = `scale(${zoom})`;
      const frame = h('div', { class: `lct-svg-frame${lightBackground ? ' clair' : ''}` }, img);
      clear(body).appendChild(h('div', { class: 'lct-svg-scène' }, frame));
    }
  };
  btnCode.addEventListener('click', () => { viewCode = !viewCode; paint(); });
  backgroundBtn.addEventListener('click', () => { lightBackground = !lightBackground; paint(); });
  lessBtn.addEventListener('click', () => { zoom = Math.max(0.25, zoom - 0.25); paint(); });
  moreBtn.addEventListener('click', () => { zoom = Math.min(4, zoom + 0.25); paint(); });

  clear(tools).append(lessBtn, moreBtn, backgroundBtn, btnCode, textCopyButton(text));
  await paint();
  return null;
}

async function mountMarkdownRich(text, { outils: tools, corps: body }) {
  let raw = false;
  const rawBtn = h('button', { class: 'btn small', type: 'button', text: tp('lect.md_source') });
  const paint = async () => {
    if (raw || !renderMarkdownFn) {
      rawBtn.textContent = tp('lect.md_rendered');
      clear(body).appendChild(await renderBlockCode(text, 'doc.md', 'markdown', true));
    } else {
      rawBtn.textContent = tp('lect.md_source');
      const art = h('article', { class: 'lct-page-doc msg-body doc-body' }, renderMarkdownFn(text));
      clear(body).appendChild(h('div', { class: 'lct-main' }, art));
    }
  };
  rawBtn.addEventListener('click', () => { raw = !raw; paint(); });
  appendAll(clear(tools), [renderMarkdownFn ? rawBtn : null, textCopyButton(text)]);
  await paint();
  return null;
}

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

  const focusBefore = document.activeElement;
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
