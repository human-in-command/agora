// @ts-check
/*
 * Odea v2 — readers-pure.js:
 * pure rules of the 100% front-end universal viewer:
 * - detection of the suitable reader according to the server type and the name's extension
 *   (PDF, Word .docx, spreadsheets .xlsx/.xls/.ods/.csv/.tsv, PowerPoint .pptx, OpenDocument
 *   .odt/.odp, EPUB, ZIP, SVG, JSON/JSONL, Diff/Patch, Markdown, Code);
 * - light XML parser without DOM to cleanly extract OOXML slides (.pptx: EMU → % geometry,
 *   shapes, lists, tables, images, notes) and OpenDocument documents (.odt / .odp);
 * - normalization, filtering and sorting of spreadsheet sheets;
 * - structured splitting of unified patches / diffs.
 *
 * No imports, neither DOM nor network: 100% testable in Node.
 */

import { tp } from './i18n-pure.js';
export const EXT_DOCX = new Set(['docx', 'docm', 'dotx', 'dotm']);
export const EXT_SPREADSHEET = new Set(['xlsx', 'xlsm', 'xlsb', 'xltx', 'xltm', 'xls', 'ods', 'fods', 'numbers', 'csv', 'tsv']);
export const EXT_PPTX = new Set(['pptx', 'pptm', 'ppsx', 'ppsm', 'potx', 'potm']);
export const EXT_ODF = new Set(['odt', 'odp']);

export const CODE_LANGUAGES = {
  py: { id: 'python', nom: 'Python' },
  pyw: { id: 'python', nom: 'Python' },
  js: { id: 'javascript', nom: 'JavaScript' },
  mjs: { id: 'javascript', nom: 'JavaScript' },
  cjs: { id: 'javascript', nom: 'JavaScript' },
  jsx: { id: 'javascript', nom: 'JSX' },
  ts: { id: 'typescript', nom: 'TypeScript' },
  tsx: { id: 'typescript', nom: 'TSX' },
  go: { id: 'go', nom: 'Go' },
  rs: { id: 'rust', nom: 'Rust' },
  java: { id: 'java', nom: 'Java' },
  kt: { id: 'kotlin', nom: 'Kotlin' },
  swift: { id: 'swift', nom: 'Swift' },
  c: { id: 'c', nom: 'C' },
  h: { id: 'c', nom: 'C/C++' },
  cpp: { id: 'cpp', nom: 'C++' },
  hpp: { id: 'cpp', nom: 'C++' },
  cs: { id: 'csharp', nom: 'C#' },
  rb: { id: 'ruby', nom: 'Ruby' },
  php: { id: 'php', nom: 'PHP' },
  sql: { id: 'sql', nom: 'SQL' },
  sh: { id: 'bash', nom: 'Shell' },
  bash: { id: 'bash', nom: 'Bash' },
  zsh: { id: 'bash', nom: 'Zsh' },
  yaml: { id: 'yaml', nom: 'YAML' },
  yml: { id: 'yaml', nom: 'YAML' },
  toml: { id: 'ini', nom: 'TOML' },
  ini: { id: 'ini', nom: 'INI' },
  cfg: { id: 'ini', nom: 'Config' },
  conf: { id: 'ini', nom: 'Config' },
  html: { id: 'xml', nom: 'HTML' },
  htm: { id: 'xml', nom: 'HTML' },
  xml: { id: 'xml', nom: 'XML' },
  vue: { id: 'xml', nom: 'Vue' },
  svelte: { id: 'xml', nom: 'Svelte' },
  css: { id: 'css', nom: 'CSS' },
  scss: { id: 'scss', nom: 'SCSS' },
  dockerfile: { id: 'dockerfile', nom: 'Dockerfile' },
  makefile: { id: 'makefile', nom: 'Makefile' },
  lua: { id: 'lua', nom: 'Lua' },
  r: { id: 'r', nom: 'R' },
};

/** Normalized lowercase extension of a file name (or a special name like `makefile`). */
export function nameExtension(name) {
  const base = String(name || '').trim().split(/[\\/]/).pop().toLowerCase();
  if (!base) return '';
  if (base === 'dockerfile' || base === 'makefile') return base;
  const idx = base.lastIndexOf('.');
  return idx > 0 && idx < base.length - 1 ? base.slice(idx + 1) : '';
}

/**
 * Determines the rich reader applicable to an attachment (`{ name, type }`), or `null` (images,
 * videos and audio keep their dedicated native readers).
 */
export function detectAttachmentReader(attachment) {
  if (!attachment) return null;
  const type = String(attachment.type || attachment.content_type || '').toLowerCase();
  const ext = nameExtension(attachment.name || attachment.nom);

  if (type === 'application/pdf' || (ext === 'pdf' && type === 'application/octet-stream')) {
    return { mode: 'pdf', etiquette: 'PDF', action: tp('pieces.read_pdf'), ext: 'pdf' };
  }
  if (EXT_DOCX.has(ext) && (type === 'application/zip' || type === 'application/octet-stream')) {
    return { mode: 'docx', etiquette: 'Word', action: tp('lect.read_doc'), ext };
  }
  if (EXT_PPTX.has(ext) && (type === 'application/zip' || type === 'application/octet-stream')) {
    return { mode: 'pptx', etiquette: 'PowerPoint', action: tp('lect.view_slides'), ext };
  }
  if (EXT_ODF.has(ext) && (type === 'application/zip' || type === 'application/octet-stream')) {
    const isNear = ext === 'odp';
    return { mode: 'odf', etiquette: isNear ? tp('lect.odp_label') : tp('lect.odt_label'),
      action: isNear ? tp('lect.view_slides') : tp('lect.read_doc'), ext };
  }
  if (EXT_SPREADSHEET.has(ext) && (type === 'application/zip' || type === 'text/plain' || type === 'application/octet-stream')) {
    const brief = ext === 'csv' || ext === 'tsv' ? ext.toUpperCase() : tp('lect.sheet_label');
    return { mode: 'tableur', etiquette: brief, action: tp('lect.open_sheet'), ext };
  }
  if (ext === 'epub' && (type === 'application/zip' || type === 'application/octet-stream')) {
    return { mode: 'epub', etiquette: 'EPUB', action: tp('lect.read_book'), ext };
  }
  if (type === 'application/zip') {
    return { mode: 'zip', etiquette: 'ZIP', action: tp('lect.browse_archive'), ext: ext || 'zip' };
  }
  if (type === 'text/plain') {
    if (ext === 'svg') return { mode: 'svg', etiquette: 'SVG', action: tp('lect.view_svg'), ext };
    if (ext === 'json' || ext === 'jsonl') {
      return { mode: 'json', etiquette: ext.toUpperCase(), action: tp('lect.browse_json'), ext };
    }
    if (ext === 'diff' || ext === 'patch') {
      return { mode: 'diff', etiquette: 'Diff', action: tp('lect.read_diff'), ext };
    }
    if (ext === 'md' || ext === 'markdown') {
      return { mode: 'markdown', etiquette: 'Markdown', action: tp('lect.read_large'), ext };
    }
    const languageCode = CODE_LANGUAGES[ext] || null;
    return {
      mode: 'code',
      etiquette: languageCode ? languageCode.nom : (ext ? ext.toUpperCase() : tp('pieces.kind_text')),
      action: tp('lect.read_large'),
      ext,
      langage: languageCode ? languageCode.id : null,
    };
  }
  return null;
}

// -- Spreadsheet (SheetJS / CSV / TSV) -----------------------------------------

/** `0` → `'A'`, `25` → `'Z'`, `26` → `'AA'`. */
export function spreadsheetColumnName(index) {
  let n = Math.max(0, Math.floor(Number(index) || 0));
  let s = '';
  while (n >= 0) {
    s = String.fromCharCode(65 + (n % 26)) + s;
    n = Math.floor(n / 26) - 1;
  }
  return s;
}

/**
 * Normalizes a 2D array of cells (from `sheet_to_json(..., { header: 1 })`) into `{
 * colonnes, entetes, lignes }` where each line carries `{ num, cellules }`.
 */
export function normalizeSpreadsheetSheet(raw, maxColonnes = 100) {
  const rows = Array.isArray(raw) ? raw : [];
  let columnCount = 0;
  for (const r of rows) {
    if (Array.isArray(r) && r.length > columnCount) columnCount = r.length;
  }
  columnCount = Math.min(maxColonnes, columnCount);
  if (columnCount === 0 || rows.length === 0) {
    return { colonnes: 0, entetes: [], lignes: [] };
  }
  const firstOne = Array.isArray(rows[0]) ? rows[0] : [];
  const hasHeader = rows.length > 1 && firstOne.some((v) => v !== null && v !== undefined && String(v).trim() !== '');
  const headers = Array.from({ length: columnCount }, (_, c) => {
    const letter = spreadsheetColumnName(c);
    const name = hasHeader && firstOne[c] != null ? String(firstOne[c]).trim() : '';
    return name ? `${letter} · ${name}` : letter;
  });
  const departure = hasHeader ? 1 : 0;
  const lines = [];
  for (let i = departure; i < rows.length; i += 1) {
    const r = Array.isArray(rows[i]) ? rows[i] : [];
    const cells = Array.from({ length: columnCount }, (_, c) => (r[c] == null ? '' : String(r[c])));
    if (cells.every((v) => v === '')) continue;
    lines.push({ num: i + 1, cellules: cells });
  }
  return { colonnes: columnCount, entetes: headers, lignes: lines };
}

function cellCount(val) {
  const s = String(val == null ? '' : val).trim().replace(/\s+/g, '').replace(',', '.');
  if (!s || !/^[-+]?\d+(\.\d+)?$/.test(s)) return NaN;
  return Number(s);
}

/** Full-text filter and sort by column (`sortDirection`: `'asc'` | `'desc'` | `null`). */
export function filterAndSortTable(lines, search = '', sortColumn = null, sortDirection = null) {
  const q = String(search || '').trim().toLowerCase();
  let res = Array.isArray(lines) ? lines : [];
  if (q) {
    res = res.filter((l) => l.cellules.some((c) => c.toLowerCase().includes(q)));
  } else {
    res = [...res];
  }
  if (sortColumn !== null && sortColumn !== undefined && (sortDirection === 'asc' || sortDirection === 'desc')) {
    const factor = sortDirection === 'desc' ? -1 : 1;
    res.sort((a, b) => {
      const va = a.cellules[sortColumn] ?? '';
      const vb = b.cellules[sortColumn] ?? '';
      if (va === '' && vb === '') return a.num - b.num;
      if (va === '') return 1;
      if (vb === '') return -1;
      const notAvailable = cellCount(va);
      const count = cellCount(vb);
      if (!Number.isNaN(notAvailable) && !Number.isNaN(count)) return (notAvailable - count) * factor || (a.num - b.num);
      return va.localeCompare(vb, 'fr', { numeric: true, sensitivity: 'base' }) * factor || (a.num - b.num);
    });
  }
  return res;
}

// -- Unified Diff / Patch -------------------------------------------------------

export function parseDiff(text) {
  const rawLines = String(text || '').replace(/\r\n?/g, '\n').split('\n');
  const files = [];
  let current = null;
  let anchorRef = 0;
  let newOne = 0;

  const ensure = (name = tp('lect.diff_default')) => {
    if (!current) {
      current = { fichier: name.trim(), ajouts: 0, retraits: 0, lignes: [] };
      files.push(current);
    }
    return current;
  };

  for (const l of rawLines) {
    if (l.startsWith('diff --git ')) {
      const m = /^diff --git a\/(.+?) b\/(.+)$/.exec(l);
      current = { fichier: m ? m[2] : l.slice(11), ajouts: 0, retraits: 0, lignes: [] };
      files.push(current);
      continue;
    }
    if (l.startsWith('--- ') || l.startsWith('+++ ')) {
      if (l.startsWith('+++ ')) {
        const name = l.slice(4).replace(/^[ab]\//, '').split('\t')[0].trim();
        if (!current) ensure(name);
        else if (name && name !== '/dev/null') current.fichier = name;
      }
      ensure().lignes.push({ type: 'meta', ancien: '', nouveau: '', texte: l });
      continue;
    }
    const h = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@(.*)$/.exec(l);
    if (h) {
      anchorRef = Number(h[1]);
      newOne = Number(h[2]);
      ensure().lignes.push({ type: 'hunk', ancien: '…', nouveau: '…', texte: l });
      continue;
    }
    if (!current && !l.trim()) continue;
    if (l.startsWith('+')) {
      const f = ensure();
      f.ajouts += 1;
      f.lignes.push({ type: 'add', ancien: '', nouveau: newOne ? String(newOne++) : '+', texte: l.slice(1) });
    } else if (l.startsWith('-')) {
      const f = ensure();
      f.retraits += 1;
      f.lignes.push({ type: 'del', ancien: anchorRef ? String(anchorRef++) : '−', nouveau: '', texte: l.slice(1) });
    } else if (l.startsWith(' ') || current) {
      ensure().lignes.push({
        type: 'ctx',
        ancien: anchorRef ? String(anchorRef++) : '',
        nouveau: newOne ? String(newOne++) : '',
        texte: l.startsWith(' ') ? l.slice(1) : l,
      });
    }
  }
  return files;
}

// -- Pure XML parser (OOXML .pptx & OpenDocument .odt / .odp) -------------------

export function decodeXmlEntities(s) {
  return String(s || '').replace(/&(#x[0-9a-fA-F]+|#\d+|amp|lt|gt|quot|apos);/g, (_, e) => {
    if (e === 'amp') return '&';
    if (e === 'lt') return '<';
    if (e === 'gt') return '>';
    if (e === 'quot') return '"';
    if (e === 'apos') return "'";
    const code = e.startsWith('#x') ? parseInt(e.slice(2), 16) : parseInt(e.slice(1), 10);
    return Number.isFinite(code) && code > 0 ? String.fromCodePoint(code) : '';
  });
}

function localName(tag) {
  const idx = tag.indexOf(':');
  return idx >= 0 ? tag.slice(idx + 1) : tag;
}

function readXmlAttributes(raw) {
  const attrs = {};
  const re = /([\w:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')/g;
  let m;
  while ((m = re.exec(raw))) {
    const key = m[1];
    const val = decodeXmlEntities(m[2] !== undefined ? m[2] : m[3]);
    attrs[key] = val;
    attrs[localName(key)] = val;
  }
  return attrs;
}

/** Light and deterministic XML tree parser (ignores comments, PIs and DOCTYPE). */
export function readXmlPure(xml) {
  const src = String(xml || '');
  const root = { tag: '#racine', local: '#racine', attrs: {}, enfants: [] };
  const stack = [root];
  const re = /<!\[CDATA\[([\s\S]*?)\]\]>|<!--[\s\S]*?-->|<\?[\s\S]*?\?>|<![^>]*>|<\/([\w:-]+)\s*>|<([\w:-]+)([^>]*?)(\/?)>/g;
  let cursor = 0;
  let m;

  while ((m = re.exec(src))) {
    if (m.index > cursor) {
      const txt = decodeXmlEntities(src.slice(cursor, m.index));
      if (txt) stack[stack.length - 1].enfants.push({ texte: txt });
    }
    cursor = re.lastIndex;
    if (m[1] !== undefined) {
      if (m[1]) stack[stack.length - 1].enfants.push({ texte: m[1] });
    } else if (m[2] !== undefined) {
      const close = localName(m[2]);
      for (let i = stack.length - 1; i >= 1; i -= 1) {
        if (stack[i].local === close) {
          stack.length = i;
          break;
        }
      }
    } else if (m[3] !== undefined) {
      const node = {
        tag: m[3],
        local: localName(m[3]),
        attrs: readXmlAttributes(m[4] || ''),
        enfants: [],
      };
      stack[stack.length - 1].enfants.push(node);
      if (!m[5]) stack.push(node);
    }
  }
  if (cursor < src.length) {
    const remainder = decodeXmlEntities(src.slice(cursor));
    if (remainder) stack[stack.length - 1].enfants.push({ texte: remainder });
  }
  return root;
}

function childrenByName(node, local) {
  return (node && node.enfants ? node.enfants : []).filter((x) => x.local === local);
}
function firstByName(node, local) {
  return childrenByName(node, local)[0] || null;
}
function allByName(node, local, acc = []) {
  if (!node || !node.enfants) return acc;
  for (const e of node.enfants) {
    if (e.local === local) acc.push(e);
    if (e.enfants) allByName(e, local, acc);
  }
  return acc;
}
function nodeText(node) {
  if (!node) return '';
  if (node.texte !== undefined) return node.texte;
  return (node.enfants || []).map(nodeText).join('');
}

/** Normalizes a relative OOXML path (`../media/image1.png` from `ppt/slides`). */
export function resolveZipPath(baseFolder, target) {
  const br = String(target || '').trim().replace(/^\/+/, '');
  if (!br || /^https?:|^mailto:/i.test(br)) return '';
  if (!target.startsWith('.') && br.startsWith('ppt/')) return br;
  const shares = (baseFolder ? `${baseFolder}/${br}` : br).split('/');
  const out = [];
  for (const p of shares) {
    if (!p || p === '.') continue;
    if (p === '..') out.pop();
    else out.push(p);
  }
  return out.join('/');
}

/** Reads an OOXML `.rels` file and returns `{ [rId]: normalizedZipPath }`. */
export function parseRelsXml(relsXml, baseFolder = 'ppt/slides') {
  const tree = readXmlPure(relsXml);
  const map = {};
  for (const rel of allByName(tree, 'Relationship')) {
    const id = rel.attrs.Id;
    const target = rel.attrs.Target;
    if (id && target && rel.attrs.TargetMode !== 'External') {
      map[id] = resolveZipPath(baseFolder, target);
    }
  }
  return map;
}

/** Determines the real order of the slides and the EMU canvas size from `presentation.xml`. */
export function parsePptxPresentation(presentationXml, presentationRelsXml, allNames = []) {
  const tree = readXmlPure(presentationXml);
  const rels = parseRelsXml(presentationRelsXml, 'ppt');
  const sldSz = allByName(tree, 'sldSz')[0];
  const cx = Number(sldSz && sldSz.attrs.cx) || 9144000;
  const cy = Number(sldSz && sldSz.attrs.cy) || 5143500;

  const paths = [];
  for (const sldId of allByName(tree, 'sldId')) {
    const rid = sldId.attrs['r:id'] || sldId.attrs.id;
    if (rid && rels[rid]) paths.push(rels[rid]);
  }
  if (!paths.length) {
    const backup = allNames
      .filter((n) => /^ppt\/slides\/slide\d+\.xml$/i.test(n))
      .sort((a, b) => a.localeCompare(b, 'en', { numeric: true }));
    paths.push(...backup);
  }
  return { cx, cy, ratio: cx / cy, slides: paths };
}

function extractEmuFrame(node, cxSum, cySum) {
  const xfrm = allByName(node, 'xfrm')[0];
  if (!xfrm) return null;
  const off = firstByName(xfrm, 'off');
  const ext = firstByName(xfrm, 'ext');
  if (!off || !ext) return null;
  const x = Number(off.attrs.x);
  const y = Number(off.attrs.y);
  const w = Number(ext.attrs.cx);
  const h = Number(ext.attrs.cy);
  if (!(w > 0 && h > 0) || Number.isNaN(x) || Number.isNaN(y)) return null;
  const clamp = (v) => Math.max(0, Math.min(100, Math.round(v * 100) / 100));
  return {
    xPct: clamp((x / cxSum) * 100),
    yPct: clamp((y / cySum) * 100),
    wPct: Math.max(4, clamp((w / cxSum) * 100)),
    hPct: Math.max(4, clamp((h / cySum) * 100)),
  };
}

function extractOoxmlParagraphs(container) {
  const paragraphList = [];
  for (const p of childrenByName(container, 'p')) {
    const pPr = firstByName(p, 'pPr');
    const tier = Number(pPr && pPr.attrs.lvl) || 0;
    const withoutChip = !!(pPr && firstByName(pPr, 'buNone'));
    const hasExplicitBullet = !!(pPr && (firstByName(pPr, 'buChar') || firstByName(pPr, 'buAutoNum')));
    const chunkList = [];
    let bold = false;
    let sizePt = null;
    for (const enf of p.enfants || []) {
      if (enf.local === 'r' || enf.local === 'fld') {
        const rPr = firstByName(enf, 'rPr');
        if (rPr && rPr.attrs.b === '1') bold = true;
        if (rPr && rPr.attrs.sz && !sizePt) sizePt = Math.round(Number(rPr.attrs.sz) / 100);
        const t = firstByName(enf, 't');
        if (t) chunkList.push(nodeText(t));
      } else if (enf.local === 'br') {
        chunkList.push('\n');
      }
    }
    const text = chunkList.join('').trim();
    if (text) {
      paragraphList.push({ texte: text, niveau: tier, puce: !withoutChip && (hasExplicitBullet || tier > 0), gras: bold, taillePt: sizePt });
    }
  }
  return paragraphList;
}

/**
 * Extracts the structured model of a `.pptx` slide: `{ titre, elements, notes }` where each
 * element is `texte`, `image` or `table`.
 */
export function extractPptxSlideModel(slideXml, relsMap = {}, dims = { cx: 9144000, cy: 5143500 }, notesXml = '') {
  const tree = readXmlPure(slideXml);
  const spTree = allByName(tree, 'spTree')[0] || tree;
  const elementList = [];
  let title = '';

  for (const enf of spTree.enfants || []) {
    if (enf.local === 'sp') {
      const txBody = firstByName(enf, 'txBody');
      if (!txBody) continue;
      const ph = allByName(firstByName(enf, 'nvSpPr') || enf, 'ph')[0];
      const placeholderType = ph ? (ph.attrs.type || '') : '';
      const isTitle = placeholderType === 'title' || placeholderType === 'ctrTitle';
      const isSubtitle = placeholderType === 'subTitle';
      const paragraphs = extractOoxmlParagraphs(txBody);
      if (!paragraphs.length) continue;
      if (isTitle && !title) title = paragraphs.map((p) => p.texte).join(' ');
      elementList.push({
        genre: 'texte',
        role: isTitle ? 'titre' : isSubtitle ? 'sous-titre' : 'corps',
        cadre: extractEmuFrame(enf, dims.cx, dims.cy),
        paragraphes: paragraphs,
      });
    } else if (enf.local === 'pic') {
      const blip = allByName(enf, 'blip')[0];
      const rid = blip && (blip.attrs['r:embed'] || blip.attrs.embed);
      const filePath = rid ? relsMap[rid] : '';
      if (filePath) {
        elementList.push({
          genre: 'image',
          chemin: filePath,
          cadre: extractEmuFrame(enf, dims.cx, dims.cy),
        });
      }
    } else if (enf.local === 'graphicFrame') {
      const tbl = allByName(enf, 'tbl')[0];
      if (!tbl) continue;
      const rows = [];
      for (const tr of childrenByName(tbl, 'tr')) {
        const cells = childrenByName(tr, 'tc').map((tc) => {
          const tx = firstByName(tc, 'txBody');
          return tx ? extractOoxmlParagraphs(tx).map((p) => p.texte).join('\n') : '';
        });
        rows.push(cells);
      }
      if (rows.length) {
        elementList.push({
          genre: 'table',
          cadre: extractEmuFrame(enf, dims.cx, dims.cy),
          rangees: rows,
        });
      }
    }
  }

  if (!title) {
    const firstText = elementList.find((e) => e.genre === 'texte' && e.paragraphes.length);
    if (firstText) title = firstText.paragraphes[0].texte.slice(0, 90);
  }

  let notes = '';
  if (notesXml) {
    const notesTree = readXmlPure(notesXml);
    const noteLines = [];
    for (const sp of allByName(notesTree, 'sp')) {
      const ph = allByName(sp, 'ph')[0];
      if (ph && ph.attrs.type === 'sldNum') continue;
      const tx = firstByName(sp, 'txBody');
      if (tx) {
        for (const p of extractOoxmlParagraphs(tx)) noteLines.push(p.texte);
      }
    }
    notes = noteLines.join('\n').trim();
  }

  return { titre: title, elements: elementList, notes };
}

// -- OpenDocument (.odt / .odp) ------------------------------------------------

function extractOdfContainerBlocks(container) {
  const blocks = [];
  for (const enf of container.enfants || []) {
    if (enf.local === 'h') {
      const txt = nodeText(enf).trim();
      const level = Math.min(4, Math.max(1, Number(enf.attrs['outline-level']) || 2));
      if (txt) blocks.push({ genre: 'titre', niveau: level, texte: txt });
    } else if (enf.local === 'p') {
      const imgs = allByName(enf, 'image').map((im) => im.attrs.href).filter(Boolean);
      for (const href of imgs) blocks.push({ genre: 'image', chemin: href });
      const txt = nodeText(enf).trim();
      if (txt) blocks.push({ genre: 'paragraphe', texte: txt });
    } else if (enf.local === 'list') {
      const items = allByName(enf, 'list-item').map((li) => nodeText(li).trim()).filter(Boolean);
      if (items.length) blocks.push({ genre: 'liste', items });
    } else if (enf.local === 'table') {
      const rows = childrenByName(enf, 'table-row').map((tr) =>
        childrenByName(tr, 'table-cell').map((tc) => nodeText(tc).trim()));
      if (rows.length) blocks.push({ genre: 'table', rangees: rows });
    } else if (enf.local === 'frame' || enf.local === 'section' || enf.local === 'text-box') {
      blocks.push(...extractOdfContainerBlocks(enf));
    }
  }
  return blocks;
}

/**
 * Extracts the blocks of an `.odt` (`{ type: 'texte', blocs }`) or the pages of an `.odp`
 * (`{ type: 'slides', pages: [{ titre, blocs }] }`) from `content.xml`.
 */
export function extractOdfModel(contentXmlText) {
  const tree = readXmlPure(contentXmlText);
  const near = allByName(tree, 'presentation')[0];
  if (near) {
    const pages = childrenByName(near, 'page').map((pg, idx) => {
      const blocks = extractOdfContainerBlocks(pg);
      const t = pg.attrs.name || (blocks.find((b) => b.texte) || {}).texte || `Slide ${idx + 1}`;
      return { titre: String(t).slice(0, 80), blocs: blocks };
    });
    return { type: 'slides', pages };
  }
  const officeText = allByName(tree, 'text')[0] || tree;
  return { type: 'texte', blocs: extractOdfContainerBlocks(officeText) };
}
