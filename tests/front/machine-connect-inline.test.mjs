// The inline panel of the newcomer guide (machine-connect.js::connectInline) in a fake DOM:
// the enrollment request stays pending while the For You screen redraws the guide card, and
// the install line, the countdown and the expiry must answer to the card on the page, not to
// the first draw.
// COMMAND (from the repository root): node --test tests/front/machine-connect-inline.test.mjs

import { test, after } from 'node:test';
import assert from 'node:assert/strict';

// ---- a minimal DOM --------------------------------------------------------------------------

class FakeNode {
  constructor(doc, tag) {
    this.ownerDocument = doc;
    this.tagName = tag.startsWith('#') ? tag : tag.toUpperCase();
    this.nodeType = tag === '#text' ? 3 : tag === '#document' ? 9 : 1;
    this.childNodes = [];
    this.parentNode = null;
    this.attributes = {};
    this.listeners = new Map();
    this.data = '';                                     // a text node
    this.dataset = {};
    this.style = { setProperty() {} };
  }
  get className() { return this.attributes.class || ''; }
  set className(value) { this.attributes.class = String(value); }
  get id() { return this.getAttribute('id'); }
  set id(value) { this.setAttribute('id', String(value)); }
  getAttribute(name) { return Object.hasOwn(this.attributes, name) ? this.attributes[name] : null; }
  setAttribute(name, value) { this.attributes[name] = String(value); }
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
  appendChild(node) {
    if (node.parentNode) node.parentNode.removeChild(node);
    this.childNodes.push(node);
    node.parentNode = this;
    return node;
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
    for (const n of nodes) this.appendChild(n);
  }
  remove() { if (this.parentNode) this.parentNode.removeChild(this); }
  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, new Set());
    this.listeners.get(type).add(fn);
  }
  // Rendering, as a browser reads it: attached to the document.
  get offsetParent() {
    let n = this;
    while (n.parentNode) n = n.parentNode;
    return n.nodeType === 9 ? n : null;
  }
  *descendants() {
    for (const c of this.childNodes) { yield c; yield* c.descendants(); }
  }
  matches(selector) {
    if (this.nodeType !== 1) return false;
    const [tag, cls] = selector.includes('.') ? selector.split('.') : [selector, null];
    if (tag && this.tagName !== tag.toUpperCase()) return false;
    if (cls && !this.className.split(/\s+/).includes(cls)) return false;
    return true;
  }
  querySelectorAll(selector) {
    return [...this.descendants()].filter((n) => n.matches(selector));
  }
  querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
}

class FakeDocument extends FakeNode {
  constructor() {
    super(null, '#document');
    this.ownerDocument = this;
    this.visibilityState = 'visible';
    this.body = this.createElement('body');
    this.appendChild(this.body);
  }
  createElement(tag) { return new FakeNode(this, tag); }
  createTextNode(data) { const n = new FakeNode(this, '#text'); n.data = String(data); return n; }
  getElementById(id) {
    for (const n of this.descendants()) {
      if (n.nodeType === 1 && n.getAttribute('id') === String(id)) return n;
    }
    return null;
  }
}

// ---- the world the module expects -----------------------------------------------------------

const GLOBALS = ['Node', 'document', 'navigator', 'fetch', 'localStorage', 'window',
  'dispatchEvent', 'CustomEvent', 'location', 'setInterval', 'clearInterval'];
const savedGlobals = new Map(GLOBALS.map((name) => [name, Object.getOwnPropertyDescriptor(globalThis, name)]));
const realDateNow = Date.now;

const intervals = new Map();                        // the captured setInterval callbacks
let nextInterval = 1;
let clock = 1_700_000_000_000;                      // the mocked Date.now
let installAnswer = null;                           // the pending POST /api/v3/ui/installations

const ok = (data) => ({ ok: true, status: 200, headers: { get: () => null }, json: async () => data });

function fetchHandler(path, query) {
  if (query.method === 'POST' && path === '/api/v3/ui/installations') {
    return new Promise((resolve) => { installAnswer = (data) => resolve(ok(data)); });
  }
  if (query.method === 'GET' && path.startsWith('/api/v3/machines')) {
    return Promise.resolve(ok({ machines: [] }));
  }
  return Promise.resolve(ok({}));
}

// Node 22 exposes some globals (navigator, ...) as getter-only accessors: plain assignment
// throws there. Install every global with defineProperty so the test runs on Node 20 and 22.
function installGlobal(name, value) {
  Object.defineProperty(globalThis, name, { value, configurable: true, writable: true });
}

installGlobal('Node', FakeNode);
installGlobal('document', new FakeDocument());
installGlobal('navigator', { userAgent: 'Mozilla/5.0 (X11; Linux x86_64)' });
installGlobal('localStorage', { getItem: () => null, setItem() {}, removeItem() {} });
installGlobal('window', globalThis);
installGlobal('dispatchEvent', () => true);
installGlobal('CustomEvent', class CustomEvent {
  constructor(type, opts) { this.type = type; Object.assign(this, opts || {}); }
});
installGlobal('location', { origin: 'http://odea.test', pathname: '/', search: '', hash: '' });
installGlobal('fetch', (path, query) => fetchHandler(path, query));
installGlobal('setInterval', (fn, ms) => { const id = nextInterval++; intervals.set(id, { fn, ms }); return id; });
installGlobal('clearInterval', (id) => { intervals.delete(id); });
Date.now = () => clock;

const MC = await import('../../web/js/machine-connect.js');

after(() => {
  Date.now = realDateNow;
  for (const [name, descriptor] of savedGlobals) {
    if (descriptor) Object.defineProperty(globalThis, name, descriptor);
    else delete globalThis[name];
  }
});

// ---- the For You screen, as the ticket describes it -----------------------------------------

let shown = null;                                   // the guide card on the page

// One draw of the guide card (newcomer-guide.js): its root is redrawn by `draw` alone, and
// the view it passes to the panel is fresh at each draw.
function guideCard() {
  const root = document.createElement('section');
  const draw = () => {
    root.replaceChildren(MC.connectInline({ redraw: draw, reload: async () => {} }));
  };
  draw();
  return { root, draw };
}

// A redraw of the screen: a fresh card replaces the previous one in the page.
function screenRedraw() {
  const card = guideCard();
  if (shown) shown.root.remove();
  shown = card;
  document.body.appendChild(card.root);
}

const settle = async () => { for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0)); };

// The install line of the card on the page, null when there is none.
function visibleLine() {
  const pre = shown && shown.root.querySelector('pre.inst-cmd');
  return pre ? pre.textContent : null;
}

function tickOnce() {
  const fns = [...intervals.values()].map((i) => i.fn);
  assert.equal(fns.length, 1, 'the countdown timer runs');
  fns[0]();
}

function reset() {
  MC.stopConnect();
  document.body.replaceChildren();
  shown = null;
  intervals.clear();
  installAnswer = null;
  clock = 1_700_000_000_000;
}

const CODE = { commands: { unix: 'INSTALL-LINE-XYZ', windows: 'WIN-LINE' }, expires_in: 600 };

test('the install line shows without a click when the screen redraws before the code arrives', async () => {
  reset();
  screenRedraw();                       // step 1 opens the panel: the code is asked for
  screenRedraw();                       // the screen refreshes while the request is pending
  assert.equal(visibleLine(), null, 'no line yet: the code has not arrived');
  installAnswer(CODE);
  await settle();
  assert.equal(visibleLine(), 'INSTALL-LINE-XYZ', 'the card on the page shows the line, without a click');
});

test('the countdown updates the visible card', async () => {
  reset();
  screenRedraw();
  screenRedraw();                       // the screen refreshes while the request is pending
  installAnswer(CODE);
  await settle();
  const rest = () => shown.root.querySelector('.inst-rest');
  assert.ok(rest(), 'the visible card carries the countdown');
  assert.match(rest().textContent, /10:00/);
  clock += 1000;
  tickOnce();
  assert.match(rest().textContent, /9:59/, 'the next tick rewrites the countdown of the visible card');
});

test('the expiry updates the visible card', async () => {
  reset();
  screenRedraw();
  screenRedraw();                       // the screen refreshes while the request is pending
  installAnswer(CODE);
  await settle();
  assert.equal(visibleLine(), 'INSTALL-LINE-XYZ');
  clock += 601_000;                     // past the 10 minutes of the code
  tickOnce();
  assert.equal(visibleLine(), null, 'the expired line leaves the visible card');
  assert.equal(shown.root.querySelector('.inst-rest'), null, 'and the countdown with it');
  assert.equal(intervals.size, 0, 'the countdown timer stopped');
});
