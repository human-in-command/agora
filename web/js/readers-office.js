/*
 * Odea v2 — the user's interface, readers-office.js:
 * rich binary/office attachment readers: PDF (PDF.js), Word (.docx via Mammoth),
 * Spreadsheets (.xlsx/.xls/.ods/.csv/.tsv via SheetJS), and PowerPoint (.pptx via JSZip +
 * pure OOXML extraction).
 *
 * Imports `readers-shared.js` and `readers-pure.js`; never imports `readers.js` or
 * `readers-text-archives.js`.
 */

import { tn, tp } from './i18n-pure.js';
import { clear, h } from './core.js';
import {
  parsePptxPresentation, nameExtension, extractPptxSlideModel, filterAndSortTable,
  normalizeSpreadsheetSheet, parseRelsXml,
} from './readers-pure.js';
import {
  buildDomClean, bytesToBase64, imageMimeByName, loadJsZip, loadMammoth, loadPdfJs,
  loadXlsx,
} from './readers-shared.js';

// ==================== 1. PDF READER (PDF.js) ====================

export async function mountPdf(buffer, { outils: tools, corps: body, estOuvert: isOpen, enLigne: online = false }) {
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
      const idx = Number(/** @type {HTMLElement} */ (e.target).dataset.page) - 1;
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

export async function mountDocx(buffer, { outils: tools, corps: body, estOuvert: isOpen, enLigne: online = false }) {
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

export async function mountSpreadsheet(buffer, fileName, { outils: tools, corps: body, estOuvert: isOpen }) {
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

export async function mountPptx(buffer, { outils: tools, corps: body, estOuvert: isOpen, enLigne: online = false }) {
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
