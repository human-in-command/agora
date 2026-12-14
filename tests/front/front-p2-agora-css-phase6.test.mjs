// Wave 9a P2.6: web/agora.css dismantling (phase 6) — extraction of header
// widgets, thread extras, variant palettes, and Editorial palette component
// styles into four cohesive <= 500-line token-only sheets, taking agora.css
// below the 2,500-line milestone.
// COMMAND: node --test tests/front/front-p2-agora-css-phase6.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const WEB_DIR = path.join(ROOT, 'web');
const CSS_DIR = path.join(WEB_DIR, 'css');
const CSS_CAP = 500;
const PHASE6_AGORA_CEILING = 2500;

const PHASE6_SHEETS = [
  'header-widgets.css',
  'thread-extras.css',
  'palette-variants.css',
  'palette-editorial.css',
];

const AGORA_CSS = fs.readFileSync(path.join(WEB_DIR, 'agora.css'), 'utf8');
const INDEX_HTML = fs.readFileSync(path.join(WEB_DIR, 'index.html'), 'utf8');
const ARCH_TEST = fs.readFileSync(path.join(ROOT, 'tests/front/architecture.test.mjs'), 'utf8');

function lineCount(text) {
  if (!text) return 0;
  return text.replace(/\r?\n$/, '').split(/\r?\n/).length;
}

function stripCssComments(src) {
  let out = '';
  let i = 0;
  while (i < src.length) {
    const start = src.indexOf('/*', i);
    if (start === -1) { out += src.slice(i); break; }
    out += src.slice(i, start);
    const end = src.indexOf('*/', start + 2);
    if (end === -1) break;
    i = end + 2;
  }
  return out;
}

test('phase 6 extracted sheets exist and stay at or below the 500-line cap', () => {
  for (const sheet of PHASE6_SHEETS) {
    const p = path.join(CSS_DIR, sheet);
    assert.ok(fs.existsSync(p), `missing web/css/${sheet}`);
    const lines = lineCount(fs.readFileSync(p, 'utf8'));
    assert.ok(lines <= CSS_CAP, `web/css/${sheet} has ${lines} lines > ${CSS_CAP}`);
  }
});

test('index.html links phase 6 sheets after agora.css and before screen sheets in cascade order', () => {
  const agoraPos = INDEX_HTML.indexOf('/static/agora.css');
  const nextPos = INDEX_HTML.indexOf('/static/css/thread-participants.css');
  assert.ok(agoraPos >= 0, 'index.html must link /static/agora.css');
  assert.ok(nextPos > agoraPos, 'index.html must link thread-participants.css after agora.css');
  let prev = agoraPos;
  for (const sheet of PHASE6_SHEETS) {
    const pos = INDEX_HTML.indexOf(`/static/css/${sheet}`);
    assert.ok(pos > prev, `${sheet} must be linked after previous phase 6 sheet / agora.css`);
    assert.ok(pos < nextPos, `${sheet} must precede thread-participants.css to preserve cascade`);
    prev = pos;
  }
});

test('phase 6 sheets use only CSS tokens (no hardcoded hex, rgb/hsl literals, or named colors)', () => {
  const hexRe = /#[0-9a-f]{3,8}\b/gi;
  const funcRe = /\b(?:rgba?|hsla?)\s*\(\s*\d/gi;
  const namedRe = /:\s*(?:white|black|red|blue|green|yellow|orange|purple|pink|gray|grey)\b/gi;
  for (const sheet of PHASE6_SHEETS) {
    const cleaned = stripCssComments(fs.readFileSync(path.join(CSS_DIR, sheet), 'utf8'));
    assert.equal(cleaned.match(hexRe), null, `hardcoded hex color in web/css/${sheet}`);
    assert.equal(cleaned.match(funcRe), null, `hardcoded rgb/hsl color in web/css/${sheet}`);
    assert.equal(cleaned.match(namedRe), null, `named CSS color in web/css/${sheet}`);
  }
});

test('moved rules landed in phase 6 sheets and left agora.css', () => {
  const hw = fs.readFileSync(path.join(CSS_DIR, 'header-widgets.css'), 'utf8');
  const te = fs.readFileSync(path.join(CSS_DIR, 'thread-extras.css'), 'utf8');
  const pv = fs.readFileSync(path.join(CSS_DIR, 'palette-variants.css'), 'utf8');
  const pe = fs.readFileSync(path.join(CSS_DIR, 'palette-editorial.css'), 'utf8');

  assert.match(hw, /^\.act-btn \{/m);
  assert.match(hw, /^\.ra-btn \{/m);
  assert.match(hw, /^\.gstyle-pop \{/m);
  assert.doesNotMatch(AGORA_CSS, /^\.act-btn \{/m, 'agora.css must no longer define .act-btn');
  assert.doesNotMatch(AGORA_CSS, /^\.ra-btn \{/m, 'agora.css must no longer define .ra-btn');

  assert.match(te, /^\.cmp-answer \{/m);
  assert.match(te, /^\.msg-departure-ic \{/m);
  assert.match(te, /^\.msg-options-ro \{/m);
  assert.doesNotMatch(AGORA_CSS, /^\.msg-options-ro \{/m, 'agora.css must no longer define .msg-options-ro');

  assert.match(pv, /^:root\[data-palette="emeraude"\] \.card/m);
  assert.match(pv, /^:root\[data-palette="forge"\] \.card/m);
  assert.doesNotMatch(AGORA_CSS, /^:root\[data-palette="emeraude"\] \.card/m, 'agora.css must no longer define Emerald card override');

  assert.match(pe, /^:root\[data-palette="editorial"\] \.top \.wordmark \{/m);
  assert.match(pe, /^:root \.pt-card \.pt-copt\.chosen \{/m);
  assert.doesNotMatch(AGORA_CSS, /^:root\[data-palette="editorial"\] \.top \.wordmark \{/m, 'agora.css must no longer define Editorial wordmark override');
});

test('color tokens, Halo dressing, and Editorial 3D scene chrome stay in agora.css', () => {
  assert.match(AGORA_CSS, /^:root\[data-theme="sombre"\]\[data-palette="editorial"\] \{/m, 'Editorial dark tokens stay in agora.css');
  assert.match(AGORA_CSS, /\/\* ===== Halo dressing =====/, 'Halo section stays in agora.css');
  assert.match(AGORA_CSS, /:root\[data-theme="clair"\]\[data-palette="editorial"\] \.ov-grid \.glabel \{/, 'Editorial light 3D labels stay in agora.css');
});

test('agora.css ratchet: frozen ceiling stays at or below 2500 lines (one-directional)', () => {
  const m = ARCH_TEST.match(/const FROZEN_AGORA_CSS_LINES = (\d+);/);
  assert.ok(m, 'architecture.test.mjs must declare FROZEN_AGORA_CSS_LINES');
  const frozen = Number(m[1]);
  const actual = lineCount(AGORA_CSS);
  assert.ok(actual <= frozen, `web/agora.css (${actual} L) exceeds FROZEN_AGORA_CSS_LINES (${frozen})`);
  assert.ok(frozen <= PHASE6_AGORA_CEILING, `FROZEN_AGORA_CSS_LINES (${frozen}) exceeds phase 6 ceiling ${PHASE6_AGORA_CEILING}`);
});
