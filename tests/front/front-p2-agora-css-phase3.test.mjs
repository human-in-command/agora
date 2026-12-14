// Wave 6a P2.3: web/agora.css dismantling (phase 3) — extraction of the
// thread document layer and review-deck stylesheet blocks (documents-layer,
// decks-screen, decks-reading, decks-margin) into <= 500-line sheets, and
// lowering FROZEN_AGORA_CSS_LINES below 6,500 lines.
// Pure static verification (zero DOM, zero server, zero external deps).
//
// COMMAND (from the repository root):
//   node --test tests/front/front-p2-agora-css-phase3.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const WEB_DIR = path.join(ROOT, 'web');
const CSS_DIR = path.join(WEB_DIR, 'css');
const INDEX_HTML = fs.readFileSync(path.join(WEB_DIR, 'index.html'), 'utf8');
const AGORA_CSS = fs.readFileSync(path.join(WEB_DIR, 'agora.css'), 'utf8');
const ARCH_TEST = fs.readFileSync(path.join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

const NEW_SHEETS = [
  'documents-layer.css',
  'decks-screen.css',
  'decks-reading.css',
  'decks-margin.css',
];

const CSS_CAP = 500;
const AGORA_CSS_CEILING = 6500;

function lineCount(text) {
  if (!text) return 0;
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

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

test('index.html links phase 3 sheets after agora.css and before decks-changes/unified-document', () => {
  const agoraPos = INDEX_HTML.indexOf('/static/agora.css');
  assert.ok(agoraPos >= 0, 'index.html must link /static/agora.css');
  const positions = NEW_SHEETS.map((sheet) => {
    const pos = INDEX_HTML.indexOf(`/static/css/${sheet}`);
    assert.ok(pos > agoraPos, `${sheet} must be linked after agora.css`);
    return pos;
  });
  for (let i = 1; i < positions.length; i += 1) {
    assert.ok(positions[i - 1] < positions[i], `${NEW_SHEETS[i - 1]} must precede ${NEW_SHEETS[i]}`);
  }
  const changesPos = INDEX_HTML.indexOf('/static/css/decks-changes.css');
  const unifiedPos = INDEX_HTML.indexOf('/static/css/unified-document.css');
  assert.ok(positions[positions.length - 1] < changesPos, 'phase 3 deck sheets must precede decks-changes.css');
  assert.ok(positions[positions.length - 1] < unifiedPos, 'phase 3 document-layer sheet must precede unified-document.css');
});

test('all phase 3 sheets exist, stay at most 500 lines, and have balanced braces', () => {
  for (const sheet of NEW_SHEETS) {
    const p = path.join(CSS_DIR, sheet);
    assert.ok(fs.existsSync(p), `missing web/css/${sheet}`);
    const content = fs.readFileSync(p, 'utf8');
    const n = lineCount(content);
    assert.ok(n <= CSS_CAP, `web/css/${sheet} counts ${n} lines (> ${CSS_CAP} cap)`);
    const cleaned = stripCssComments(content);
    const opens = (cleaned.match(/\{/g) || []).length;
    const closes = (cleaned.match(/\}/g) || []).length;
    assert.equal(opens, closes, `web/css/${sheet} has unbalanced braces (${opens} vs ${closes})`);
  }
});

test('no hardcoded colors in any phase 3 stylesheet (CSS tokens only)', () => {
  for (const sheet of NEW_SHEETS) {
    const cleaned = stripCssComments(fs.readFileSync(path.join(CSS_DIR, sheet), 'utf8'))
      .replace(/url\((["'])data:image\/svg\+xml,[\s\S]*?\1\)/g, 'url()');
    const hexOrFunc = [...cleaned.matchAll(/#[0-9a-fA-F]{3,8}\b|\b(?:rgba?|hsla?)\(\s*[\d.]/g)].map((m) => m[0]);
    assert.deepEqual(hexOrFunc, [], `hardcoded color(s) in web/css/${sheet}: ${hexOrFunc.join(', ')}`);
    const named = [...cleaned.matchAll(/:\s*[^;{}]*\b(white|black|red|blue|green|gray|grey)\b/g)].map((m) => m[1]);
    assert.deepEqual(named, [], `named color(s) in web/css/${sheet}: ${named.join(', ')}`);
  }
});

test('moved document-layer and review-deck blocks landed in target sheets and left agora.css', () => {
  const dl = fs.readFileSync(path.join(CSS_DIR, 'documents-layer.css'), 'utf8');
  assert.ok(dl.includes('.layer-doc {'), 'documents-layer.css must carry .layer-doc');
  assert.ok(dl.includes('.fich-card {'), 'documents-layer.css must carry .fich-card');
  assert.ok(dl.includes('.docs-pill-filters {'), 'documents-layer.css must carry .docs-pill-filters');
  assert.ok(!AGORA_CSS.includes('.layer-doc {'), 'agora.css must no longer define .layer-doc');
  assert.doesNotMatch(AGORA_CSS, /^\.fich-card \{/m, 'agora.css must no longer define base .fich-card');

  const ds = fs.readFileSync(path.join(CSS_DIR, 'decks-screen.css'), 'utf8');
  assert.ok(ds.includes('.trv-stack'), 'decks-screen.css must carry .trv-stack');
  assert.ok(ds.includes('.trv-center-frame'), 'decks-screen.css must carry .trv-center-frame');
  assert.ok(!AGORA_CSS.includes('.trv-stack'), 'agora.css must no longer define .trv-stack');
  assert.ok(!AGORA_CSS.includes('.trv-center-frame'), 'agora.css must no longer define .trv-center-frame');

  const dr = fs.readFileSync(path.join(CSS_DIR, 'decks-reading.css'), 'utf8');
  assert.ok(dr.includes('.trv-margin'), 'decks-reading.css must carry .trv-margin');
  assert.ok(dr.includes('.trv-grid'), 'decks-reading.css must carry .trv-grid');
  assert.ok(!AGORA_CSS.includes('.trv-margin'), 'agora.css must no longer define .trv-margin');
  assert.ok(!AGORA_CSS.includes('.trv-grid'), 'agora.css must no longer define .trv-grid');

  const dm = fs.readFileSync(path.join(CSS_DIR, 'decks-margin.css'), 'utf8');
  assert.ok(dm.includes('.trv-review-bar {'), 'decks-margin.css must carry .trv-review-bar');
  assert.ok(dm.includes('.trv-review-menu {'), 'decks-margin.css must carry .trv-review-menu');
  assert.ok(dm.includes('.trv-pc-ta'), 'decks-margin.css must carry .trv-pc-ta');
  assert.ok(!AGORA_CSS.includes('.trv-review-bar {'), 'agora.css must no longer define .trv-review-bar');
  assert.ok(!AGORA_CSS.includes('.trv-review-gen'), 'agora.css coarse list must no longer carry .trv-review-gen');
});

test('agora.css ratchet: frozen ceiling lowered below 6,500 and stays one-directional', () => {
  const actual = lineCount(AGORA_CSS);
  const m = ARCH_TEST.match(/const FROZEN_AGORA_CSS_LINES\s*=\s*(\d+);/);
  assert.ok(m, 'FROZEN_AGORA_CSS_LINES must be declared in tests/front/architecture.test.mjs');
  const frozen = Number(m[1]);
  assert.ok(
    actual <= frozen,
    `web/agora.css counts ${actual} lines > FROZEN_AGORA_CSS_LINES (${frozen})`,
  );
  assert.ok(
    frozen <= AGORA_CSS_CEILING,
    `FROZEN_AGORA_CSS_LINES (${frozen}) exceeds phase 3 ceiling (${AGORA_CSS_CEILING})`,
  );
});
