// @ts-check
// Parsing of the Markdown blocks of messages. Pure: no imports, neither DOM nor network.
// `parseBlocks(lignes)` returns the tree of blocks of a chunk outside code fences;
// messages.js (renderBlocks) turns it into nodes. Blocks:
//   { type: 'para', text }                    lines stitched with a space
//   { type: 'heading', level, text }          `#` to `###`
//   { type: 'hr' }                            `---`, `***`, `___`
//   { type: 'table', head, aligns, rows }     GFM
//   { type: 'quote', children }               `> ` on each line, recursive
//   { type: 'list', ordered, start, items }   items: { text, children: [list] }
// A single line break is not a line end (CommonMark): in a paragraph, a quote or a list
// item, the next line extends the text as long as it does not open another block ("lazy"
// continuation).

/**
 * @typedef {object} MarkdownChunk
 * @property {string} type
 * @property {string[]} [lines]
 * @property {(string|null)} [language]
 * @property {string} [content]
 *
 * @typedef {object} MarkdownListItem
 * @property {string} text
 * @property {MarkdownBlock[]} children
 *
 * @typedef {object} MarkdownBlock
 * @property {string} type
 * @property {string} [text]
 * @property {number} [level]
 * @property {string[]} [head]
 * @property {string[]} [aligns]
 * @property {string[][]} [rows]
 * @property {MarkdownBlock[]} [children]
 * @property {boolean} [ordered]
 * @property {number} [start]
 * @property {MarkdownListItem[]} [items]
 *
 * @typedef {object} HeadingParts
 * @property {number} level
 * @property {string} text
 *
 * @typedef {object} ListItemParts
 * @property {number} indent
 * @property {boolean} ordered
 * @property {number} num
 * @property {string} text
 *
 * @typedef {object} TableStart
 * @property {string[]} head
 * @property {string[]} aligns
 * @property {string[][]} rows
 * @property {number} next
 *
 * @typedef {object} MathBlock
 * @property {string} content
 * @property {number} end
 */

/**
 * A `## ` heading (1 to 3 hashes, non-empty content): { level, text } or null. `#35` without
 * a space is not one.
 */
function readTitle(line) {
  const m = /^(#{1,3}) +(.+)$/.exec(line);
  return m ? { level: m[1].length, text: m[2] } : null;
}

/**
 * Separator: `---`, `***` or `___` alone on its line, spaces allowed between the markers.
 * Tested before lists.
 */
export function isSeparator(line) {
  return /^ {0,3}([-*_])(?: *\1){2,} *$/.test(line);
}

/**
 * A list item: `- text`, `* text` or `12. text`, with its indentation in spaces (tab = 4);
 * null if the line is not one.
 */
export function readItem(line) {
  const m = /^(\s*)([-*]|\d+\.) +(.*)$/.exec(line);
  if (!m) return null;
  let indent = 0;
  for (const c of m[1]) indent += c === '\t' ? 4 : 1;
  return { indent, ordered: m[2] !== '-' && m[2] !== '*', num: Number(m[2]) || 0, text: m[3] };
}

/**
 * The content of a quote line (`> text`, up to three spaces before, an optional space after
 * the `>`), or null.
 */
function readQuote(line) {
  const m = /^ {0,3}> ?(.*)$/.exec(line);
  return m ? m[1] : null;
}

function splitCells(line) {
  const s = String(line).trim().replace(/^\|/, '').replace(/\|$/, '');
  const cells = [];
  let cur = '';
  for (let i = 0; i < s.length; i++) {
    if (s[i] === '\\' && s[i + 1] === '|') { cur += '|'; i++; }
    else if (s[i] === '|') { cells.push(cur.trim()); cur = ''; }
    else cur += s[i];
  }
  cells.push(cur.trim());
  return cells;
}

/**
 * Column alignment read from the separator line: 'l', 'r' or 'c' per column; null if it is
 * not one.
 */
function alignments(line) {
  if (!line || !line.includes('-')) return null;
  const out = [];
  for (const c of splitCells(line)) {
    const m = /^(:?)-+(:?)$/.exec(c.replace(/\s+/g, ''));
    if (!m) return null;
    out.push(m[1] && m[2] ? 'c' : m[2] ? 'r' : 'l');
  }
  return out.length ? out : null;
}

/**
 * A table starting at `lignes[i]`: { head, aligns, rows, next } or null.
 */
function readTable(lines, i) {
  const head = lines[i];
  if (!head || !head.trim() || !head.includes('|')) return null;
  const aligns = alignments(lines[i + 1]);
  if (!aligns) return null;
  const cols = splitCells(head);
  if (cols.length !== aligns.length) return null;
  const rowList = [];
  let j = i + 2;
  while (j < lines.length && lines[j].trim() && lines[j].includes('|')) {
    rowList.push(splitCells(lines[j]));
    j++;
  }
  return { head: cols, aligns, rows: rowList, next: j };
}

/**
 * Does the line open a block of its own (hence extends neither paragraph, quote nor item)?
 */
function opensBlock(lines, j) {
  const l = lines[j];
  return !!(readTitle(l) || isSeparator(l) || readItem(l) || readQuote(l) !== null
    || readTable(lines, j));
}

export function parseBlocks(lines) {
  const out = [];
  let buf = [];
  let stack = [];        // open lists: { bloc, indent, ordered, dernier }
  let followUpItem = false; // the previous line was an item or its continuation
  const flushParagraph = () => {
    if (!buf.length) return;
    const text = buf.join(' ').trim();
    if (text) out.push({ type: 'para', text: text });
    buf = [];
  };
  const openListing = (it) => {
    const top = stack[stack.length - 1];
    const item = { text: it.text, children: [] };
    const block = { type: 'list', ordered: it.ordered, start: it.ordered && it.num > 1 ? it.num : 1, items: [item] };
    if (top) top.dernier.children.push(block); else out.push(block);
    stack.push({ bloc: block, indent: it.indent, ordered: it.ordered, dernier: item });
  };
  const setItem = (it) => {
    while (stack.length && it.indent < stack[stack.length - 1].indent) stack.pop();
    const top = stack[stack.length - 1];
    // Another marker at the same level (bullets then numbers): sister list.
    if (top && it.indent === top.indent && it.ordered !== top.ordered) stack.pop();
    const hostName = stack[stack.length - 1];
    if (hostName && it.indent === hostName.indent && it.ordered === hostName.ordered) {
      const item = { text: it.text, children: [] };
      hostName.bloc.items.push(item);
      hostName.dernier = item;
      return;
    }
    openListing(it);
  };
  for (let j = 0; j < lines.length; j++) {
    const tbl = readTable(lines, j);
    if (tbl) {
      flushParagraph(); stack = []; followUpItem = false;
      out.push({ type: 'table', head: tbl.head, aligns: tbl.aligns, rows: tbl.rows });
      j = tbl.next - 1;
      continue;
    }
    const line = lines[j];
    if (!line.trim()) { flushParagraph(); followUpItem = false; continue; }
    const title = readTitle(line);
    if (title) {
      flushParagraph(); stack = []; followUpItem = false;
      out.push({ type: 'heading', level: title.level, text: title.text });
      continue;
    }
    if (isSeparator(line)) { flushParagraph(); stack = []; followUpItem = false; out.push({ type: 'hr' }); continue; }
    if (readQuote(line) !== null) {
      flushParagraph(); stack = []; followUpItem = false;
      // Consecutive ">" lines, plus lazy continuations (a line without ">" that extends the
      // text of the previous one).
      const inner = [];
      let k = j;
      for (; k < lines.length; k++) {
        const c = readQuote(lines[k]);
        if (c !== null) { inner.push(c); continue; }
        const previousEntry = inner[inner.length - 1];
        if (!lines[k].trim() || opensBlock(lines, k)
          || !previousEntry || !previousEntry.trim() || readTitle(previousEntry) || isSeparator(previousEntry)) break;
        inner.push(lines[k]);
      }
      out.push({ type: 'quote', children: parseBlocks(inner) });
      j = k - 1;
      continue;
    }
    const it = readItem(line);
    if (it) { flushParagraph(); setItem(it); followUpItem = true; continue; }
    if (stack.length && followUpItem) {
      // Item text broken by hand: the line extends it.
      const latest = stack[stack.length - 1].dernier;
      latest.text = (latest.text + ' ' + line.trim()).trim();
      continue;
    }
    stack = [];
    buf.push(line);
  }
  flushParagraph();
  return out;
}

/**
 * A `$$…$$` math block starting at `lines[i]`: on one line (`$$x$$`, alone on its line) or
 * several (a line starting with `$$`, up to the first ending with `$$`). Returns { content,
 * end } (end: index of the closing line), or null. A never-closed `$$` swallows nothing:
 * without a closing before an empty line, a ``` fence or the end of the text, the line stays
 * text. LaTeX itself refuses an empty line in a centered formula.
 */
function dollarsBlock(lines, i) {
  const t = lines[i].trim();
  if (!t.startsWith('$$')) return null;
  if (t.length > 2 && t.endsWith('$$')) {
    const content = t.slice(2, -2);
    return content.trim() && !content.includes('$$') ? { content, end: i } : null;
  }
  const chunkList = [t.slice(2)];
  for (let j = i + 1; j < lines.length; j++) {
    const tj = lines[j].trim();
    if (!tj || /^\s*```/.test(lines[j])) return null;
    if (tj.endsWith('$$')) {
      chunkList.push(tj.slice(0, -2));
      const content = chunkList.join('\n').replace(/^\n+|\n+$/g, '');
      return content.trim() ? { content, end: j } : null;
    }
    chunkList.push(lines[j]);
  }
  return null;
}

/**
 * Splits Markdown text into top-level chunks:
 *   - `{ type: 'blocks', lines }`           text outside fences and `$$…$$` blocks (for `parseBlocks`)
 *   - `{ type: 'fence', language, content }` a ``` fenced code block (literal content via `closingContent`)
 *   - `{ type: 'math', content }`           a `$$…$$` display math block
 */
export function parseMarkdownChunks(text) {
  const out = [];
  const lines = String(text || '').split('\n');
  let textLines = [];
  let language = null;
  let body = null;
  const flushText = () => {
    if (textLines.length) {
      out.push({ type: 'blocks', lines: textLines });
      textLines = [];
    }
  };
  const closeFence = () => {
    out.push({ type: 'fence', language, content: closingContent(body) });
    language = null;
    body = null;
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const dollars = body === null ? dollarsBlock(lines, i) : null;
    if (dollars) {
      flushText();
      out.push({ type: 'math', content: dollars.content });
      i = dollars.end;
      continue;
    }
    const m = /^(\s*)```/.exec(line);
    if (!m) {
      if (body === null) textLines.push(line); else body.push(line);
      continue;
    }
    const after = line.slice(m[0].length);
    if (body === null) { flushText(); language = after.trim(); body = []; }
    else if (after.trim()) body.push(line);  // false closing: content
    else closeFence();                       // closing: marker alone
  }
  if (body !== null) closeFence();  // never closed: to the end
  else flushText();
  return out;
}

// -- copy ----------------------------------------------------------------------------------

/**
 * The content of a ``` fence: its lines between the opening and closing ones (neither of
 * them, so neither the marker nor the language), minus the last line break. That is what the
 * block shows and what its "Copy" button copies.
 */
export function closingContent(body) {
  return body.join('\n').replace(/\n$/, '');
}

/**
 * The text of a message that "Copy the text" copies: its Markdown source as the agent wrote
 * it (`texte`, already without the agents' line of an attachment), nothing for a secret or
 * an empty text.
 */
export function textToCopy(m, text) {
  if (!m || m.secret || m.deleted) return '';
  const t = String(text == null ? '' : text);
  return t.trim() ? t : '';
}
