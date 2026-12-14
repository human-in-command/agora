// Wave 4a P2.1: web/agora.css dismantling (phase 1) — legacy .plans purge and
// extraction of the Sessions, viewer, all-documents, network sharing dock and
// /admin console blocks into web/css/ sheets of at most 500 lines.
//
// Pure filesystem tests (node:test): neither DOM, nor server, nor browser.
//
// COMMAND (from repository root):
//   node --test tests/front/front-p2-agora-css-split.test.mjs

import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const TEST_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(TEST_DIR, '..', '..');
const WEB_DIR = path.join(REPO_ROOT, 'web');
const CSS_DIR = path.join(WEB_DIR, 'css');
const INDEX_PATH = path.join(WEB_DIR, 'index.html');
const AGORA_CSS_PATH = path.join(WEB_DIR, 'agora.css');
const ARCHITECTURE_TEST_PATH = path.join(TEST_DIR, 'architecture.test.mjs');

const CSS_CAP = 500;
const AGORA_CSS_CEILING = 9000;

function readText(filePath) {
  return readFileSync(filePath, 'utf8');
}

// Line count matching Python splitlines(): a trailing newline does not
// produce an extra empty line.
function lineCount(content) {
  if (content === '') return 0;
  return content.split(/\r?\n/).length - (content.endsWith('\n') ? 1 : 0);
}

function stripCssComments(src) {
  return src.replace(/\/\*[\s\S]*?\*\//g, '');
}

const INDEX_HTML = readText(INDEX_PATH);
const AGORA_CSS = readText(AGORA_CSS_PATH);
const CSS_FILES = readdirSync(CSS_DIR).filter((f) => f.endsWith('.css')).sort();

const EXTRACTED_SHEETS = [
  'sessions.css',
  'network-cockpit.css',
  'viewer.css',
  'all-documents.css',
  'admin-console.css',
];

test('index.html links are exactly web/css/*.css, new sheets after agora.css', () => {
  const links = [...INDEX_HTML.matchAll(/href="\/static\/css\/([^"]+\.css)"/g)].map((x) => x[1]);
  const dups = links.filter((x, idx) => links.indexOf(x) !== idx);
  assert.deepEqual(dups, [], `index.html duplicates css links: ${dups.join(', ')}`);
  assert.deepEqual(
    [...links].sort(),
    CSS_FILES,
    'index.html /static/css links must match web/css/*.css exactly (0 orphan sheet, 0 broken link)',
  );
  const agoraPos = INDEX_HTML.indexOf('/static/agora.css');
  assert.ok(agoraPos >= 0, 'index.html must link /static/agora.css');
  for (const sheet of ['viewer.css', 'all-documents.css', 'admin-console.css']) {
    const pos = INDEX_HTML.indexOf(`/static/css/${sheet}`);
    assert.ok(pos > agoraPos, `${sheet} must be linked after agora.css (cascade order)`);
  }
});

test('extracted sheets stay within the 500-line cap', () => {
  for (const sheet of EXTRACTED_SHEETS) {
    const n = lineCount(readText(path.join(CSS_DIR, sheet)));
    assert.ok(
      n <= CSS_CAP,
      `${sheet} counts ${n} lines > ${CSS_CAP} allowed; split the sheet instead of growing it`,
    );
  }
});

test('extracted sheets carry no hardcoded color (theme tokens only)', () => {
  for (const sheet of EXTRACTED_SHEETS) {
    let rest = stripCssComments(readText(path.join(CSS_DIR, sheet)));
    rest = rest.replace(/url\((["'])data:image\/svg\+xml,[\s\S]*?\1\)/g, 'url()');
    const hexOrRgb = [...rest.matchAll(/#[0-9a-fA-F]{3,8}\b|\b(?:rgba?|hsla?)\(\s*[\d.]/g)].map((x) => x[0]);
    assert.deepEqual(hexOrRgb, [], `${sheet} must not hardcode a color: ${hexOrRgb.join(', ')}`);
    const named = [...rest.matchAll(/:\s*[^;{}]*\b(white|black|red|blue|green|gray|grey)\b/g)].map((x) => x[0]);
    assert.deepEqual(named, [], `${sheet} must not use a named color: ${named.join(', ')}`);
  }
});

test('moved blocks landed in their sheet and left agora.css', () => {
  const sessions = readText(path.join(CSS_DIR, 'sessions.css'));
  assert.match(sessions, /\.ss-hib-badge\s*\{[^}]*var\(--accent-2/);
  assert.ok(!AGORA_CSS.includes('.ss-hib-badge'), 'agora.css must no longer define .ss-hib-badge');
  assert.ok(!AGORA_CSS.includes('.ss-handoff-note {'), 'agora.css must no longer define .ss-handoff-note');
  assert.ok(!AGORA_CSS.includes('.ss-handoff-batch:disabled'), 'agora.css must no longer define .ss-handoff-batch:disabled');

  const viewer = readText(path.join(CSS_DIR, 'viewer.css'));
  assert.ok(viewer.includes('.video-view'), 'viewer.css must carry the full screen image viewer block');
  assert.ok(
    viewer.includes('.video-rem-i { font-size: 16px; }'),
    'viewer.css must carry the pointer: coarse 16px rule for .video-rem-i',
  );
  assert.ok(!AGORA_CSS.includes('.video-rem-i,'), 'agora.css pointer: coarse list must no longer carry .video-rem-i');

  const allDocuments = readText(path.join(CSS_DIR, 'all-documents.css'));
  assert.ok(allDocuments.includes('.docs-all {'), 'all-documents.css must carry the documents view block');
  assert.ok(allDocuments.includes('.docs-r-prog {'), 'all-documents.css must carry the .docs-r-prog rules');
  assert.ok(!AGORA_CSS.includes('.docs-r-prog {'), 'agora.css must no longer define .docs-r-prog');

  const networkCockpit = readText(path.join(CSS_DIR, 'network-cockpit.css'));
  assert.ok(networkCockpit.includes('.ov-sharing-dock'), 'network-cockpit.css must carry the sharing dock block');
  assert.ok(
    networkCockpit.includes('.ov-grid .glabel.humain.teammate'),
    'network-cockpit.css must carry the scene labels block',
  );
  assert.ok(!AGORA_CSS.includes('.ov-sharing-dock {'), 'agora.css must no longer define .ov-sharing-dock');

  const adminConsole = readText(path.join(CSS_DIR, 'admin-console.css'));
  assert.ok(adminConsole.includes('.adm-page'), 'admin-console.css must carry the /admin console block');
  assert.ok(
    adminConsole.includes('.adm-search, .adm-sort { font-size: 16px; }'),
    'admin-console.css must carry the pointer: coarse 16px rule for .adm-search/.adm-sort',
  );
  assert.ok(!AGORA_CSS.includes('.adm-page'), 'agora.css must no longer define .adm-page');
  assert.ok(!AGORA_CSS.includes('.adm-search'), 'agora.css pointer: coarse list must no longer carry .adm-search');
});

test('shared rules stay in agora.css (documents/sessions pills, network sheet, admin tab)', () => {
  assert.ok(AGORA_CSS.includes(':is(.docs-all, .ss-page)'), 'the shared :is(.docs-all, .ss-page) block must stay in agora.css');
  assert.ok(AGORA_CSS.includes('.ss-slot:disabled'), 'the shared .ss-slot rules must stay in agora.css');
  assert.ok(AGORA_CSS.includes('.ov-srow.clic'), 'the network session sheet rules must stay in agora.css');
  assert.ok(AGORA_CSS.includes('.ov-kv {'), 'the .ov-kv rules must stay in agora.css');
  assert.ok(AGORA_CSS.includes('.tab[data-view="admin"]'), 'the Admin tab rules must stay in agora.css');
});

test('legacy .plans purge: dead rules gone, live curve/delta/stack rules kept', () => {
  assert.ok(!AGORA_CSS.includes('.f-trend'), 'agora.css must no longer define .f-trend rules');
  assert.ok(!/#forfaits-conso\s+\.plan/.test(AGORA_CSS), 'agora.css must no longer define #forfaits-conso .plan rules');
  assert.ok(!/^\.plans \{ display: grid/m.test(AGORA_CSS), 'agora.css must no longer define the base .plans grid tile');
  assert.ok(!/^\.plan \{ display: contents/m.test(AGORA_CSS), 'agora.css must no longer define the base .plan contents rule');
  assert.ok(AGORA_CSS.includes('.f-curve-frame'), 'the .f-curve-frame rules reused by the plans popovers must stay');
  assert.ok(AGORA_CSS.includes('.f-delta'), 'the .f-delta rules reused by the plans popovers must stay');
  assert.ok(AGORA_CSS.includes('.state-stack'), 'the .state-stack rules must stay');
  assert.ok(
    AGORA_CSS.includes('#forfaits-conso { display: none; }'),
    'the #forfaits-conso display:none rule must stay',
  );
});

test('agora.css ratchet: frozen ceiling in architecture.test.mjs is a one-directional cap', () => {
  const arch = readText(ARCHITECTURE_TEST_PATH);
  const m = arch.match(/const FROZEN_AGORA_CSS_LINES = (\d+);/);
  assert.ok(m, 'architecture.test.mjs must declare FROZEN_AGORA_CSS_LINES');
  const frozen = Number(m[1]);
  const actual = lineCount(AGORA_CSS);
  // One-directional ratchet (architecture.test.mjs): shrinking below the
  // frozen ceiling passes as-is, only growth past it fails. Lowering the
  // frozen entry is a separate, deliberate step in the same change that
  // shrinks the file.
  assert.ok(actual <= frozen, `web/agora.css counts ${actual} lines > FROZEN_AGORA_CSS_LINES (${frozen}); move new styles to web/css/<screen>.css`);
  assert.ok(frozen <= AGORA_CSS_CEILING, `FROZEN_AGORA_CSS_LINES (${frozen}) exceeds the ${AGORA_CSS_CEILING} ceiling for web/agora.css`);
});
