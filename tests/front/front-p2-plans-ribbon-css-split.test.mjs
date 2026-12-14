// Regression guard for P2 Wave 21a: splitting web/css/plans-ribbon.css (1092 lines)
// into three cohesive <= 500-line sheets (plans-header.css, plans-ribbon.css,
// plans-popover.css) preserving cascade order, token hygiene, balanced braces,
// and index.html link parity.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');

const read = (rel) => readFileSync(path.join(ROOT, rel), 'utf8');
const lineCount = (s) => (s.length === 0 ? 0 : s.split(/\r?\n/).length - (s.endsWith('\n') ? 1 : 0));

function stripCssComments(src) {
  let out = '';
  let i = 0;
  while (i < src.length) {
    const start = src.indexOf('/*', i);
    if (start < 0) {
      out += src.slice(i);
      break;
    }
    out += src.slice(i, start);
    const end = src.indexOf('*/', start + 2);
    if (end < 0) break;
    i = end + 2;
  }
  return out;
}

const SPLIT_SHEETS = [
  'plans-header.css',
  'plans-ribbon.css',
  'plans-popover.css',
];

test('plans-ribbon split stylesheets stay at or below the 500-line cap with balanced braces', () => {
  for (const sheet of SPLIT_SHEETS) {
    const src = read(path.join('web', 'css', sheet));
    const lines = lineCount(src);
    assert.ok(lines <= 500, `web/css/${sheet} exceeds 500 lines (${lines})`);
    const cleaned = stripCssComments(src);
    const opens = (cleaned.match(/\{/g) || []).length;
    const closes = (cleaned.match(/\}/g) || []).length;
    assert.equal(opens, closes, `web/css/${sheet} has unbalanced braces (${opens} vs ${closes})`);
  }
});

test('plans-ribbon split stylesheets use CSS tokens only (no raw hex or rgb(digit) colors)', () => {
  for (const sheet of SPLIT_SHEETS) {
    const cleaned = stripCssComments(read(path.join('web', 'css', sheet)));
    assert.doesNotMatch(cleaned, /#[0-9a-fA-F]{3,8}\b/, `raw hex color in web/css/${sheet}`);
    assert.doesNotMatch(cleaned, /\b(?:rgba?|hsla?)\(\s*[\d.]/, `raw rgb/hsl color in web/css/${sheet}`);
  }
});

test('index.html links plans-header.css, plans-ribbon.css, plans-popover.css in cascade order', () => {
  const html = read('web/index.html');
  const posHeader = html.indexOf('<link rel="stylesheet" href="/static/css/plans-header.css">');
  const posRibbon = html.indexOf('<link rel="stylesheet" href="/static/css/plans-ribbon.css">');
  const posPopover = html.indexOf('<link rel="stylesheet" href="/static/css/plans-popover.css">');
  assert.ok(posHeader > 0 && posRibbon > posHeader && posPopover > posRibbon,
    'index.html must link plans-header.css < plans-ribbon.css < plans-popover.css');
});

test('plans-ribbon.css is removed from FROZEN_CSS_OVER_CAP in architecture.test.mjs', () => {
  const arch = read('tests/front/architecture.test.mjs');
  const blockStart = arch.indexOf('const FROZEN_CSS_OVER_CAP = {');
  const blockEnd = arch.indexOf('};', blockStart);
  assert.ok(blockStart > 0 && blockEnd > blockStart);
  const frozenBlock = arch.slice(blockStart, blockEnd);
  assert.doesNotMatch(frozenBlock, /'plans-ribbon\.css'\s*:/,
    'plans-ribbon.css must be removed from FROZEN_CSS_OVER_CAP');
});
