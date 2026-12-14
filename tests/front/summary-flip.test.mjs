// Pure unit tests for summary-flip-pure.js (GH #42):
// eligibility rules for long agent messages with a summary (> 1,500 characters, 2,500 from
// the desktop breakpoint of 900 px: GH #406), session-scoped flip state persistence, keyboard
// triggers, SW registration, CSS reduced-motion rules, and FR/EN i18n parity. Then, at the end
// of the file, the card itself unfolded in a fake DOM: the lazy renderings asked for at
// unfolding, and the form a message takes at the width of the window.
//
// COMMAND (from the repository root):
//   node --test tests/front/summary-flip.test.mjs

import { after, describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import {
  SUMMARY_FLIP_THRESHOLD,
  SUMMARY_FLIP_DESKTOP_THRESHOLD,
  SUMMARY_FLIP_DESKTOP_MIN_WIDTH,
  SUMMARY_FLIP_STORAGE_KEY,
  SUMMARY_FLIP_MAX_STORED,
  charLength,
  isAddressedToViewer,
  summaryFlipThreshold,
  isSummaryFlipEligible,
  shouldCollapseRestoreScroll,
  shouldFlipOnKey,
  createSummaryFlipStore,
} from '../../web/js/summary-flip-pure.js';
import { setAppLanguage, tp } from '../../web/js/i18n-pure.js';

const WEB = fileURLToPath(new URL('../../web/', import.meta.url));
// The widths of a window the recette of GH #406 replays: a phone, and a desktop screen.
const PHONE_WIDTH = 390;
const DESKTOP_WIDTH = 1440;

function makeAgentMsg(overrides = {}) {
  return {
    id: 4201,
    kind: 'message',
    author: { agent_type: 'claude-code', name: 'dev-claude' },
    summary: 'Migrated the worker pool and verified backpressure.',
    content: 'a'.repeat(SUMMARY_FLIP_THRESHOLD + 1),
    ...overrides,
  };
}

function makeMemoryStorage(initial = {}) {
  const map = new Map(Object.entries(initial));
  return {
    getItem(k) { return map.has(k) ? map.get(k) : null; },
    setItem(k, v) { map.set(k, String(v)); },
    dump() { return Object.fromEntries(map.entries()); },
  };
}

describe('summary-flip-pure: charLength', () => {
  it('counts Unicode code points accurately', () => {
    assert.equal(charLength(''), 0);
    assert.equal(charLength(null), 0);
    assert.equal(charLength('abc'), 3);
    // Surrogate pair emoji counts as 1 code point (matches Go utf8.RuneCountInString)
    assert.equal(charLength('é😀a'), 3);
  });
});

describe('summary-flip-pure: isSummaryFlipEligible', () => {
  const viewer = { id: 7, login: 'operator' };

  it('accepts a normal agent message over 1,500 characters with a summary', () => {
    assert.equal(isSummaryFlipEligible(makeAgentMsg(), { viewer }), true);
  });

  it('rejects messages at or below the 1,500-character threshold', () => {
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ content: 'x'.repeat(SUMMARY_FLIP_THRESHOLD) }), { viewer }),
      false,
    );
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ content: 'Short update.' }), { viewer }),
      false,
    );
  });

  it('rejects messages without a non-empty summary', () => {
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ summary: null }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ summary: '' }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ summary: '   \n\t ' }), { viewer }), false);
  });

  it('rejects human messages even when long with a summary', () => {
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ author: { agent_type: 'human', name: 'Alex' } }), { viewer }),
      false,
    );
  });

  it('rejects questions, requests, and system messages', () => {
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ kind: 'request' }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ kind: 'system' }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ request: { open: 1 } }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ options: ['Option A'] }), { viewer }), false);
  });

  it('rejects cards addressed to the viewer', () => {
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ for_human: true }), { viewer }), false);
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ recipients: [{ user_id: 7, login: 'operator' }] }), { viewer }),
      false,
    );
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ recipients: ['operator@agora'] }), { viewer }),
      false,
    );
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ recipients: [{ agent_type: 'human' }] }), { viewer }),
      false,
    );
    // Addressed to another agent only -> still eligible
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ recipients: [{ agent_type: 'codex', handle: 'codex@host' }] }), { viewer }),
      true,
    );
  });

  it('rejects deleted, hidden, withdrawn, secret, and local optimistic messages', () => {
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ deleted: true }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ hidden: true }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ removed_at: '2026-12-08T10:00:00Z' }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ secret: { id: 1 } }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ _local: true }), { viewer }), false);
  });

  it('uses bodyText override when provided (e.g. carrier prefix stripped)', () => {
    const msg = makeAgentMsg({ content: 'a'.repeat(1600) });
    assert.equal(isSummaryFlipEligible(msg, { viewer, bodyText: 'short body' }), false);
    assert.equal(isSummaryFlipEligible(msg, { viewer, bodyText: 'b'.repeat(1501) }), true);
  });

  it('handles null/invalid inputs safely', () => {
    assert.equal(isSummaryFlipEligible(null), false);
    assert.equal(isSummaryFlipEligible({}), false);
    assert.equal(isAddressedToViewer(null, viewer), false);
  });
});

// The threshold follows the width of the window (GH #406): 2,500 characters from the desktop
// breakpoint of agora.css, 1,500 below.
describe('summary-flip-pure: threshold by width (GH #406)', () => {
  const viewer = { id: 7, login: 'operator' };
  // A message of `chars` characters, seen in a window `width` px wide.
  const at = (chars, width, overrides = {}) =>
    isSummaryFlipEligible(makeAgentMsg({ content: 'x'.repeat(chars), ...overrides }), { viewer, width });

  it('takes the desktop breakpoint of web/agora.css', () => {
    const css = readFileSync(WEB + 'agora.css', 'utf8');
    assert.match(css, new RegExp(`@media\\s*\\(min-width:\\s*${SUMMARY_FLIP_DESKTOP_MIN_WIDTH}px\\)`));
  });

  it('gives 1,500 characters below the breakpoint, 2,500 from it', () => {
    assert.equal(SUMMARY_FLIP_THRESHOLD, 1500);
    assert.equal(SUMMARY_FLIP_DESKTOP_THRESHOLD, 2500);
    assert.equal(summaryFlipThreshold(PHONE_WIDTH), 1500);
    assert.equal(summaryFlipThreshold(SUMMARY_FLIP_DESKTOP_MIN_WIDTH - 1), 1500);
    assert.equal(summaryFlipThreshold(SUMMARY_FLIP_DESKTOP_MIN_WIDTH), 2500);
    assert.equal(summaryFlipThreshold(DESKTOP_WIDTH), 2500);
  });

  it('gives the lower threshold when the width is unknown', () => {
    for (const width of [undefined, null, NaN, '1440']) {
      assert.equal(summaryFlipThreshold(width), 1500, `width ${String(width)}`);
    }
    assert.equal(isSummaryFlipEligible(makeAgentMsg(), { viewer }), true);   // 1,501 characters
  });

  it('folds at 1,501 and 2,500 characters on a phone, and shows them in full on desktop', () => {
    for (const chars of [1501, 1600, 2500]) {
      assert.equal(at(chars, PHONE_WIDTH), true, `${chars} characters on a phone`);
      assert.equal(at(chars, DESKTOP_WIDTH), false, `${chars} characters on desktop`);
    }
  });

  it('folds at 2,501 characters at every width', () => {
    assert.equal(at(2501, PHONE_WIDTH), true);
    assert.equal(at(2501, DESKTOP_WIDTH), true);
  });

  it('switches at the breakpoint: 899 px folds as a phone, 900 px as desktop', () => {
    assert.equal(at(2000, SUMMARY_FLIP_DESKTOP_MIN_WIDTH - 1), true);
    assert.equal(at(2000, SUMMARY_FLIP_DESKTOP_MIN_WIDTH), false);
  });

  it('counts code points and compares strictly at desktop width', () => {
    // A surrogate pair is one character, as the server counts (utf8.RuneCountInString).
    const emoji = (n) =>
      isSummaryFlipEligible(makeAgentMsg({ content: '😀'.repeat(n) }), { viewer, width: DESKTOP_WIDTH });
    assert.equal(emoji(2500), false);     // 2,500 characters, 5,000 UTF-16 units
    assert.equal(emoji(2501), true);
  });

  it('keeps the other conditions of the card at desktop width', () => {
    const long = (overrides) => at(2501, DESKTOP_WIDTH, overrides);
    assert.equal(long({}), true);
    assert.equal(long({ summary: null }), false);
    assert.equal(long({ summary: '   \n\t ' }), false);
    assert.equal(long({ author: { agent_type: 'human', name: 'Alex' } }), false);
    assert.equal(long({ kind: 'request' }), false);
    assert.equal(long({ kind: 'system' }), false);
    assert.equal(long({ request: { open: 1 } }), false);
    assert.equal(long({ options: ['Option A'] }), false);
    assert.equal(long({ for_human: true }), false);
    assert.equal(long({ recipients: [{ user_id: 7, login: 'operator' }] }), false);
    assert.equal(long({ recipients: [{ agent_type: 'human' }] }), false);
    assert.equal(long({ deleted: true }), false);
    assert.equal(long({ hidden: true }), false);
    assert.equal(long({ removed_at: '2026-12-08T10:00:00Z' }), false);
    assert.equal(long({ secret: { id: 1 } }), false);
    assert.equal(long({ _local: true }), false);
    // Addressed to another agent only: still a card.
    assert.equal(long({ recipients: [{ agent_type: 'codex', handle: 'codex@host' }] }), true);
  });

  it('applies the width to the visible text; an explicit threshold comes first', () => {
    const msg = makeAgentMsg({ content: 'a'.repeat(2600) });
    const seen = (width, bodyText) => isSummaryFlipEligible(msg, { viewer, width, bodyText });
    assert.equal(seen(DESKTOP_WIDTH, 'short body'), false);
    assert.equal(seen(DESKTOP_WIDTH, 'b'.repeat(2500)), false);
    assert.equal(seen(DESKTOP_WIDTH, 'b'.repeat(2501)), true);
    assert.equal(seen(PHONE_WIDTH, 'b'.repeat(1500)), false);
    assert.equal(seen(PHONE_WIDTH, 'b'.repeat(1501)), true);
    assert.equal(isSummaryFlipEligible(msg, { viewer, width: DESKTOP_WIDTH, threshold: 3000 }), false);
    assert.equal(isSummaryFlipEligible(msg, { viewer, width: PHONE_WIDTH, threshold: 2000 }), true);
  });
});

describe('summary-flip-pure: createSummaryFlipStore', () => {
  it('starts collapsed and toggles per message', () => {
    const storage = makeMemoryStorage();
    const store = createSummaryFlipStore(storage);
    assert.equal(store.isExpanded(101), false);
    assert.equal(store.toggle(101), true);
    assert.equal(store.isExpanded(101), true);
    assert.equal(store.isExpanded(202), false);
    assert.equal(store.toggle(101), false);
    assert.equal(store.isExpanded(101), false);
  });

  it('persists state across store instances sharing session storage', () => {
    const storage = makeMemoryStorage();
    const s1 = createSummaryFlipStore(storage);
    s1.setExpanded(500, true);
    s1.setExpanded(501, true);
    s1.setExpanded(500, false);

    const s2 = createSummaryFlipStore(storage);
    assert.equal(s2.isExpanded(500), false);
    assert.equal(s2.isExpanded(501), true);
    assert.equal(s2.size(), 1);
  });

  it('tolerates corrupt JSON and throwing storage', () => {
    const corrupt = makeMemoryStorage({ [SUMMARY_FLIP_STORAGE_KEY]: '{not-json' });
    const s1 = createSummaryFlipStore(corrupt);
    assert.equal(s1.size(), 0);
    assert.equal(s1.toggle(9), true);

    const broken = {
      getItem() { throw new Error('blocked'); },
      setItem() { throw new Error('quota'); },
    };
    const s2 = createSummaryFlipStore(broken);
    assert.equal(s2.toggle(12), true);
    assert.equal(s2.isExpanded(12), true);
  });

  it('bounds persisted entries to SUMMARY_FLIP_MAX_STORED', () => {
    const storage = makeMemoryStorage();
    const store = createSummaryFlipStore(storage);
    for (let i = 0; i < SUMMARY_FLIP_MAX_STORED + 25; i++) {
      store.setExpanded(i, true);
    }
    const saved = JSON.parse(storage.getItem(SUMMARY_FLIP_STORAGE_KEY));
    assert.equal(saved.length, SUMMARY_FLIP_MAX_STORED);
    assert.equal(saved[saved.length - 1], String(SUMMARY_FLIP_MAX_STORED + 24));
  });
});

describe('summary-flip-pure: shouldFlipOnKey & shouldCollapseRestoreScroll', () => {
  it('accepts Enter and Space only', () => {
    assert.equal(shouldFlipOnKey('Enter'), true);
    assert.equal(shouldFlipOnKey(' '), true);
    assert.equal(shouldFlipOnKey('Escape'), false);
    assert.equal(shouldFlipOnKey('Tab'), false);
    assert.equal(shouldFlipOnKey('a'), false);
  });

  it('requests scroll restoration only when card top scrolled above container top', () => {
    assert.equal(shouldCollapseRestoreScroll(-120, 60), true);
    assert.equal(shouldCollapseRestoreScroll(55, 60), true);
    assert.equal(shouldCollapseRestoreScroll(60, 60), false);
    assert.equal(shouldCollapseRestoreScroll(200, 60), false);
    assert.equal(shouldCollapseRestoreScroll(null, 60), false);
  });
});

describe('summary-flip wiring: SW, CSS, z-index layering, i18n (Hybrid A + C)', () => {
  it('registers summary-flip-pure.js and summary-focus-sheet.js in web/pwa/sw.js and links summary-focus.css', () => {
    const sw = readFileSync(WEB + 'pwa/sw.js', 'utf8');
    assert.ok(sw.includes("'summary-flip-pure.js'"), 'summary-flip-pure.js must be listed in sw.js MODULES');
    assert.ok(sw.includes("'summary-focus-sheet.js'"), 'summary-focus-sheet.js must be listed in sw.js MODULES');
    const html = readFileSync(WEB + 'index.html', 'utf8');
    assert.ok(html.includes('/static/css/summary-focus.css'), 'index.html must link summary-focus.css');
  });

  it('replaces 3D flip with Hybrid A+C accordion/Focus styles, honours reduced-motion, and layers Focus below viewer', () => {
    const msgCss = readFileSync(WEB + 'css/thread-messages.css', 'utf8');
    const focusCss = readFileSync(WEB + 'css/summary-focus.css', 'utf8');
    const viewerCss = readFileSync(WEB + 'css/viewer.css', 'utf8');
    assert.ok(msgCss.includes('.msg-flip-stage'), 'thread-messages.css must style .msg-flip-stage');
    assert.doesNotMatch(msgCss, /rotateY\(|perspective:/, '3D flip rules must be removed');
    assert.match(msgCss, /@media\s*\(prefers-reduced-motion:\s*reduce\)\s*\{[^}]*\.msg-acc-open/s);
    assert.match(focusCss, /\.msg-acc-bar\s*\{[^}]*position:\s*sticky/s, 'accordion bar must be sticky');
    assert.match(focusCss, /@media\s*\(prefers-reduced-motion:\s*reduce\)\s*\{[^}]*\.sfs-sheet/s);
    const sfsZ = Number((/\.sfs-veil\s*\{[^}]*z-index:\s*(\d+)/s.exec(focusCss) || [])[1]);
    const viewerZ = Number((/\.video-view\s*\{[^}]*z-index:\s*(\d+)/s.exec(viewerCss) || [])[1]);
    assert.ok(sfsZ > 0 && viewerZ > 0 && sfsZ < viewerZ,
      `Focus sheet z-index (${sfsZ}) must stay strictly below viewer z-index (${viewerZ})`);
    assert.ok(msgCss.split('\n').length <= 500, 'thread-messages.css must stay <= 500 lines');
    assert.ok(focusCss.split('\n').length <= 500, 'summary-focus.css must stay <= 500 lines');
  });

  it('provides FR and EN i18n keys for summary accordion and Focus sheet labels', () => {
    const keys = [
      'msg.summary_label',
      'msg.summary_flip_open',
      'msg.summary_flip_close',
      'msg.summary_flip_open_aria',
      'msg.summary_flip_close_aria',
      'msg.diagram_zoom_tip',
      'msg.focus_btn',
      'msg.focus_open_tip',
      'msg.focus_dialog_aria',
      'msg.focus_reply',
      'msg.focus_reply_tip',
      'msg.focus_close_aria',
      'msg.focus_close_tip',
      'msg.focus_quote_btn',
      'msg.focus_quote_tip',
      'msg.focus_quote_hint',
    ];
    for (const lang of ['fr', 'en']) {
      setAppLanguage(lang);
      for (const k of keys) {
        const val = tp(k);
        assert.ok(val && val !== k, `${lang}: missing translation for ${k}`);
      }
    }
    setAppLanguage('fr');
  });
});

// -- the card unfolded in a fake DOM -------------------------------------------------------
//
// messages.js mounted without a browser, as in the sandbox of katex-60.test.mjs. The fake
// DOM is honest enough to build a message card, to unfold it and to read what the lazy
// loaders put in the <head>. The full face of a summary card is built at unfolding, long
// after the render passes that follow the mounting of the thread: the unfolding itself
// asks for the rendering of what that face carries, and never for a bundle it has no use
// for.

const MESSAGES_JS = fileURLToPath(new URL('../../web/js/messages.js', import.meta.url));
const APP_JS = fileURLToPath(new URL('../../web/js/app.js', import.meta.url));
const MERMAID_JS = '/static/vendor/mermaid/mermaid.min.js';
const KATEX_JS = '/static/vendor/katex/katex.min.js';
const KATEX_CSS = '/static/vendor/katex/katex.min.css';

// The part of the selector syntax the message code uses: comma lists, descendant and `>`
// combinators, tag, .class, #id, [attr], [attr="value"] and :scope.
const SIMPLE_SELECTOR = /^\[([\w:-]+)(?:\s*=\s*"([^"]*)")?\s*\]|^\.([\w-]+)|^#([\w-]+)|^:scope\b|^\*|^([a-zA-Z][\w:-]*)/;

function parseCompound(text) {
  const simple = [];
  for (let i = 0; i < text.length;) {
    const m = SIMPLE_SELECTOR.exec(text.slice(i));
    if (!m) return null;
    if (m[1] !== undefined) simple.push(['attr', m[1], m[2]]);
    else if (m[3] !== undefined) simple.push(['class', m[3]]);
    else if (m[4] !== undefined) simple.push(['id', m[4]]);
    else if (m[0] === ':scope') simple.push(['scope']);
    else if (m[5] !== undefined) simple.push(['tag', m[5].toUpperCase()]);
    i += m[0].length;
  }
  return simple;
}

function parseGroup(group) {
  const steps = [];
  let depth = 0, quote = null, start = 0, combinator = null;
  const push = (end) => {
    const compound = parseCompound(group.slice(start, end).trim());
    if (!compound) return false;
    steps.push({ compound, combinator });
    return true;
  };
  for (let i = 0; i < group.length; i++) {
    const c = group[i];
    if (quote) { if (c === quote) quote = null; continue; }
    if (c === '"' || c === "'") { quote = c; continue; }
    if (c === '[') depth += 1;
    else if (c === ']') depth -= 1;
    else if (depth === 0 && /[\s>]/.test(c)) {
      if (!push(i)) return null;
      let j = i;
      while (j < group.length && /[\s>]/.test(group[j])) j += 1;
      combinator = group.slice(i, j).includes('>') ? '>' : ' ';
      start = j;
      i = j - 1;
    }
  }
  return push(group.length) ? steps : null;
}

function matchesSteps(node, steps, scope, index) {
  for (const [kind, name, value] of steps[index].compound) {
    if (kind === 'tag') { if (node.tagName !== name) return false; }
    else if (kind === 'class') { if (!node.classList.contains(name)) return false; }
    else if (kind === 'id') { if (node.getAttribute('id') !== name) return false; }
    else if (kind === 'scope') { if (node !== scope) return false; }
    else if (!node.hasAttribute(name) || (value !== undefined && node.getAttribute(name) !== value)) return false;
  }
  if (index === 0) return true;
  const child = steps[index].combinator === '>';
  for (let p = node.parentNode; p; p = p.parentNode) {
    if (matchesSteps(p, steps, scope, index - 1)) return true;
    if (child) break;
  }
  return false;
}

function matchesSelector(node, selector, scope) {
  return selector.split(',').some((group) => {
    const steps = parseGroup(group.trim());
    return !!steps && matchesSteps(node, steps, scope, steps.length - 1);
  });
}

function* descendants(node) {
  for (const child of node.childNodes) {
    yield child;
    yield* descendants(child);
  }
}

/** Reads simple well-formed markup (elements with attributes, text) into a fragment:
 *  what a <template> does with innerHTML. The faked libraries answer with little else. */
function readMarkup(doc, html, into) {
  const stack = [into];
  const re = /<!--[\s\S]*?-->|<\/[\w:-]+\s*>|<([\w:-]+)((?:\s+[\w:-]+(?:\s*=\s*(?:"[^"]*"|'[^']*'))?)*)\s*(\/?)>|([^<]+)/g;
  let m;
  while ((m = re.exec(html))) {
    if (m[0].startsWith('<!--')) continue;
    if (m[0].startsWith('</')) {
      if (stack.length > 1) stack.pop();
      continue;
    }
    if (m[1]) {
      const el = doc.createElement(m[1]);
      for (const a of m[2].matchAll(/([\w:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'))?/g)) {
        el.setAttribute(a[1], a[2] !== undefined ? a[2] : (a[3] !== undefined ? a[3] : ''));
      }
      stack[stack.length - 1].appendChild(el);
      if (!m[3]) stack.push(el);
    } else if (m[4] && stack[stack.length - 1].nodeType !== 3) {
      stack[stack.length - 1].appendChild(doc.createTextNode(m[4]));
    }
  }
}

/**
 * A node honest enough to build a message card and unfold it: a tree (fragments
 * included), attributes with the dataset seen through them, a class list, listeners kept
 * and dispatched up the ancestors, the selectors above. No layout: nothing is measured.
 */
class FakeNode {
  constructor(doc, tag) {
    this.ownerDocument = doc;
    this.tagName = tag.startsWith('#') ? tag : tag.toUpperCase();
    this.nodeType = tag === '#text' ? 3 : tag === '#document' ? 9 : tag === '#document-fragment' ? 11 : 1;
    this.childNodes = [];
    this.parentNode = null;
    this.attributes = {};
    this.listeners = new Map();
    this.data = '';                                     // a text node
    this.style = { setProperty() {}, removeProperty() {}, zoom: '' };
  }

  get isConnected() {
    let top = this;
    while (top.parentNode) top = top.parentNode;
    return top.nodeType === 9;
  }
  get className() { return this.attributes.class || ''; }
  set className(value) { this.setAttribute('class', String(value)); }
  get classList() {
    const node = this;
    const names = () => node.className.split(/\s+/).filter(Boolean);
    const write = (all) => { node.className = all.join(' '); };
    return {
      add: (...cls) => { const all = names(); write(all.concat(cls.filter((c) => !all.includes(c)))); },
      remove: (...cls) => { write(names().filter((c) => !cls.includes(c))); },
      contains: (c) => names().includes(c),
      toggle: (c, force) => {
        const all = names();
        const on = force === undefined ? !all.includes(c) : !!force;
        write(on ? all.concat(all.includes(c) ? [] : [c]) : all.filter((n) => n !== c));
        return on;
      },
    };
  }
  get id() { return this.getAttribute('id'); }
  set id(value) { this.setAttribute('id', String(value)); }
  get dataset() {
    const node = this;
    const attribute = (key) => 'data-' + String(key).replace(/[A-Z]/g, (c) => '-' + c.toLowerCase());
    return new Proxy({}, {
      get: (_target, key) => node.getAttribute(attribute(key)),
      set: (_target, key, value) => { node.setAttribute(attribute(key), String(value)); return true; },
      has: (_target, key) => node.hasAttribute(attribute(key)),
      deleteProperty: (_target, key) => { node.removeAttribute(attribute(key)); return true; },
    });
  }
  getAttribute(name) {
    const key = Object.keys(this.attributes)
      .find((k) => k === name || k.toLowerCase() === String(name).toLowerCase());
    return key === undefined ? null : this.attributes[key];
  }
  setAttribute(name, value) { this.attributes[name] = String(value); }
  removeAttribute(name) {
    for (const key of Object.keys(this.attributes)) {
      if (key === name || key.toLowerCase() === String(name).toLowerCase()) delete this.attributes[key];
    }
  }
  hasAttribute(name) { return this.getAttribute(name) !== null; }

  get textContent() {
    return this.nodeType === 3 ? this.data : this.childNodes.map((c) => c.textContent).join('');
  }
  set textContent(value) {
    this.replaceChildren();
    if (value !== null && value !== undefined && value !== '') {
      this.appendChild(this.ownerDocument.createTextNode(String(value)));
    }
  }
  get firstChild() { return this.childNodes[0] || null; }
  get nextSibling() {
    const p = this.parentNode;
    return p ? p.childNodes[p.childNodes.indexOf(this) + 1] || null : null;
  }
  get firstElementChild() { return this.childNodes.find((c) => c.nodeType === 1) || null; }
  get children() { return this.childNodes.filter((c) => c.nodeType === 1); }

  contains(node) {
    for (let n = node; n; n = n.parentNode) if (n === this) return true;
    return false;
  }
  insertBefore(node, ref) {
    if (node.nodeType === 11) {
      for (const child of [...node.childNodes]) this.insertBefore(child, ref);
      return node;
    }
    if (node === this || this.contains(node)) throw new Error('HierarchyRequestError');
    if (node.parentNode) node.parentNode.removeChild(node);
    // A reference which is not a child (a loose node of the boot): appended, as in a
    // sandbox that does not reproduce the page.
    const i = ref === null ? -1 : this.childNodes.indexOf(ref);
    if (i < 0) this.childNodes.push(node); else this.childNodes.splice(i, 0, node);
    node.parentNode = this;
    return node;
  }
  appendChild(node) { return this.insertBefore(node, null); }
  append(...nodes) {
    for (const n of nodes) this.appendChild(typeof n === 'string' ? this.ownerDocument.createTextNode(n) : n);
  }
  removeChild(node) {
    const i = this.childNodes.indexOf(node);
    if (i < 0) throw new Error('NotFoundError: not a child');
    this.childNodes.splice(i, 1);
    node.parentNode = null;
    return node;
  }
  replaceChildren(...nodes) {
    while (this.firstChild) this.removeChild(this.firstChild);
    this.append(...nodes);
  }
  // The nodes and strings of `nodes`, placed before `ref` in `parent`.
  placeBefore(parent, nodes, ref) {
    for (const n of nodes) {
      parent.insertBefore(typeof n === 'string' ? this.ownerDocument.createTextNode(n) : n, ref);
    }
  }
  after(...nodes) { if (this.parentNode) this.placeBefore(this.parentNode, nodes, this.nextSibling); }
  before(...nodes) { if (this.parentNode) this.placeBefore(this.parentNode, nodes, this); }
  replaceWith(...nodes) {
    if (!this.parentNode) return;
    this.placeBefore(this.parentNode, nodes, this);
    this.parentNode.removeChild(this);
  }
  remove() { if (this.parentNode) this.parentNode.removeChild(this); }

  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, new Set());
    this.listeners.get(type).add(fn);
  }
  removeEventListener(type, fn) { this.listeners.get(type)?.delete(fn); }
  /** An event fired on the node, which goes up to its ancestors as a click does. */
  bubble(type, extra = {}) {
    const event = {
      type, target: this, defaultPrevented: false, stopped: false,
      preventDefault() { this.defaultPrevented = true; },
      stopPropagation() { this.stopped = true; },
      ...extra,
    };
    for (let node = this; node && !event.stopped; node = node.parentNode) {
      // As in a browser: the listeners of a node are taken when the event reaches it. One
      // added while handling the event there (the end of a phase arming the next) is for
      // the next event, not this one.
      const listeners = [...(node.listeners.get(type) || [])];
      for (const fn of listeners) {
        if (node.listeners.get(type)?.has(fn)) fn.call(node, event);
      }
    }
    return event;
  }
  focus() {} select() {}

  matches(selector) { return matchesSelector(this, selector, this); }
  closest(selector) {
    for (let n = this; n; n = n.parentNode) if (matchesSelector(n, selector, n)) return n;
    return null;
  }
  querySelectorAll(selector) {
    return [...descendants(this)].filter((n) => n.nodeType === 1 && matchesSelector(n, selector, this));
  }
  querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
}

class FakeDocument extends FakeNode {
  constructor() {
    super(null, '#document');
    this.ownerDocument = this;
    this.documentElement = this.createElement('html');
    this.head = this.createElement('head');
    this.body = this.createElement('body');
    this.documentElement.append(this.head, this.body);
    FakeNode.prototype.appendChild.call(this, this.documentElement);
  }
  createElement(tag) {
    const el = new FakeNode(this, tag);
    if (tag === 'template') {
      el.content = this.createDocumentFragment();
      Object.defineProperty(el, 'innerHTML', {
        set: (html) => { el.content.replaceChildren(); readMarkup(this, html, el.content); },
      });
    }
    return el;
  }
  createElementNS(_ns, tag) { return this.createElement(tag); }
  createTextNode(data) { const n = new FakeNode(this, '#text'); n.data = String(data); return n; }
  createDocumentFragment() { return new FakeNode(this, '#document-fragment'); }
  getElementById(id) {
    for (const n of descendants(this)) if (n.nodeType === 1 && n.getAttribute('id') === String(id)) return n;
    return null;
  }
  // The static page is not reproduced: a query of the document that finds nothing gets a
  // loose node, as in the sandbox of katex-60.test.mjs, for the modules that wire its
  // controls when evaluated. The render passes search with querySelectorAll, a real one.
  querySelector(selector) {
    return this.querySelectorAll(selector)[0] || new FakeNode(this, 'div');
  }
}

// `innerWidth`, given per page by openCard, is listed for the restore alone.
const GLOBALS = ['window', 'document', 'Node', 'Element', 'DOMParser', 'addEventListener', 'matchMedia',
  'getComputedStyle', 'location', 'history', 'fetch', 'localStorage', 'CustomEvent', 'setInterval', 'innerWidth'];

/**
 * What app.js and its modules expect to find at evaluation. The start (`start()`) waits
 * for /api/ui/session: a fetch that never answers, the boot stops there, without side
 * effect. Its intervals are kept from holding the event loop, so the process ends alone.
 */
function installWorld() {
  const saved = GLOBALS.map((name) => [name, Object.getOwnPropertyDescriptor(globalThis, name)]);
  const timers = new Set();
  const nativeSetInterval = globalThis.setInterval;
  const state = { reducedMotion: true };
  globalThis.window = globalThis;
  globalThis.Node = FakeNode;
  globalThis.Element = FakeNode;
  globalThis.DOMParser = class { parseFromString(text) { return text; } };
  globalThis.addEventListener = () => {};
  globalThis.matchMedia = (query) => ({
    matches: /prefers-reduced-motion/.test(query) ? state.reducedMotion : false,
    addEventListener() {}, addListener() {},
  });
  globalThis.getComputedStyle = () => ({ getPropertyValue: () => '' });
  globalThis.location = { hash: '', pathname: '/', href: 'http://agora.test/' };
  globalThis.history = { replaceState() {}, pushState() {} };
  globalThis.fetch = () => new Promise(() => {});
  globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
  globalThis.CustomEvent = class CustomEvent {
    constructor(type, opts) { this.type = type; Object.assign(this, opts); }
  };
  globalThis.setInterval = (fn, ms, ...args) => {
    const timer = nativeSetInterval(fn, ms, ...args);
    timer.unref();
    timers.add(timer);
    return timer;
  };
  return {
    reducedMotion(on) { state.reducedMotion = on; },
    restore() {
      for (const timer of timers) clearInterval(timer);
      for (const [name, descriptor] of saved) {
        if (descriptor) Object.defineProperty(globalThis, name, descriptor);
        else delete globalThis[name];
      }
    },
  };
}

// A page: its document, and every <script> / <link> of a lazy bundle put in its <head>.
// The card is looked for from the body (a strict search), never from the document, whose
// single queries hand out loose nodes.
function newPage() {
  const page = new FakeDocument();
  const injections = [];
  const appendChild = page.head.appendChild;
  page.head.appendChild = (node) => {
    if (node.tagName === 'SCRIPT' || node.tagName === 'LINK') injections.push(node);
    return appendChild.call(page.head, node);
  };
  globalThis.document = page;
  delete globalThis.katex;
  delete globalThis.mermaid;
  return {
    page,
    body: page.body,
    injections,
    scripts: () => injections.filter((n) => n.tagName === 'SCRIPT').map((n) => n.src).sort(),
    links: () => injections.filter((n) => n.tagName === 'LINK').map((n) => n.href).sort(),
  };
}

// app.js first, once, without a query (as in the browser: the cycle app <-> core only
// resolves well from its entry point); messages.js then, a fresh instance per page: the
// bundle promises and the serialized passes live in the module.
let instances = 0;
async function mountMessages() {
  if (instances === 0) await import(APP_JS);
  return import(`${MESSAGES_JS}?page=${++instances}`);
}

// One turn of the event loop: the passes and the injections go in microtasks.
const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

// A message long enough to be a summary card (> 1,500 chars), and what its body may carry.
const PROSE = Array.from({ length: 40 }, (_, i) =>
  `Line ${i + 1}: the worker pool keeps its backpressure under load.`).join('\n\n');
const DIAGRAM = '\n\n```mermaid\nflowchart TD\n  A[Start] --> B{Backpressure?}\n  B -->|yes| C[Wait]\n  B -->|no| D[Drain]\n```\n';
const FORMULAS = '\n\nThe drain rate is $x_1 + x_2$ per tick.\n\n$$\nE = mc^2\n$$\n';
const PLAIN_BLOCKS = '\n\n```go\npool.Drain(ctx)\n```\n\n| Column | Rows |\n|---|---|\n| a | 1 |\n| b | 2 |\n\nA price: 10$ and 20$.\n';
// What the faked mermaid answers: a diagram of known size, its style attribute to replay.
const SVG = '<svg id="to-remove" viewBox="0 0 120 40" style="max-width: 120px;">'
  + '<g style="fill: red;"><rect width="10" height="10"></rect></g></svg>';
// A question its author withdrew: reduced card, body waiting for "Unfold the question".
const WITHDRAWN = {
  kind: 'request',
  removed_at: '2026-12-09T10:00:00Z',
  removal_reason: 'Replaced by a narrower question.',
};

describe('summary-flip hydration: the card unfolded in a fake DOM', () => {
  let host = null;
  after(() => { if (host) host.restore(); });

  // The card of `content`, attached to the body of a new page `width` px wide (a phone
  // unless said otherwise).
  async function openCard(content, overrides = {}, { reducedMotion = true, width = PHONE_WIDTH } = {}) {
    if (!host) host = installWorld();
    host.reducedMotion(reducedMotion);
    globalThis.innerWidth = width;      // `window` is globalThis here: what messageEl reads
    const view = newPage();
    const M = await mountMessages();
    const message = {
      id: 4201,
      thread_id: 77,
      kind: 'message',
      author: { agent_type: 'claude-code', name: 'dev-claude' },
      summary: 'Migrated the worker pool and verified backpressure.',
      created_at: '2026-12-08T10:00:00Z',
      content,
      ...overrides,
    };
    const card = M.messageEl(message, new Map());
    view.body.appendChild(card);
    return { ...view, M, message, card, flip: card.querySelector('.msg-flip') };
  }

  // The Mermaid bundle arrives on the page: `render` answers the diagram and keeps the
  // sources it was asked for.
  function mermaidArrives(view) {
    const renders = [];
    globalThis.mermaid = {
      initialize() {},
      render: async (_id, code) => { renders.push(code); return { svg: SVG }; },
    };
    view.injections.find((n) => n.tagName === 'SCRIPT' && n.src === MERMAID_JS).onload();
    return renders;
  }

  it('builds no body and downloads nothing while folded', async () => {
    const { flip, body, injections } = await openCard(PROSE + DIAGRAM + FORMULAS);
    assert.ok(flip, 'the long message is a summary card');
    assert.equal(flip.getAttribute('aria-expanded'), 'false');
    assert.equal(body.querySelector('.mermaid-block, [data-kmath]'), null, 'the body is not built');
    await settle();
    assert.deepEqual(injections, []);
  });

  it('asks for the Mermaid bundle when a card carrying a diagram is unfolded', async () => {
    const { flip, injections, scripts, links } = await openCard(PROSE + DIAGRAM);
    flip.bubble('click');            // reduced motion: the full face is in place at once
    await settle();
    assert.equal(flip.getAttribute('aria-expanded'), 'true');
    assert.ok(flip.querySelector('.mermaid-block[data-mcode]'), 'the full face carries the source');
    assert.deepEqual(scripts(), [MERMAID_JS]);
    assert.deepEqual(links(), [], 'no formula here: KaTeX is not asked for');
    assert.equal(injections.length, 1);
  });

  it('renders the diagram of the unfolded card once the bundle has arrived', async () => {
    const view = await openCard(PROSE + DIAGRAM);
    const { flip } = view;
    flip.bubble('click');
    await settle();
    const renders = mermaidArrives(view);
    await settle();
    assert.equal(renders.length, 1, 'the diagram of the full face is drawn');
    assert.ok(renders[0].startsWith('flowchart TD'), 'with the source of its block');
    const block = flip.querySelector('.mermaid-block');
    assert.equal(block.dataset.metat, 'rendu');
    assert.equal(block.querySelector('pre'), null, 'the source code is gone');
    assert.equal(block.querySelector(':scope > svg').getAttribute('viewBox'), '0 0 120 40');
  });

  it('asks for KaTeX, once, when the face carries formulas, and Mermaid never', async () => {
    const { flip, injections, scripts, links } = await openCard(PROSE + FORMULAS);
    flip.bubble('click');
    await settle();
    assert.equal(flip.querySelectorAll('[data-kmath]').length, 2, 'a block and an inline formula wait');
    // Two carriers, each one asking for the pass, then the unfolding: one load for all.
    assert.deepEqual(scripts(), [KATEX_JS]);
    assert.deepEqual(links(), [KATEX_CSS]);
    assert.equal(injections.length, 2);
  });

  it('renders the formulas of the unfolded card once KaTeX has arrived', async () => {
    const { flip, injections } = await openCard(PROSE + FORMULAS);
    flip.bubble('click');
    await settle();
    globalThis.katex = { renderToString: (src) => '<span class="katex" style="color: red">' + src + '</span>' };
    for (const n of injections) n.onload();
    await settle();
    assert.equal(flip.querySelector('[data-kmath]'), null, 'nothing waits any more');
    assert.equal(flip.querySelectorAll('.math-block').length, 1);
    assert.equal(flip.querySelectorAll('.math-inline').length, 1);
  });

  it('asks for both bundles when the face carries a diagram and formulas', async () => {
    const { flip, scripts, links } = await openCard(PROSE + DIAGRAM + FORMULAS);
    flip.bubble('click');
    await settle();
    assert.deepEqual(scripts(), [KATEX_JS, MERMAID_JS]);   // sorted: the order is no contract
    assert.deepEqual(links(), [KATEX_CSS]);
  });

  it('asks for no bundle when the face carries neither diagram nor formula', async () => {
    const { flip, injections } = await openCard(PROSE + PLAIN_BLOCKS);
    flip.bubble('click');
    await settle();
    assert.ok(flip.querySelector('.code-block'), 'the full face is in place');
    assert.equal(flip.querySelector('.mermaid-block, [data-kmath]'), null);
    assert.deepEqual(injections, [], 'nothing is downloaded');
  });

  it('never collapses on body click, collapses via sticky button, and preserves rendered diagram on re-open', async () => {
    const view = await openCard(PROSE + DIAGRAM);
    const { flip } = view;
    flip.bubble('click');
    await settle();
    const renders = mermaidArrives(view);
    await settle();
    assert.equal(renders.length, 1);

    // Clicking inside the expanded body MUST NOT collapse the message (no click trap).
    flip.querySelector('.msg-flip-full').bubble('click');
    assert.equal(flip.getAttribute('aria-expanded'), 'true', 'body click keeps accordion open');
    assert.ok(flip.querySelector('.msg-acc-bar'), 'sticky action bar is mounted');

    // Only the explicit Collapse button in the sticky bar collapses it back to summary.
    flip.querySelector('.msg-acc-collapse').bubble('click');
    assert.equal(flip.getAttribute('aria-expanded'), 'false');
    assert.equal(flip.querySelector('.mermaid-block'), null, 'the summary face is back');
    await settle();
    assert.equal(renders.length, 1, 'nothing is drawn for the summary face');
    assert.deepEqual(view.scripts(), [MERMAID_JS], 'no bundle is asked for');

    flip.bubble('click');            // unfolded again: the face kept its diagram
    assert.equal(flip.querySelector('.mermaid-block').dataset.metat, 'rendu');
    await settle();
    assert.equal(renders.length, 1, 'the rendered diagram is not drawn again');
    assert.deepEqual(view.scripts(), [MERMAID_JS], 'the bundle is not asked for twice');
  });

  it('opens the Focus sheet directly from the resting card, hydrates Mermaid, and honours 2-stage Escape', async () => {
    const view = await openCard(PROSE + DIAGRAM);
    const { flip, page, body } = view;
    const focusBtn = flip.querySelector('.msg-summary-focus');
    assert.ok(focusBtn, 'resting summary card exposes a 1-click Focus button');
    focusBtn.bubble('click');
    await settle();
    assert.equal(flip.getAttribute('aria-expanded'), 'false', 'inline accordion stays folded');
    const sheet = body.querySelector('.sfs-veil .sfs-sheet');
    assert.ok(sheet, 'Focus reading sheet is mounted on document.body');
    assert.ok(sheet.querySelector('.sfs-body.msg-body .mermaid-block[data-mcode]'), 'Focus sheet hydrates Mermaid');
    assert.deepEqual(view.scripts(), [MERMAID_JS]);

    // When viewer.js lightbox is open above the Focus sheet, 1st Escape leaves the Focus sheet open.
    page.documentElement.classList.add('video-open');
    page.bubble('keydown', { key: 'Escape' });
    assert.ok(body.querySelector('.sfs-veil'), 'Focus sheet stays open while lightbox handles 1st Escape');

    // Once the lightbox closes, 2nd Escape closes the Focus sheet cleanly.
    page.documentElement.classList.remove('video-open');
    page.bubble('keydown', { key: 'Escape' });
    assert.equal(body.querySelector('.sfs-veil'), null, '2nd Escape closes the Focus sheet');
  });

  it('renders the diagrams of a withdrawn question when it is unfolded', async () => {
    const view = await openCard(PROSE + DIAGRAM, WITHDRAWN);
    const { card, body } = view;
    assert.equal(body.querySelector('.mermaid-block'), null, 'a reduced card: the body waits');
    card.querySelector('.msg-withdrawal .msg-sys-link').bubble('click');   // "Unfold the question"
    await settle();
    assert.equal(body.querySelector('.msg.retiree'), null, 'the whole card replaced the reduced one');
    assert.equal(body.querySelectorAll('.mermaid-block[data-mcode]').length, 1);
    assert.deepEqual(view.scripts(), [MERMAID_JS], 'its diagrams are rendered from now on');
    const renders = mermaidArrives(view);
    await settle();
    assert.equal(renders.length, 1, 'the diagram of the question is drawn');
    assert.equal(body.querySelector('.mermaid-block').dataset.metat, 'rendu');
  });

  it('asks for nothing when a hidden question is shown again: it comes back reduced', async () => {
    const view = await openCard(PROSE + DIAGRAM, WITHDRAWN);
    const { body } = view;
    view.card.querySelector('.msg-retrait-masquer').bubble('click');       // "Hide"
    assert.ok(body.querySelector('.q-hidden'), 'the thin line replaced the card');
    body.querySelector('.q-hidden .msg-sys-link').bubble('click');         // "Show"
    await settle();
    assert.equal(body.querySelector('.q-hidden'), null);
    assert.ok(body.querySelector('.msg.retiree'), 'the reduced card is back');
    assert.equal(body.querySelector('.mermaid-block'), null, 'its body still waits');
    assert.deepEqual(view.injections, []);
  });

  // The form of a message with a summary follows the width of the window, read at each
  // rendering of the message (GH #406): in full, with its summary line, up to the threshold
  // of the width; a summary card beyond. The lengths and the widths are those of the
  // recette of the ticket.
  describe('the form of a message at the width of the window (GH #406)', () => {
    const SUMMARY = 'Migrated the worker pool and verified backpressure.';
    const SHORT = 'x'.repeat(1600);     // over the threshold of a phone, under the one of desktop
    const LONG = 'x'.repeat(2600);      // over both

    // What the card of `content` shows: the summary card, the summary line of a message in
    // full, its body.
    async function forms(content, overrides, width) {
      const view = await openCard(content, overrides, { width });
      return [view.flip, view.card.querySelector('.msg-summary'), view.card.querySelector('.msg-body')];
    }

    it('shows 1,600 characters in full on desktop, with its summary line', async () => {
      const [flip, summaryLine, body] = await forms(SHORT, {}, DESKTOP_WIDTH);
      assert.equal(flip, null, 'not a summary card');
      assert.ok(summaryLine, 'the summary line');
      assert.ok(summaryLine.textContent.includes(SUMMARY));
      assert.ok(body, 'the body');
      assert.ok(body.textContent.includes(SHORT), 'the whole text');
    });

    it('shows 2,600 characters as a summary card on desktop, unfolded by a click', async () => {
      const { flip, card } = await openCard(LONG, {}, { width: DESKTOP_WIDTH });
      assert.ok(flip, 'a summary card');
      assert.equal(flip.getAttribute('aria-expanded'), 'false');
      assert.equal(flip.querySelector('.msg-body'), null, 'folded: the body is not built');
      assert.equal(card.querySelector('.msg-summary'), null, 'no summary line above a card');
      flip.bubble('click');            // reduced motion: the full face is in place at once
      assert.equal(flip.getAttribute('aria-expanded'), 'true');
      assert.ok(flip.querySelector('.msg-flip-full').textContent.includes(LONG), 'the whole text');
    });

    it('shows both as summary cards on a phone', async () => {
      for (const [name, content] of [['1,600', SHORT], ['2,600', LONG]]) {
        const [flip, summaryLine] = await forms(content, {}, PHONE_WIDTH);
        assert.ok(flip, `${name} characters: a summary card`);
        assert.equal(flip.getAttribute('aria-expanded'), 'false');
        assert.equal(summaryLine, null);
      }
    });

    it('shows a message without summary in full, at both widths', async () => {
      for (const width of [PHONE_WIDTH, DESKTOP_WIDTH]) {
        const [flip, summaryLine, body] = await forms(LONG, { summary: null }, width);
        assert.equal(flip, null, `${width} px: not a summary card`);
        assert.equal(summaryLine, null);
        assert.ok(body.textContent.includes(LONG), `${width} px: the whole text`);
      }
    });

    it('reads the width at each rendering of a message', async () => {
      const { M, message, body } = await openCard(SHORT, {}, { width: DESKTOP_WIDTH });
      assert.equal(body.querySelector('.msg-flip'), null, 'on desktop: in full');
      let card = body.querySelector('.msg');
      // The window is resized across the breakpoint: the next rendering of the message takes
      // the other form.
      for (const [width, folded] of [[PHONE_WIDTH, true], [DESKTOP_WIDTH, false]]) {
        globalThis.innerWidth = width;
        const next = M.messageEl(message, new Map());
        card.replaceWith(next);
        card = next;
        assert.equal(!!card.querySelector('.msg-flip'), folded, `${width} px`);
      }
    });
  });
});
