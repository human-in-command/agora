// Quoting a passage of a long message shown as a summary card (folded card, inline
// accordion, Focus sheet): every path must reach the thread composer.
// COMMAND (from the repository root): node --test tests/front/summary-quote-selection.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { QUOTABLE_SELECTOR } from '../../web/js/quote-pure.js';

const WEB = new URL('../../web/', import.meta.url);
const read = (p) => readFileSync(new URL(p, WEB), 'utf8');

test('quotable zones cover the rendered body and the folded summary text', () => {
  const parts = QUOTABLE_SELECTOR.split(',').map((s) => s.trim());
  assert.ok(parts.includes('.msg-body'));
  assert.ok(parts.includes('.msg-flip-summary-text'));
  const card = read('js/messages-card.js');
  assert.match(card, /class: 'msg-flip-summary-text'/);
  assert.match(card, /class: 'msg-flip-face msg-flip-full msg-body'/);
});

test('the floating quote button resolves the selection through the shared selector', () => {
  const src = read('js/thread-composer.js');
  const fn = src.slice(src.indexOf('function quotableSelection('), src.indexOf('function placeButtonQuote('));
  assert.match(fn, /closest\(QUOTABLE_SELECTOR\)/);
  assert.doesNotMatch(fn, /closest\('\.msg-body'\)/);
});

test('a quote without thread id falls back to the live message card and keeps the author', () => {
  const src = read('js/thread-composer.js');
  const start = src.indexOf("addEventListener('agora:citer'");
  const handler = src.slice(start, src.indexOf('let quoteButton', start));
  assert.match(handler, /el\.isConnected/);
  assert.match(handler, /querySelector\(`\.msg\[data-mid="\$\{Number\(mid\)\}"\]`\)/);
  assert.match(handler, /prepareQuote\([^;]*message \|\| null\)/);
});

test('the Focus sheet quote carries the card element alongside the message', () => {
  const card = read('js/messages-card.js');
  assert.match(card, /detail: \{ tid: m\.thread_id, mid: m\.id, message: m, passage, el: flipEl \}/);
});
