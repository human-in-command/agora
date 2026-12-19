/*
 * Odea v2 — messages-markdown.js:
 * Markdown block and inline renderer, GFM tables, safe http(s)/mailto links and images,
 * inline `$...$` math detection, and Odea reference links (`[[thread:N]]`, `[[msg:T/M]]`,
 * backtick object refs). Instantiated per `messages.js` module so KaTeX/refs stay isolated.
 *
 * Native ES module, no build tool; wired by messages.js.
 */

import { copyButton, h } from './core.js';
import { tp } from './i18n-pure.js';
import { parseBlocks, parseMarkdownChunks } from './markdown-pure.js';
import { innerPath } from './paths-pure.js';
import { renderRefText, resolveInlineCodeRef, splitRefs } from './refs-pure.js';

const LINK_SCHEMA = /^(https?:\/\/|mailto:)/i;
const SCHEMA_IMAGE = /^https?:\/\//i;

/**
 * Does the `$...$` pair found in `s` (content, index of the opening one, index just after the
 * closing one) trigger a math rendering?
 */
function validMathPair(s, content, open, afterClose) {
  if (!content) return false;
  if (/\s/.test(content[0]) || /\s/.test(content[content.length - 1])) return false;
  if (s[open - 1] === '$' || s[afterClose] === '$') return false;
  if (afterClose < s.length && /[0-9]/.test(s[afterClose])) return false;
  return true;
}

/**
 * The URL of a Markdown link, normalized by the browser parser (quotes and special
 * characters encoded), if its scheme is allowed; else null.
 */
function linkUrl(raw) {
  if (!LINK_SCHEMA.test(raw)) return null;
  let u;
  try { u = new URL(raw); } catch (e) { return null; }
  return ['http:', 'https:', 'mailto:'].includes(u.protocol) ? u.href : null;
}

/**
 * The URL of a Markdown image, same normalization as `linkUrl`, bounded to http(s); else null.
 */
function urlImage(raw) {
  if (!SCHEMA_IMAGE.test(raw)) return null;
  let u;
  try { u = new URL(raw); } catch (e) { return null; }
  return ['http:', 'https:'].includes(u.protocol) ? u.href : null;
}

function refLinkEl(seg) {
  const attrs = { class: 'ref-link', href: seg.ref.path, text: seg.text };
  if (seg.ref.title && seg.ref.title !== seg.text) attrs.title = seg.ref.title;
  return h('a', attrs);
}

/**
 * Builds the Markdown and Odea-reference rendering functions bound to a `messages.js`
 * instance's refs store, KaTeX callbacks, and wide-block ResizeObserver.
 */
export function createMarkdownEngine({ resolvedRefs, mathEl, waitingInMaths, observeWideBlock }) {
  /**
   * Plain text -> nodes where resolved Odea references (`[[thread:635]]`, `[[msg:635/5913]]`,
   * `msg 5913`...) are links displaying their thread/document title (and author/time for messages).
   * Unresolved, inaccessible or thread-mismatched references stay plain text (refs-pure.js).
   * `withoutLink`: inside a link, text stays text.
   */
  function refNodes(text, withoutLink) {
    const out = [];
    for (const seg of splitRefs(text, resolvedRefs)) {
      if (seg.ref && !withoutLink) {
        out.push(refLinkEl(seg));
      } else {
        out.push(document.createTextNode(seg.text));
      }
    }
    return out;
  }

  /** Plain readable text with resolved Odea references expanded to their labels (for aria-label, title). */
  function refPlainText(text) {
    return renderRefText(text, resolvedRefs);
  }

  function lines(s, withoutLink) {
    const out = [];
    s.split('\n').forEach((l, i) => { if (i) out.push(h('br')); out.push(...refNodes(l, withoutLink)); });
    return out;
  }

  function inline(s, withoutLink) {
    const nodes = [];
    // Bold before italic: `**x**` must not be eaten as two `*x*`. Italic only recognizes the
    // asterisk, never the underscore, which ate snake_case identifiers. Bold and italic can
    // contain inline code, even with an asterisk inside (**`parcourir`**).
    const re = /(`[^`\n]+`|\*\*(?:[^*`\n]|`[^`\n]*`|`(?![^`\n]*`))+\*\*|\*(?:[^*`\n]|`[^`\n]*`|`(?![^`\n]*`))+\*|\$[^$\n]+\$|!?\[[^[\]\n]+\]\((?:[^()\s]|\([^()\s]*\))+\))/g;
    let last = 0, m;
    while ((m = re.exec(s))) {
      const tok = m[0];
      let node;
      if (tok[0] === '`') {
        const content = tok.slice(1, -1);
        const refSeg = !withoutLink ? resolveInlineCodeRef(content, resolvedRefs) : null;
        node = refSeg ? refLinkEl(refSeg) : h('code', { text: content });
      }
      else if (tok.slice(0, 2) === '**') node = h('strong', null, inline(tok.slice(2, -2), withoutLink));
      else if (tok[0] === '*') node = h('em', null, inline(tok.slice(1, -1), withoutLink));
      else if (tok[0] === '!') {
        const body = tok.slice(1);
        const end = body.indexOf('](');
        const url = urlImage(body.slice(end + 2, -1));
        if (!url) {
          re.lastIndex = m.index + 1;
          continue;
        }
        node = h('img', { class: 'msg-img', src: url, alt: body.slice(1, end), loading: 'lazy' });
      }
      else if (tok[0] === '[') {
        const end = tok.indexOf('](');
        const url = !withoutLink ? linkUrl(tok.slice(end + 2, -1)) : null;
        if (!url) {
          re.lastIndex = m.index + 1;
          continue;
        }
        // A link to this instance stays in the app: a new tab would open one more
        // window of the installed application.
        const own = innerPath(url, globalThis.location?.origin) !== null;
        node = h('a', { href: url, target: own ? null : '_blank', rel: 'noopener noreferrer' },
          inline(tok.slice(1, end), true));
      }
      else {
        const content = tok.slice(1, -1);
        node = validMathPair(s, content, m.index, m.index + tok.length)
          ? (mathEl(content, false) || waitingInMaths(content, false)) : null;
        if (!node) {
          re.lastIndex = m.index + 1;
          continue;
        }
      }
      if (m.index > last) nodes.push(lines(s.slice(last, m.index), withoutLink));
      nodes.push(node);
      last = m.index + tok.length;
    }
    if (last < s.length) nodes.push(lines(s.slice(last), withoutLink));
    return nodes;
  }

  /**
   * The table: header, body, column alignment; each cell goes through `inline`.
   * `.table-wrap` makes the table alone scroll on mobile, never the page.
   */
  function tableEl(t) {
    const long = t.head.map((_, k) => t.rows.some((r) => (r[k] || '').length > 40));
    const cell = (tagName, txt, a, k) => {
      const cls = [a && a !== 'l' ? `ta-${a}` : '', tagName === 'td' && long[k] ? 'col-long' : '']
        .filter(Boolean).join(' ');
      return h(tagName, { class: cls || null }, inline(txt));
    };
    const wrap = h('div', { class: 'table-wrap' },
      h('table', null,
        h('thead', null, h('tr', null, t.head.map((c, k) => cell('th', c, t.aligns[k], k)))),
        h('tbody', null, t.rows.map((r) => h('tr', null,
          t.head.map((_, k) => cell('td', k < r.length ? r[k] : '', t.aligns[k], k)))))));
    if (observeWideBlock) observeWideBlock(wrap);
    return wrap;
  }

  function listEl(l) {
    return h(l.ordered ? 'ol' : 'ul', l.ordered && l.start > 1 ? { start: l.start } : null,
      l.items.map((it) => h('li', null, inline(it.text), it.children.map(listEl))));
  }

  function blockEl(b) {
    switch (b.type) {
      case 'heading': return h('h' + b.level, null, inline(b.text));
      case 'hr': return h('hr');
      case 'table': return tableEl(b);
      case 'quote': return h('blockquote', null, b.children.map(blockEl));
      case 'list': return listEl(b);
      default: return h('p', null, inline(b.text));
    }
  }

  function renderBlocks(chunkLines, out) {
    for (const b of parseBlocks(chunkLines)) out.push(blockEl(b));
  }

  /**
   * Agent text -> nodes: paragraphs, `#` headings, bulleted and numbered lists, ```code```
   * blocks (including ```math``` and ```mermaid```), tables, $$...$$ blocks, `code`, **bold**,
   * [text](url) links, ![alt](url) images over http(s) and inline $maths$.
   */
  function renderText(text) {
    const out = [];
    for (const chunk of /** @type {Array<{ type: 'blocks', lines: string[] } | { type: 'math', content: string } | { type: 'code', language: string, content: string }>} */ (parseMarkdownChunks(text))) {
      if (chunk.type === 'blocks') {
        renderBlocks(chunk.lines, out);
        continue;
      }
      if (chunk.type === 'math') {
        out.push(mathEl(chunk.content, true) || waitingInMaths(chunk.content, true)
          || h('pre', null, h('code', { text: chunk.content })));
        continue;
      }
      const { language: langTag, content } = chunk;
      if (langTag === 'math') {
        const el = content.trim()
          ? (mathEl(content, true) || waitingInMaths(content, true)) : null;
        out.push(el || h('pre', null, h('code', { text: content })));
        continue;
      }
      if (langTag === 'mermaid') {
        out.push(content.trim()
          ? h('div', { class: 'mermaid-block', dataset: { mcode: content } },
            h('pre', null, h('code', { text: content })))
          : h('pre', null, h('code', { text: content })));
        continue;
      }
      out.push(h('div', { class: 'code-block' }, h('pre', null, h('code', { text: content })),
        copyButton(() => content, tp('msg.copy_block'))));
    }
    return out;
  }

  /**
   * Inline Markdown only (bold, italic, code, links, images, $maths$): the caption of a block,
   * a one-line text without block structure.
   */
  function renderInline(text) {
    return inline(String(text || ''));
  }

  return { renderText, renderInline, refNodes, refPlainText };
}
