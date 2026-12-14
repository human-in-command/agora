// Wave 5a P2.2: web/agora.css dismantling (phase 2) — extraction of 5
// self-contained feature/screen blocks (participants-modal, network-view,
// network-mobile, session-actions, reactions) plus 2026 art-direction label
// overrides into <= 500-line sheets, and lowering FROZEN_AGORA_CSS_LINES.
// Pure static verification (zero DOM, zero server, zero external deps).
//
// COMMAND (from the repository root):
//   node --test tests/front/front-p2-agora-css-phase2.test.mjs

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
  'network-view.css',
  'network-mobile.css',
  'session-actions.css',
  'reactions.css',
];

const TOUCHED_SHEETS = [
  'participants-modal.css',
  'network-view.css',
  'network-mobile.css',
  'network-cockpit.css',
  'session-actions.css',
  'reactions.css',
];

const CSS_CAP = 500;
const AGORA_CSS_CEILING = 7800;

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

test('index.html links all phase 2 sheets after agora.css in cascade order', () => {
  const agoraPos = INDEX_HTML.indexOf('/static/agora.css');
  assert.ok(agoraPos >= 0, 'index.html must link /static/agora.css');
  for (const sheet of NEW_SHEETS) {
    const pos = INDEX_HTML.indexOf(`/static/css/${sheet}`);
    assert.ok(pos > agoraPos, `${sheet} must be linked after agora.css`);
  }
  const viewPos = INDEX_HTML.indexOf('/static/css/network-view.css');
  const mobilePos = INDEX_HTML.indexOf('/static/css/network-mobile.css');
  const cockpitPos = INDEX_HTML.indexOf('/static/css/network-cockpit.css');
  assert.ok(
    viewPos < mobilePos && mobilePos < cockpitPos,
    'network sheets must cascade: network-view.css -> network-mobile.css -> network-cockpit.css',
  );
});

test('all phase 2 sheets exist, stay at most 500 lines, and have balanced braces', () => {
  for (const sheet of TOUCHED_SHEETS) {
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

test('no hardcoded colors in any phase 2 stylesheet (CSS tokens only)', () => {
  for (const sheet of TOUCHED_SHEETS) {
    const cleaned = stripCssComments(fs.readFileSync(path.join(CSS_DIR, sheet), 'utf8'))
      .replace(/url\((["'])data:image\/svg\+xml,[\s\S]*?\1\)/g, 'url()');
    const hexOrFunc = [...cleaned.matchAll(/#[0-9a-fA-F]{3,8}\b|\b(?:rgba?|hsla?)\(\s*[\d.]/g)].map((m) => m[0]);
    assert.deepEqual(hexOrFunc, [], `hardcoded color(s) in web/css/${sheet}: ${hexOrFunc.join(', ')}`);
    const named = [...cleaned.matchAll(/:\s*[^;{}]*\b(white|black|red|blue|green|gray|grey)\b/g)].map((m) => m[1]);
    assert.deepEqual(named, [], `named color(s) in web/css/${sheet}: ${named.join(', ')}`);
  }
});

test('moved feature blocks landed in target sheets and left agora.css', () => {
  const pm = fs.readFileSync(path.join(CSS_DIR, 'participants-modal.css'), 'utf8');
  assert.ok(pm.includes('.nf-row {'), 'participants-modal.css must carry .nf-row');
  assert.ok(pm.includes('.lc-nav-empty'), 'participants-modal.css must carry folder browser .lc-nav-empty');
  assert.ok(!AGORA_CSS.includes('.nf-row {'), 'agora.css must no longer define .nf-row');
  assert.ok(!AGORA_CSS.includes('.lc-nav-empty'), 'agora.css must no longer define .lc-nav-empty');

  const nv = fs.readFileSync(path.join(CSS_DIR, 'network-view.css'), 'utf8');
  assert.ok(nv.includes('.ov-bar {'), 'network-view.css must carry .ov-bar');
  assert.ok(nv.includes('.glabel .gl-wakeup {'), 'network-view.css must carry .glabel .gl-wakeup');
  assert.ok(!AGORA_CSS.includes('.ov-bar {'), 'agora.css must no longer define .ov-bar');
  assert.ok(!AGORA_CSS.includes('.glabel .gl-wakeup {'), 'agora.css must no longer define .glabel .gl-wakeup');

  const nm = fs.readFileSync(path.join(CSS_DIR, 'network-mobile.css'), 'utf8');
  assert.ok(nm.includes('.ov-grid .panel {'), 'network-mobile.css must carry Halo .ov-grid .panel');
  assert.ok(nm.includes('.mo-card {'), 'network-mobile.css must carry phone activity monitor .mo-card');
  assert.ok(!AGORA_CSS.includes('.ov-grid .panel {'), 'agora.css must no longer define .ov-grid .panel');
  assert.ok(!AGORA_CSS.includes('.mo-card {'), 'agora.css must no longer define .mo-card');

  const sa = fs.readFileSync(path.join(CSS_DIR, 'session-actions.css'), 'utf8');
  assert.ok(sa.includes('.gs-menu {'), 'session-actions.css must carry .gs-menu');
  assert.ok(sa.includes('.gs-slot-l {'), 'session-actions.css must carry .gs-slot-l');
  assert.ok(!AGORA_CSS.includes('.gs-menu {'), 'agora.css must no longer define .gs-menu');
  assert.ok(!AGORA_CSS.includes('.gs-slot-l {'), 'agora.css must no longer define .gs-slot-l');

  const rx = fs.readFileSync(path.join(CSS_DIR, 'reactions.css'), 'utf8');
  assert.ok(rx.includes('.rx-palette {'), 'reactions.css must carry .rx-palette');
  assert.ok(rx.includes('.emj-picker {'), 'reactions.css must carry .emj-picker');
  assert.ok(!AGORA_CSS.includes('.rx-palette {'), 'agora.css must no longer define .rx-palette');
  assert.ok(!AGORA_CSS.includes('.emj-picker {'), 'agora.css must no longer define .emj-picker');
  assert.ok(!AGORA_CSS.includes('.emj-rech'), 'agora.css coarse list must no longer carry .emj-rech');
});

test('shared primitives and palette tokens stay in agora.css', () => {
  assert.ok(AGORA_CSS.includes('.seg {'), 'global .seg primitive must stay in agora.css');
  assert.ok(AGORA_CSS.includes('.panel {'), 'global .panel primitive must stay in agora.css');
  assert.ok(AGORA_CSS.includes('--scene-fond:'), '3D scene tokens must stay in agora.css');
  assert.ok(AGORA_CSS.includes('.ov-srow.clic'), 'network session sheet .ov-srow.clic must stay in agora.css');
  assert.ok(AGORA_CSS.includes('.ov-kv {'), '.ov-kv must stay in agora.css');
  const paletteVariants = fs.readFileSync(path.join(CSS_DIR, 'palette-variants.css'), 'utf8');
  assert.ok(paletteVariants.includes('.ov-grid .rendered-plain'), 'Epure rendering rules must live in palette-variants.css');
});

test('agora.css ratchet: frozen ceiling is lowered and stays one-directional', () => {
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
    `FROZEN_AGORA_CSS_LINES (${frozen}) exceeds phase 2 ceiling (${AGORA_CSS_CEILING})`,
  );
});
