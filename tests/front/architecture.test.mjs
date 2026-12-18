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
const AGORA_CSS_PATH = path.join(WEB_DIR, 'odea.css');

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

// One-directional ratchet: a count at or below its frozen value (or cap)
// passes — shrinking never blocks CI — only growth past it fails.
function withinFrozenCap(actual, frozenOrCap) {
  return actual <= frozenOrCap;
}

// Remove HTML comments with a linear indexOf scan (no regex): keep the text
// before each '<!--' and skip to the matching '-->' (or to the end of the
// string when the comment is unclosed).
function stripHtmlComments(src) {
  let out = '';
  let pos = 0;
  for (;;) {
    const start = src.indexOf('<!--', pos);
    if (start === -1) {
      out += src.slice(pos);
      break;
    }
    out += src.slice(pos, start);
    const end = src.indexOf('-->', start + 4);
    if (end === -1) break;
    pos = end + 3;
  }
  return out;
}

const REGEX_KEYWORDS = new Set([
  'return', 'typeof', 'case', 'delete', 'void', 'in', 'of',
  'instanceof', 'yield', 'await', 'else', 'do', 'new',
]);

// Remove comments (line and block). With keepLiterals=false, string
// literals (single, double, backtick incl. interpolations) become '""'
// and regex literals become '/x/', leaving executable code only. With
// keepLiterals=true, literals are copied verbatim.
function stripCode(src, keepLiterals) {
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
      const start = i;
      skipString(c);
      out += keepLiterals ? src.slice(start, i) : '""';
      prevSig = '"';
      prevWord = '';
      continue;
    }
    if (c === '/' && regexAllowed()) {
      const start = i;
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
      out += keepLiterals ? src.slice(start, i) : '/x/';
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

// Comments stripped, literals kept verbatim (for import extraction).
function stripComments(src) {
  return stripCode(src, true);
}

// Comments and literals stripped (for browser-global and innerHTML scans).
function stripCommentsStrings(src) {
  return stripCode(src, false);
}

// Static import/export specifiers plus literal dynamic imports, extracted
// after stripping comments so an import mentioned in a comment never
// counts. Template-literal dynamic imports (vendor loaders) carry no
// literal specifier and are intentionally not captured.
function extractSpecifiers(content) {
  const cleaned = stripComments(content);
  const specs = [];
  const patterns = [
    /\bimport\s+(?:[^'";]*?\s+from\s*)?['"]([^'"]+)['"]/g,
    /\bexport\s+[^'";]*?\bfrom\s*['"]([^'"]+)['"]/g,
    /\bimport\s*\(\s*['"]([^'"]+)['"]\s*\)/g,
  ];
  for (const re of patterns) {
    let m;
    while ((m = re.exec(cleaned)) !== null) specs.push(m[1]);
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

test('unit: stripHtmlComments removes HTML comments, keeps the rest, tolerates an unclosed comment', () => {
  assert.equal(stripHtmlComments('a<!-- x -->b'), 'ab');
  assert.equal(stripHtmlComments('a<!-- x -->b<!-- y -->c'), 'abc');
  assert.equal(stripHtmlComments('no comment'), 'no comment');
  assert.equal(stripHtmlComments('a<!-- unclosed'), 'a');
  assert.equal(stripHtmlComments('<!--lead-->b'), 'b');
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
  const withComments = "// import fake from './fake.js';\n/* import fake2 from './fake2.js'; */\nimport real from './real.js';";
  assert.deepEqual(
    extractSpecifiers(withComments),
    ['./real.js'],
    'imports mentioned in comments must be ignored',
  );
});

test('unit: withinFrozenCap is one-directional (shrinking passes, growing fails)', () => {
  assert.equal(withinFrozenCap(989, 990), true, 'a file slimmed below its frozen count passes');
  assert.equal(withinFrozenCap(990, 990), true, 'an unchanged frozen file passes');
  assert.equal(withinFrozenCap(991, 990), false, 'a file grown past its frozen count fails');
  assert.equal(withinFrozenCap(600, 600), true, 'a new file at the cap passes');
  assert.equal(withinFrozenCap(601, 600), false, 'a new file over the cap fails');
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
  const withoutComments = stripHtmlComments(INDEX_HTML);
  const tags = withoutComments.match(/<[^>]+>/g) || [];
  const onHits = tags.filter((t) => /\son[a-zA-Z]+\s*=/.test(t));
  const styleHits = tags.filter((t) => /\sstyle\s*=/.test(t));
  assert.deepEqual(onHits, [], `inline event handlers are forbidden in index.html: ${onHits.join(' ')}`);
  assert.deepEqual(styleHits, [], `inline style attributes are forbidden in index.html: ${styleHits.join(' ')}`);
});

const FROZEN_INNERHTML = {
  'web/js/messages.js': 2,
  'web/js/network-curves.js': 1,
};

test('guardrail 5b: .innerHTML/.outerHTML/.insertAdjacentHTML never exceed the frozen counts', () => {
  const violations = [];
  for (const f of JS_FILES) {
    const rel = `web/js/${f}`;
    const stripped = stripCommentsStrings(readText(path.join(JS_DIR, f)));
    const count = [...stripped.matchAll(/\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/g)].length;
    const limit = FROZEN_INNERHTML[rel] ?? 0;
    if (!withinFrozenCap(count, limit)) {
      violations.push(`${rel}: ${count} > frozen ${limit}`);
    }
  }
  assert.deepEqual(
    violations,
    [],
    `innerHTML-family occurrences must never exceed the frozen counts ${JSON.stringify(FROZEN_INNERHTML)} (shrinking needs no table update): ${violations.join('; ')} (use textContent or DOM nodes instead)`,
  );
});

// ---- Guardrail 6: size ratchet ----

const JS_CAP = 600;
const CSS_CAP = 500;
const FROZEN_AGORA_CSS_LINES = 2452;

// Exact line counts at main 217fbef for every pre-existing file above the cap.
// Each entry is a maximum: a file may count at most its frozen entry, so
// shrinking passes CI with no table update. Lower an entry only by
// refactoring the file at or below the cap, in the same change. Keys sorted.
const FROZEN_JS_OVER_CAP = {
  'decks-pure.js': 2433,
  'decks-screen.js': 3456,
  'documents-pure.js': 927,
  'events-pure.js': 956,
  'machines-pure.js': 1406,
  'network-g5-pure.js': 2084,
  'network-pure.js': 2049,
  'network-scene.js': 4434,
};

const FROZEN_CSS_OVER_CAP = {};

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
  assert.ok(
    withinFrozenCap(agoraLines, FROZEN_AGORA_CSS_LINES),
    `web/odea.css may count at most ${FROZEN_AGORA_CSS_LINES} lines (got ${agoraLines}); move new styles to web/css/<screen>.css`,
  );

  const jsViolations = [];
  for (const f of JS_FILES) {
    if (f === 'i18n-pure.js') continue; // bilingual catalogue, explicitly exempt
    const n = lineCount(readText(path.join(JS_DIR, f)));
    const limit = FROZEN_JS_OVER_CAP[f] ?? JS_CAP;
    if (!withinFrozenCap(n, limit)) {
      jsViolations.push(`${f}: ${n} lines > ${limit} allowed`);
    }
  }
  assert.deepEqual(
    jsViolations,
    [],
    `web/js files may count at most ${JS_CAP} lines, or their frozen count if pre-existing over-cap (shrinking passes, growing fails): ${jsViolations.join('; ')} - split the file instead of raising a frozen entry`,
  );

  const cssViolations = [];
  for (const f of CSS_FILES) {
    const n = lineCount(readText(path.join(CSS_DIR, f)));
    const limit = FROZEN_CSS_OVER_CAP[f] ?? CSS_CAP;
    if (!withinFrozenCap(n, limit)) {
      cssViolations.push(`${f}: ${n} lines > ${limit} allowed`);
    }
  }
  assert.deepEqual(
    cssViolations,
    [],
    `web/css sheets may count at most ${CSS_CAP} lines, or their frozen count if pre-existing over-cap (shrinking passes, growing fails): ${cssViolations.join('; ')} - split the sheet instead of raising a frozen entry`,
  );
});

// ---- Guardrail 7: frozen tier-suffix parsing (:free / -free) ----

// Count heuristic third-tier suffix parsing on stripComments output (regex
// literals survive comment stripping). Hits are regex literals containing
// ":free" or "-free", and exact .endsWith/.includes checks on those suffix
// strings. Class names, data attributes and prose ("data-poll-free",
// ".pt-free", "is-free", "DOM-free") live in plain string literals or
// identifiers and are never matched.
function freeSuffixParsingHits(stripped) {
  // The (?<!\?) lookbehind keeps non-capturing groups such as /^(?:free|trial)$/
  // (whole-word free-plan matching, not suffix parsing) out of the count.
  let count = [...stripped.matchAll(/\/[^/\n]*(?<!\?)[:\-]free[^/\n]*\//g)].length;
  count += [...stripped.matchAll(/\.(?:endsWith|includes)\(\s*['"]([:\-]free)['"]\s*\)/g)].length;
  return count;
}

test('unit: freeSuffixParsingHits catches :free/-free parsing but not class names, attributes or comments', () => {
  const hit = (src) => freeSuffixParsingHits(stripComments(src));
  assert.equal(hit('const a = /(?::free|-free)\\b/i;'), 1, 'regex literal with :free or -free is caught');
  assert.equal(hit("if (/-free$/i.test(seg)) return seg.replace(/-free$/i, '');"), 2, 'test + replace regex literals both count');
  assert.equal(hit("if (m.endsWith(':free')) return true;"), 1, ".endsWith(':free') is caught");
  assert.equal(hit("if (m.includes('-free')) return true;"), 1, ".includes('-free') is caught");
  assert.equal(hit("// if (m.endsWith(':free')) return /-free$/;"), 0, 'mentions in comments are ignored');
  assert.equal(hit("h('input', { 'data-poll-free': true });"), 0, 'data-poll-free attribute is not parsing');
  assert.equal(hit("h('div', { class: 'pt-free' });"), 0, 'pt-free class name is not parsing');
  assert.equal(hit("const tier = c.billingTier === 'free' ? 'is-free' : '';"), 0, 'is-free class name is not parsing');
  assert.equal(hit('/* DOM-free pure logic */'), 0, 'DOM-free in a comment is ignored');
  assert.equal(hit('const FREE_PLAN_RE = /^(?:free|trial|gratuit|essai)$/i;'), 0, 'whole-word free-plan matching is not suffix parsing');
});

const FROZEN_FREE_SUFFIX_PARSING = {
  'web/js/model-pure.js': 2,
};

test('guardrail 7: :free/-free suffix parsing never exceeds the frozen counts', () => {
  assert.deepEqual(
    Object.keys(FROZEN_FREE_SUFFIX_PARSING),
    [...Object.keys(FROZEN_FREE_SUFFIX_PARSING)].sort(),
    'FROZEN_FREE_SUFFIX_PARSING keys must stay sorted',
  );
  const violations = [];
  for (const f of JS_FILES) {
    const rel = `web/js/${f}`;
    const count = freeSuffixParsingHits(stripComments(readText(path.join(JS_DIR, f))));
    const limit = FROZEN_FREE_SUFFIX_PARSING[rel] ?? 0;
    if (!withinFrozenCap(count, limit)) {
      violations.push(`${rel}: ${count} > frozen ${limit}`);
    }
  }
  assert.deepEqual(
    violations,
    [],
    `:free/-free suffix parsing must never exceed the frozen counts ${JSON.stringify(FROZEN_FREE_SUFFIX_PARSING)}; tier display belongs to model-pure.js only (use explicit plan metadata instead): ${violations.join('; ')}`,
  );
});

test('guardrail 8: every web/js/*-pure.js module is typechecked under tsconfig.check.json', () => {
  const tsconfig = JSON.parse(readText(path.join(TEST_DIR, 'tsconfig.check.json')));
  const listed = new Set(tsconfig.files);
  const pureFiles = JS_FILES.filter((f) => f.endsWith('-pure.js'));
  const missing = pureFiles.filter((f) => !listed.has(`../../web/js/${f}`));
  assert.deepEqual(
    missing,
    [],
    `pure modules absent from tsconfig.check.json: ${missing.join(', ')} — add them (sorted) to keep the 100% typecheck ratchet`,
  );
  const unchecked = pureFiles.filter((f) => !readText(path.join(JS_DIR, f)).match(/^\/\/ @ts-check/m));
  assert.deepEqual(
    unchecked,
    [],
    `pure modules without // @ts-check on line 1: ${unchecked.join(', ')}`,
  );
  const jsEntries = tsconfig.files.filter((f) => f.endsWith('.js'));
  const sortedCopy = [...jsEntries].sort();
  assert.deepEqual(
    jsEntries,
    sortedCopy,
    'the ../../web/js/*.js entries of tsconfig.check.json must stay sorted',
  );
  assert.equal(tsconfig.files[tsconfig.files.length - 1], './types/api.d.ts', './types/api.d.ts must stay last');
  const dead = tsconfig.files.filter((f) => f.endsWith('.js') && !existsSync(path.resolve(TEST_DIR, f)));
  assert.deepEqual(dead, [], `dead tsconfig.check.json entries: ${dead.join(', ')}`);
});

test('guardrail 9: no import cycle between *-pure.js modules', () => {
  // The dependency between pure modules goes one way: a shared concern
  // descends into the module both sides read (or a small third one), never a
  // pair of modules importing each other. No exception is declared.
  const pureFiles = JS_FILES.filter((f) => f.endsWith('-pure.js'));
  const importsOf = (f) =>
    [...readText(path.join(JS_DIR, f)).matchAll(/from '\.\/([\w.-]+\.js)'/g)]
      .map((m) => m[1])
      .filter((d) => d.endsWith('-pure.js') && pureFiles.includes(d));
  const graph = new Map(pureFiles.map((f) => [f, importsOf(f)]));
  const cycles = [];
  const walk = (node, trail) => {
    for (const dep of graph.get(node) || []) {
      if (trail.includes(dep)) {
        cycles.push([...trail.slice(trail.indexOf(dep)), dep].join(' -> '));
      } else if (trail.length < pureFiles.length) {
        walk(dep, [...trail, dep]);
      }
    }
  };
  for (const f of pureFiles) walk(f, [f]);
  assert.deepEqual(
    cycles,
    [],
    `import cycles between pure modules: ${[...new Set(cycles)].join(' ; ')} — move what both sides need into the lower module, or a small third one`,
  );
});
