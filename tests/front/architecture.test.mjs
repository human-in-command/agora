// Architecture ratchet for the zero-bundler web front end.
//
// Pure filesystem tests (node:test): neither DOM, nor server, nor browser.
//
// COMMAND (from repository root):
//   node --test tests/front/architecture.test.mjs

import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const TEST_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(TEST_DIR, '..', '..');
const WEB_DIR = path.join(REPO_ROOT, 'web');
const JS_DIR = path.join(WEB_DIR, 'js');
const CSS_DIR = path.join(WEB_DIR, 'css');
const SW_PATH = path.join(WEB_DIR, 'pwa', 'sw.js');
const INDEX_PATH = path.join(WEB_DIR, 'index.html');
const AGORA_CSS_PATH = path.join(WEB_DIR, 'agora.css');

function readText(filePath) {
  return readFileSync(filePath, 'utf8');
}

function listWithExt(dir, ext) {
  return readdirSync(dir).filter((f) => f.endsWith(ext)).sort();
}

// Line count matching Python splitlines(): a trailing newline does not
// produce an extra empty line. '' -> 0, 'a\n' -> 1, 'a\nb\n' -> 2.
function lineCount(content) {
  if (content === '') return 0;
  return content.split(/\r?\n/).length - (content.endsWith('\n') ? 1 : 0);
}

const REGEX_KEYWORDS = new Set([
  'return', 'typeof', 'case', 'delete', 'void', 'in', 'of',
  'instanceof', 'yield', 'await', 'else', 'do', 'new',
]);

// Remove comments (line and block) and string literals (single, double,
// backtick including template interpolations) and regex literals, so that
// what remains is executable code. Strings become '""', regexes '/x/'.
function stripCommentsStrings(src) {
  let out = '';
  let i = 0;
  const n = src.length;
  let prevSig = '';
  let prevWord = '';
  function regexAllowed() {
    if (prevSig === '') return true;
    if ('(,=:[!&|?;{}+-*%<>^~'.includes(prevSig)) return true;
    return REGEX_KEYWORDS.has(prevWord);
  }
  function skipString(q) {
    i += 1;
    while (i < n) {
      const ch = src[i];
      if (ch === '\\') { i += 2; continue; }
      if (q === '`' && ch === '$' && src[i + 1] === '{') {
        let depth = 1;
        i += 2;
        while (i < n && depth > 0) {
          const c2 = src[i];
          if (c2 === "'" || c2 === '"' || c2 === '`') { skipString(c2); continue; }
          if (c2 === '/' && src[i + 1] === '/') {
            const j = src.indexOf('\n', i);
            i = j === -1 ? n : j;
            continue;
          }
          if (c2 === '/' && src[i + 1] === '*') {
            const j = src.indexOf('*/', i + 2);
            i = j === -1 ? n : j + 2;
            continue;
          }
          if (c2 === '{') depth += 1;
          else if (c2 === '}') depth -= 1;
          i += 1;
        }
        continue;
      }
      if (ch === q) { i += 1; break; }
      if (ch === '\n' && q !== '`') break;
      i += 1;
    }
  }
  while (i < n) {
    const c = src[i];
    const d = i + 1 < n ? src[i + 1] : '';
    if (c === '/' && d === '/') {
      const j = src.indexOf('\n', i);
      i = j === -1 ? n : j;
      out += ' ';
      continue;
    }
    if (c === '/' && d === '*') {
      const j = src.indexOf('*/', i + 2);
      i = j === -1 ? n : j + 2;
      out += ' ';
      continue;
    }
    if (c === "'" || c === '"' || c === '`') {
      skipString(c);
      out += '""';
      prevSig = '"';
      prevWord = '';
      continue;
    }
    if (c === '/' && regexAllowed()) {
      i += 1;
      let inClass = false;
      while (i < n) {
        const ch = src[i];
        if (ch === '\\') { i += 2; continue; }
        if (ch === '[') inClass = true;
        else if (ch === ']') inClass = false;
        else if (ch === '/' && !inClass) { i += 1; break; }
        else if (ch === '\n') break;
        i += 1;
      }
      while (i < n && /[a-zA-Z]/.test(src[i])) i += 1;
      out += '/x/';
      prevSig = '/';
      prevWord = '';
      continue;
    }
    out += c;
    i += 1;
    if (!/\s/.test(c)) {
      if (/[\w$]/.test(c)) prevWord += c;
      else prevWord = '';
      prevSig = c;
    }
  }
  return out;
}

// Static import/export specifiers plus literal dynamic imports.
// Template-literal dynamic imports (vendor loaders) carry no literal
// specifier and are intentionally not captured.
function extractSpecifiers(content) {
  const specs = [];
  const patterns = [
    /\bimport\s+(?:[^'";]*?\s+from\s*)?['"]([^'"]+)['"]/g,
    /\bexport\s+[^'";]*?\bfrom\s*['"]([^'"]+)['"]/g,
    /\bimport\s*\(\s*['"]([^'"]+)['"]\s*\)/g,
  ];
  for (const re of patterns) {
    let m;
    while ((m = re.exec(content)) !== null) specs.push(m[1]);
  }
  return specs;
}

function resolveSpecifier(fromFile, spec) {
  if (spec.startsWith('./') || spec.startsWith('../')) {
    return path.resolve(path.dirname(fromFile), spec);
  }
  if (spec.startsWith('/static/')) {
    return path.join(WEB_DIR, spec.slice('/static/'.length));
  }
  return null;
}

// Standalone browser-global accesses. The lookbehind excludes property
// accesses such as overview.window.threads, where window is a data
// property, not the browser global.
function browserGlobalHits(stripped) {
  const patterns = [
    ['document.', /(?<![\w$.])document\./g],
    ['window.', /(?<![\w$.])window\./g],
    ['localStorage.', /(?<![\w$.])localStorage\./g],
    ['sessionStorage.', /(?<![\w$.])sessionStorage\./g],
    ['navigator.', /(?<![\w$.])navigator\./g],
    ['HTMLElement', /(?<![\w$.])HTMLElement\b/g],
    ['MutationObserver', /(?<![\w$.])MutationObserver\b/g],
    ['ResizeObserver', /(?<![\w$.])ResizeObserver\b/g],
    ['IntersectionObserver', /(?<![\w$.])IntersectionObserver\b/g],
  ];
  const hits = {};
  for (const [name, re] of patterns) {
    const count = [...stripped.matchAll(re)].length;
    if (count > 0) hits[name] = count;
  }
  return hits;
}

const JS_FILES = listWithExt(JS_DIR, '.js');
const CSS_FILES = listWithExt(CSS_DIR, '.css');
const INDEX_HTML = readText(INDEX_PATH);

// ---- Unit mini-tests on the guardrail logic itself ----

test('unit: lineCount follows splitlines semantics (no off-by-one on the final newline)', () => {
  assert.equal(lineCount(''), 0);
  assert.equal(lineCount('a'), 1);
  assert.equal(lineCount('a\n'), 1);
  assert.equal(lineCount('\n'), 1);
  assert.equal(lineCount('a\nb'), 2);
  assert.equal(lineCount('a\nb\n'), 2);
  assert.equal(lineCount('a\r\nb\r\n'), 2);
  assert.equal(lineCount('a\n\n'), 2);
});

test('unit: stripCommentsStrings removes comments and strings, keeps code', () => {
  const src = [
    '// window.location in a line comment',
    'const a = "window.x in a string";',
    '/* document.y in a block comment */',
    'const b = `template ${window.z} text`;',
    'const c = window.real;',
  ].join('\n');
  const stripped = stripCommentsStrings(src);
  assert.ok(!stripped.includes('window.location'), 'line comment must be stripped');
  assert.ok(!stripped.includes('window.x'), 'string literal must be stripped');
  assert.ok(!stripped.includes('document.y'), 'block comment must be stripped');
  assert.ok(!stripped.includes('window.z'), 'template interpolation is part of the literal');
  assert.ok(stripped.includes('window.real'), 'real code access must survive stripping');
});

test('unit: browser-global patterns catch globals but ignore properties named like globals', () => {
  const sample = 'window.location = a; overview.window.threads; document.title; x.localStorage.y; el.dataset.x;';
  const hits = browserGlobalHits(sample);
  assert.deepEqual(hits, { 'window.': 1, 'document.': 1 });
});

test('unit: extractSpecifiers captures static, re-export and literal dynamic imports only', () => {
  const code = [
    "import x from './a.js';",
    "import './b.js';",
    "export { y } from '../c.js';",
    "const p = import('./d.js');",
    'const q = import(`./e-${z}.js`);',
  ].join('\n');
  const specs = extractSpecifiers(code);
  assert.ok(specs.includes('./a.js'), 'static import from');
  assert.ok(specs.includes('./b.js'), 'side-effect import');
  assert.ok(specs.includes('../c.js'), 're-export');
  assert.ok(specs.includes('./d.js'), 'literal dynamic import');
  assert.ok(!specs.some((s) => s.includes('e-')), 'template dynamic import has no literal specifier');
});

// ---- Guardrail 1: Service Worker parity ----

test('guardrail 1: sw.js MODULES is exactly web/js/*.js (no missing, ghost or duplicate)', () => {
  const swText = readText(SW_PATH);
  const m = swText.match(/const MODULES\s*=\s*\[(.*?)\];/s);
  assert.ok(m, 'web/pwa/sw.js must declare const MODULES = [...]');
  const modules = [...m[1].matchAll(/'([^']+)'/g)].map((x) => x[1]);
  const dups = modules.filter((x, idx) => modules.indexOf(x) !== idx);
  assert.deepEqual(dups, [], `sw.js MODULES has duplicates: ${dups.join(', ')}`);
  const modSet = new Set(modules);
  const diskSet = new Set(JS_FILES);
  const missing = JS_FILES.filter((f) => !modSet.has(f));
  const ghost = modules.filter((f) => !diskSet.has(f));
  assert.deepEqual(missing, [], `web/js files missing from sw.js MODULES (add them there): ${missing.join(', ')}`);
  assert.deepEqual(ghost, [], `sw.js MODULES entries absent from web/js (remove them there): ${ghost.join(', ')}`);
});

// ---- Guardrail 2: CSS link parity ----

test('guardrail 2: index.html /static/css links are exactly web/css/*.css', () => {
  const links = [...INDEX_HTML.matchAll(/href="\/static\/css\/([^"]+\.css)"/g)].map((x) => x[1]);
  const dups = links.filter((x, idx) => links.indexOf(x) !== idx);
  assert.deepEqual(dups, [], `index.html duplicates css links: ${dups.join(', ')}`);
  const linkSet = new Set(links);
  const diskSet = new Set(CSS_FILES);
  const broken = links.filter((f) => !diskSet.has(f));
  const orphan = CSS_FILES.filter((f) => !linkSet.has(f));
  assert.deepEqual(broken, [], `index.html links stylesheets absent from web/css: ${broken.join(', ')}`);
  assert.deepEqual(orphan, [], `web/css stylesheets never linked from index.html: ${orphan.join(', ')}`);
});

// ---- Guardrail 3: zero bundler, no bare or unresolved import, no dead module ----

test('guardrail 3a: every import in web/js/*.js is relative and resolves to an existing file', () => {
  const bare = [];
  const unresolved = [];
  for (const f of JS_FILES) {
    const abs = path.join(JS_DIR, f);
    for (const spec of extractSpecifiers(readText(abs))) {
      const resolved = resolveSpecifier(abs, spec);
      if (resolved === null) {
        bare.push(`${f} -> ${spec}`);
      } else if (!existsSync(resolved)) {
        unresolved.push(`${f} -> ${spec} (resolved: ${path.relative(REPO_ROOT, resolved)})`);
      }
    }
  }
  assert.deepEqual(bare, [], `bare (non-relative) imports are forbidden, zero-bundler: ${bare.join('; ')}`);
  assert.deepEqual(unresolved, [], `imports that resolve to no existing file: ${unresolved.join('; ')}`);
});

test('guardrail 3b: every web/js/*.js is referenced by index.html or another web/js/*.js', () => {
  const referenced = new Set(
    [...INDEX_HTML.matchAll(/src="\/static\/js\/([^"]+)"/g)].map((x) => x[1]),
  );
  for (const f of JS_FILES) {
    const abs = path.join(JS_DIR, f);
    for (const spec of extractSpecifiers(readText(abs))) {
      const resolved = resolveSpecifier(abs, spec);
      if (resolved !== null && resolved.startsWith(JS_DIR + path.sep)) {
        referenced.add(path.basename(resolved));
      }
    }
  }
  const dead = JS_FILES.filter((f) => !referenced.has(f));
  assert.deepEqual(dead, [], `dead modules (referenced by neither index.html nor any web/js/*.js): ${dead.join(', ')}`);
});

// ---- Guardrail 4: *-pure.js boundary ----

test('guardrail 4a: *-pure.js files access no browser global after stripping comments and strings', () => {
  const violations = [];
  for (const f of JS_FILES.filter((x) => x.endsWith('-pure.js'))) {
    const stripped = stripCommentsStrings(readText(path.join(JS_DIR, f)));
    for (const [name, count] of Object.entries(browserGlobalHits(stripped))) {
      violations.push(`${f}: ${name} x${count}`);
    }
  }
  assert.deepEqual(violations, [], `*-pure.js must stay DOM-free, browser globals found after strip: ${violations.join('; ')}`);
});

test('guardrail 4b: *-pure.js files only import *-pure.js or the frozen allow-list', () => {
  const allowList = new Set(['outils.js', 'plan-metering.js', 'api-prices.js']);
  const bad = [];
  for (const f of JS_FILES.filter((x) => x.endsWith('-pure.js'))) {
    const abs = path.join(JS_DIR, f);
    for (const spec of extractSpecifiers(readText(abs))) {
      const base = spec.split('/').pop();
      if (!(base.endsWith('-pure.js') || allowList.has(base))) {
        bad.push(`${f} -> ${spec}`);
      }
    }
  }
  assert.deepEqual(bad, [], `from *-pure.js only *-pure.js or ./outils.js, ./plan-metering.js, ./api-prices.js may be imported: ${bad.join('; ')}`);
});

// ---- Guardrail 5: HTML hygiene and frozen innerHTML counts ----

test('guardrail 5a: index.html has no inline on*= handler and no inline style=', () => {
  const withoutComments = INDEX_HTML.replace(/<!--[\s\S]*?-->/g, '');
  const tags = withoutComments.match(/<[^>]+>/g) || [];
  const onHits = tags.filter((t) => /\son[a-zA-Z]+\s*=/.test(t));
  const styleHits = tags.filter((t) => /\sstyle\s*=/.test(t));
  assert.deepEqual(onHits, [], `inline event handlers are forbidden in index.html: ${onHits.join(' ')}`);
  assert.deepEqual(styleHits, [], `inline style attributes are forbidden in index.html: ${styleHits.join(' ')}`);
});

const FROZEN_INNERHTML = {
  'web/js/messages.js': 2,
  'web/js/network-scene.js': 1,
};

test('guardrail 5b: .innerHTML/.outerHTML/.insertAdjacentHTML occurrences stay frozen', () => {
  const counts = {};
  for (const f of JS_FILES) {
    const stripped = stripCommentsStrings(readText(path.join(JS_DIR, f)));
    const count = [...stripped.matchAll(/\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/g)].length;
    if (count > 0) counts[`web/js/${f}`] = count;
  }
  assert.deepEqual(
    counts,
    FROZEN_INNERHTML,
    `innerHTML-family occurrences must stay frozen at ${JSON.stringify(FROZEN_INNERHTML)}, got ${JSON.stringify(counts)} (use textContent or DOM nodes instead)`,
  );
});

// ---- Guardrail 6: size ratchet ----

const JS_CAP = 600;
const CSS_CAP = 500;
const FROZEN_AGORA_CSS_LINES = 9954;

// Exact line counts at main 217fbef for every pre-existing file above the cap.
// Lower an entry only by refactoring the file at or below the cap, in the
// same change. Keys are sorted.
const FROZEN_JS_OVER_CAP = {
  'admin.js': 646,
  'all-documents-pure.js': 703,
  'app.js': 1164,
  'attachments-pure.js': 656,
  'attachments.js': 1162,
  'core.js': 847,
  'decks-margin.js': 630,
  'decks-pure.js': 2433,
  'decks-screen.js': 4618,
  'documents-pure.js': 927,
  'documents-screen.js': 829,
  'documents.js': 839,
  'events-pure.js': 956,
  'for-you-pure.js': 733,
  'for-you.js': 2874,
  'machines-pure.js': 1406,
  'machines.js': 1171,
  'messages.js': 2503,
  'network-g5-pure.js': 2084,
  'network-pure.js': 2049,
  'network-scene.js': 5856,
  'network-style.js': 763,
  'network.js': 1831,
  'participant-picker.js': 1906,
  'participants.js': 799,
  'people.js': 1160,
  'plan-metering.js': 1057,
  'plans.js': 1172,
  'reactions-pure.js': 650,
  'readers.js': 1266,
  'repositories.js': 1893,
  'session-actions.js': 789,
  'sessions-pure.js': 607,
  'sessions.js': 990,
  'sketch.js': 783,
  'thread.js': 2600,
  'usage-pure.js': 779,
  'usage.js': 703,
  'viewer.js': 766,
  'wakeups-ui.js': 618,
};

const FROZEN_CSS_OVER_CAP = {
  'people.css': 873,
  'plans-ribbon.css': 1093,
  'repositories.css': 985,
  'thread-right-column.css': 506,
};

test('guardrail 6: size caps for new files, frozen tables for pre-existing over-cap files', () => {
  assert.deepEqual(
    Object.keys(FROZEN_JS_OVER_CAP),
    [...Object.keys(FROZEN_JS_OVER_CAP)].sort(),
    'FROZEN_JS_OVER_CAP keys must stay sorted',
  );
  assert.deepEqual(
    Object.keys(FROZEN_CSS_OVER_CAP),
    [...Object.keys(FROZEN_CSS_OVER_CAP)].sort(),
    'FROZEN_CSS_OVER_CAP keys must stay sorted',
  );

  const agoraLines = lineCount(readText(AGORA_CSS_PATH));
  assert.equal(
    agoraLines,
    FROZEN_AGORA_CSS_LINES,
    `web/agora.css is frozen at ${FROZEN_AGORA_CSS_LINES} lines (got ${agoraLines}); move new styles to web/css/<screen>.css`,
  );

  const jsOverCap = {};
  for (const f of JS_FILES) {
    if (f === 'i18n-pure.js') continue; // bilingual catalogue, explicitly exempt
    const n = lineCount(readText(path.join(JS_DIR, f)));
    if (n > JS_CAP) jsOverCap[f] = n;
  }
  assert.deepEqual(
    jsOverCap,
    FROZEN_JS_OVER_CAP,
    `pre-existing web/js files above ${JS_CAP} lines are frozen; a new or grown file above the cap must be split (got ${JSON.stringify(jsOverCap)})`,
  );

  const cssOverCap = {};
  for (const f of CSS_FILES) {
    const n = lineCount(readText(path.join(CSS_DIR, f)));
    if (n > CSS_CAP) cssOverCap[f] = n;
  }
  assert.deepEqual(
    cssOverCap,
    FROZEN_CSS_OVER_CAP,
    `pre-existing web/css files above ${CSS_CAP} lines are frozen; a new or grown sheet above the cap must be split (got ${JSON.stringify(cssOverCap)})`,
  );
});
