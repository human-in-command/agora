// Wave 7a P2.4: web/agora.css dismantling (phase 4) — extraction of For You,
// composer/attachments/secrets, account/machine cards, and team-sharing blocks
// into four <= 500-line sheets, lowering FROZEN_AGORA_CSS_LINES below 5,000.
// Pure static verification (zero DOM, zero server, zero external deps).
//
// COMMAND (from the repository root):
//   node --test tests/front/front-p2-agora-css-phase4.test.mjs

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
  'for-you.css',
  'composer.css',
  'account-cards.css',
  'team-sharing.css',
];

const CSS_CAP = 500;
const AGORA_CSS_CEILING = 5000;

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

test('index.html links phase 4 sheets after agora.css and before screen overrides', () => {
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
  const peoplePos = INDEX_HTML.indexOf('/static/css/people.css');
  const machinesPos = INDEX_HTML.indexOf('/static/css/machines.css');
  const subsPos = INDEX_HTML.indexOf('/static/css/subscriptions.css');
  const lastNew = positions[positions.length - 1];
  assert.ok(lastNew < peoplePos, 'phase 4 sheets must precede people.css');
  assert.ok(lastNew < machinesPos, 'phase 4 sheets must precede machines.css');
  assert.ok(lastNew < subsPos, 'phase 4 sheets must precede subscriptions.css');
});

test('all phase 4 sheets exist, stay at most 500 lines, and have balanced braces', () => {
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

test('no hardcoded colors in any phase 4 stylesheet (CSS tokens only)', () => {
  for (const sheet of NEW_SHEETS) {
    const cleaned = stripCssComments(fs.readFileSync(path.join(CSS_DIR, sheet), 'utf8'))
      .replace(/url\((["'])data:image\/svg\+xml,[\s\S]*?\1\)/g, 'url()');
    const hexOrFunc = [...cleaned.matchAll(/#[0-9a-fA-F]{3,8}\b|\b(?:rgba?|hsla?)\(\s*[\d.]/g)].map((m) => m[0]);
    assert.deepEqual(hexOrFunc, [], `hardcoded color(s) in web/css/${sheet}: ${hexOrFunc.join(', ')}`);
    const named = [...cleaned.matchAll(/:\s*[^;{}]*\b(white|black|red|blue|green|gray|grey)\b/g)].map((m) => m[1]);
    assert.deepEqual(named, [], `named color(s) in web/css/${sheet}: ${named.join(', ')}`);
  }
});

test('moved blocks landed in target sheets and base rules left agora.css', () => {
  const fy = fs.readFileSync(path.join(CSS_DIR, 'for-you.css'), 'utf8');
  assert.ok(fy.includes('.pt-copt.reco {'), 'for-you.css must carry .pt-copt.reco');
  assert.ok(fy.includes('@keyframes pt-opt-pop {'), 'for-you.css must carry @keyframes pt-opt-pop');
  assert.doesNotMatch(AGORA_CSS, /^\.pt-copt\.reco \{/m, 'agora.css must no longer define base .pt-copt.reco');
  assert.ok(!AGORA_CSS.includes('@keyframes pt-opt-pop {'), 'agora.css must no longer define @keyframes pt-opt-pop');

  const cmp = fs.readFileSync(path.join(CSS_DIR, 'composer.css'), 'utf8');
  assert.ok(cmp.includes('.cmp-secret {'), 'composer.css must carry .cmp-secret');
  assert.ok(cmp.includes('.pt-fact {'), 'composer.css must carry .pt-fact');
  assert.doesNotMatch(AGORA_CSS, /^\.cmp-secret \{/m, 'agora.css must no longer define .cmp-secret');
  assert.doesNotMatch(AGORA_CSS, /^\.pt-fact \{/m, 'agora.css must no longer define .pt-fact');

  const ac = fs.readFileSync(path.join(CSS_DIR, 'account-cards.css'), 'utf8');
  assert.ok(ac.includes('.cp-unmeasured {'), 'account-cards.css must carry .cp-unmeasured');
  assert.ok(ac.includes('#view-abonnements .sp-tier'), 'account-cards.css must carry .sp-tier');
  assert.ok(!AGORA_CSS.includes('.cp-unmeasured {'), 'agora.css must no longer define .cp-unmeasured');
  assert.ok(!AGORA_CSS.includes('#view-abonnements .sp-tier'), 'agora.css must no longer define #view-abonnements .sp-tier');

  const ts = fs.readFileSync(path.join(CSS_DIR, 'team-sharing.css'), 'utf8');
  assert.ok(ts.includes('.pp-title {'), 'team-sharing.css must carry .pp-title');
  assert.ok(ts.includes('.pt-pinv-card {'), 'team-sharing.css must carry .pt-pinv-card');
  assert.doesNotMatch(AGORA_CSS, /^\.pp-title \{/m, 'agora.css must no longer define base .pp-title');
  assert.doesNotMatch(AGORA_CSS, /^\.pt-pinv-card \{/m, 'agora.css must no longer define base .pt-pinv-card');
});

test('agora.css ratchet: frozen ceiling lowered below 5,000 and stays one-directional', () => {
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
    `FROZEN_AGORA_CSS_LINES (${frozen}) exceeds phase 4 ceiling (${AGORA_CSS_CEILING})`,
  );
});
