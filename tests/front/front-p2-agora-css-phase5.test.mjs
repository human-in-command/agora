// Wave 8a P2.5: web/agora.css dismantling (phase 5) — extraction of thread
// participants, wake-ups, messages/Markdown/events, thread documents, and open
// thread shell into five cohesive <= 500-line token-only sheets, taking
// agora.css below the 3,500-line milestone.
// COMMAND: node --test tests/front/front-p2-agora-css-phase5.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const WEB_DIR = path.join(ROOT, 'web');
const CSS_DIR = path.join(WEB_DIR, 'css');
const CSS_CAP = 500;
const PHASE5_AGORA_CEILING = 3500;

const PHASE5_SHEETS = [
  'thread-participants.css',
  'thread-wakeups.css',
  'thread-messages.css',
  'thread-documents.css',
  'thread-shell.css',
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

test('phase 5 extracted sheets exist and stay at or below the 500-line cap', () => {
  for (const sheet of PHASE5_SHEETS) {
    const p = path.join(CSS_DIR, sheet);
    assert.ok(fs.existsSync(p), `missing web/css/${sheet}`);
    const lines = lineCount(fs.readFileSync(p, 'utf8'));
    assert.ok(lines <= CSS_CAP, `web/css/${sheet} has ${lines} lines > ${CSS_CAP}`);
  }
});

test('index.html links phase 5 sheets after agora.css and in original cascade order', () => {
  const agoraPos = INDEX_HTML.indexOf('/static/agora.css');
  const forYouPos = INDEX_HTML.indexOf('/static/css/for-you.css');
  assert.ok(agoraPos >= 0, 'index.html must link /static/agora.css');
  assert.ok(forYouPos > agoraPos, 'index.html must link for-you.css after agora.css');
  let prev = agoraPos;
  for (const sheet of PHASE5_SHEETS) {
    const pos = INDEX_HTML.indexOf(`/static/css/${sheet}`);
    assert.ok(pos > prev, `${sheet} must be linked after previous phase 5 sheet / agora.css`);
    assert.ok(pos < forYouPos, `${sheet} must precede for-you.css to preserve cascade`);
    prev = pos;
  }
});

test('phase 5 sheets use only CSS tokens (no hardcoded hex, rgb/hsl literals, or named colors)', () => {
  const hexRe = /#[0-9a-f]{3,8}\b/gi;
  const funcRe = /\b(?:rgba?|hsla?)\s*\(\s*\d/gi;
  const namedRe = /:\s*(?:white|black|red|blue|green|yellow|orange|purple|pink|gray|grey)\b/gi;
  for (const sheet of PHASE5_SHEETS) {
    const cleaned = stripCssComments(fs.readFileSync(path.join(CSS_DIR, sheet), 'utf8'));
    assert.equal(cleaned.match(hexRe), null, `hardcoded hex color in web/css/${sheet}`);
    assert.equal(cleaned.match(funcRe), null, `hardcoded rgb/hsl color in web/css/${sheet}`);
    assert.equal(cleaned.match(namedRe), null, `named CSS color in web/css/${sheet}`);
  }
});

test('moved thread rules landed in phase 5 sheets and base rules left agora.css', () => {
  const tp = fs.readFileSync(path.join(CSS_DIR, 'thread-participants.css'), 'utf8');
  const tw = fs.readFileSync(path.join(CSS_DIR, 'thread-wakeups.css'), 'utf8');
  const tm = fs.readFileSync(path.join(CSS_DIR, 'thread-messages.css'), 'utf8');
  const td = fs.readFileSync(path.join(CSS_DIR, 'thread-documents.css'), 'utf8');
  const ts = fs.readFileSync(path.join(CSS_DIR, 'thread-shell.css'), 'utf8');

  assert.match(tp, /^\.ppl \{/m);
  assert.match(tp, /^\.tpin \{/m);
  assert.match(tp, /^\.thread-people \.ppl-guests \{/m);
  assert.doesNotMatch(AGORA_CSS, /^\.tpin \{/m, 'agora.css must no longer define base .tpin');
  assert.doesNotMatch(AGORA_CSS, /^\.ppl \{/m, 'agora.css must no longer define base .ppl');

  assert.match(tw, /^\.wakeup-banner \{/m);
  assert.match(tw, /^\.thread-wakeups \.rev-filed \{/m);
  assert.doesNotMatch(AGORA_CSS, /^\.wakeup-banner \{/m, 'agora.css must no longer define .wakeup-banner');
  assert.doesNotMatch(AGORA_CSS, /^\.thread-wakeups \.rev-filed \{/m, 'agora.css must no longer define .rev-filed');

  assert.match(tm, /^\.msg-flip-stage \{/m);
  assert.match(tm, /^\.msg-sys-pill \{/m);
  assert.match(tm, /^\.eff-veil \{/m);
  assert.doesNotMatch(AGORA_CSS, /^\.msg-flip-stage \{/m, 'agora.css must no longer define .msg-flip-stage');
  assert.doesNotMatch(AGORA_CSS, /^\.msg-sys-pill \{/m, 'agora.css must no longer define .msg-sys-pill');

  assert.match(td, /^\.doc-l \{/m);
  assert.match(td, /^\.doc-remark \{/m);
  assert.match(td, /^\.doc-l-ok \{/m);
  assert.doesNotMatch(AGORA_CSS, /^\.doc-l \{/m, 'agora.css must no longer define .doc-l');
  assert.doesNotMatch(AGORA_CSS, /^\.doc-remark \{/m, 'agora.css must no longer define .doc-remark');

  assert.match(ts, /^#thread-main \{/m);
  assert.match(ts, /^#thread-main \.thread-stream \{/m);
  assert.match(ts, /^#thread-main \.thread-col\.without-agent/m);
  assert.doesNotMatch(AGORA_CSS, /^#thread-main \{/m, 'agora.css must no longer define #thread-main');
});

test('base Halo-overridden surfaces remain in agora.css', () => {
  assert.match(AGORA_CSS, /^\.msg-body \{/m, 'base .msg-body must stay in agora.css for Halo/theme tests');
  assert.match(AGORA_CSS, /^\.msg\.mine \.msg-body \{/m, 'base .msg.mine .msg-body must stay in agora.css');
  assert.match(AGORA_CSS, /^\.thread-item \{/m, 'base .thread-item must stay in agora.css for Halo/Editorial');
});

test('agora.css ratchet: frozen ceiling stays at or below 3500 lines (one-directional)', () => {
  const m = ARCH_TEST.match(/const FROZEN_AGORA_CSS_LINES = (\d+);/);
  assert.ok(m, 'architecture.test.mjs must declare FROZEN_AGORA_CSS_LINES');
  const frozen = Number(m[1]);
  const actual = lineCount(AGORA_CSS);
  assert.ok(actual <= frozen, `web/agora.css (${actual} L) exceeds FROZEN_AGORA_CSS_LINES (${frozen})`);
  assert.ok(frozen <= PHASE5_AGORA_CEILING, `FROZEN_AGORA_CSS_LINES (${frozen}) exceeds phase 5 ceiling ${PHASE5_AGORA_CEILING}`);
});
