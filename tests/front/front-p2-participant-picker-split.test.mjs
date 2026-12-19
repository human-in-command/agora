// Wave 4b Lot 2: structural checks for dismantling web/js/participant-picker.js
// (1906 lines -> cohesive <=600-line modules registered in sw.js) and removing
// participant-picker.js from FROZEN_JS_OVER_CAP in tests/front/architecture.test.mjs.
//
// COMMAND (from repository root):
//   node --test tests/front/front-p2-participant-picker-split.test.mjs

import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const TEST_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(TEST_DIR, '..', '..');
const JS_DIR = path.join(REPO_ROOT, 'web', 'js');
const SW_PATH = path.join(REPO_ROOT, 'web', 'pwa', 'sw.js');
const ARCH_PATH = path.join(TEST_DIR, 'architecture.test.mjs');

const JS_CAP = 600;

function readText(p) {
  return readFileSync(p, 'utf8');
}

function lineCount(content) {
  if (content === '') return 0;
  return content.split(/\r?\n/).length - (content.endsWith('\n') ? 1 : 0);
}

const PICKER_FILES = readdirSync(JS_DIR)
  .filter((f) => f === 'participant-picker.js' || (f.startsWith('participant-picker-') && f.endsWith('.js')))
  .sort();

const SUB_MODULES = PICKER_FILES.filter((f) => f !== 'participant-picker.js');

test('participant-picker.js and every split sibling module stay within the 600-line cap', () => {
  assert.ok(SUB_MODULES.length >= 3, `expected at least 3 split sibling modules, got ${SUB_MODULES.join(', ')}`);
  for (const file of PICKER_FILES) {
    const n = lineCount(readText(path.join(JS_DIR, file)));
    assert.ok(n <= JS_CAP, `${file} counts ${n} lines > ${JS_CAP} allowed`);
  }
});

test('every participant-picker module is registered in web/pwa/sw.js MODULES and imported by the facade', () => {
  const sw = readText(SW_PATH);
  const m = sw.match(/const MODULES\s*=\s*\[(.*?)\];/s);
  assert.ok(m, 'web/pwa/sw.js must declare const MODULES = [...]');
  const registered = new Set([...m[1].matchAll(/'([^']+)'/g)].map((x) => x[1]));
  for (const file of PICKER_FILES) {
    assert.ok(registered.has(file), `${file} must be registered in web/pwa/sw.js MODULES`);
  }
  const pickerSources = PICKER_FILES.map((file) => readText(path.join(JS_DIR, file))).join('\n');
  for (const sub of SUB_MODULES) {
    assert.ok(
      pickerSources.includes(`'./${sub}'`) || pickerSources.includes(`"./${sub}"`),
      `participant-picker modules must import sibling module ./${sub}`,
    );
  }
});

test('participant-picker.js preserves its 4 public exports and stays removed from FROZEN_JS_OVER_CAP', () => {
  const facade = readText(path.join(JS_DIR, 'participant-picker.js'));
  for (const fn of ['updateOffersOpen', 'participantsWindow', 'resumeAdd', 'openNewThread']) {
    assert.match(facade, new RegExp(`export\\s+(?:async\\s+)?function\\s+${fn}\\s*\\(`), `missing public export ${fn}`);
  }
  const arch = readText(ARCH_PATH);
  const tbl = arch.match(/const FROZEN_JS_OVER_CAP = \{([\s\S]*?)\};/);
  assert.ok(tbl, 'architecture.test.mjs must declare FROZEN_JS_OVER_CAP');
  assert.equal(
    tbl[1].includes("'participant-picker.js'"),
    false,
    'participant-picker.js must stay removed from FROZEN_JS_OVER_CAP',
  );
});

test('no participant-picker module reintroduces removed thread creation modes fields or innerHTML', () => {
  for (const file of PICKER_FILES) {
    const src = readText(path.join(JS_DIR, file));
    assert.equal(/corps\.modes\b/.test(src), false, `${file}: corps.modes forbidden`);
    assert.equal(/\bmodes:\s*\{/.test(src), false, `${file}: modes: { forbidden`);
    assert.equal(/\bmode:/.test(src), false, `${file}: mode: forbidden (lancement-604)`);
    assert.equal(/\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/.test(src), false, `${file}: innerHTML-family forbidden`);
  }
});
