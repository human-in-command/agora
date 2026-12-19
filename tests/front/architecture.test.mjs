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
const CEILINGS_PATH = path.join(TEST_DIR, 'architecture-ceilings.json');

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
// keepLiterals=true, literals are copied verbatim. With preserveNewlines=true,
// stripped spans keep their '\n' count so character positions stay on their
// original 1-based line numbers.
function stripCode(src, keepLiterals, preserveNewlines = false) {
  let out = '';
  let i = 0;
  const n = src.length;
  let prevSig = '';
  let prevWord = '';
  function newlinesOf(s) {
    if (!preserveNewlines) return '';
    let nl = '';
    for (let k = 0; k < s.length; k += 1) {
      if (s[k] === '\n') nl += '\n';
    }
    return nl;
  }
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
      const start = i;
      const j = src.indexOf('*/', i + 2);
      i = j === -1 ? n : j + 2;
      out += ' ' + newlinesOf(src.slice(start, i));
      continue;
    }
    if (c === "'" || c === '"' || c === '`') {
      const start = i;
      skipString(c);
      out += keepLiterals ? src.slice(start, i) : '""' + newlinesOf(src.slice(start, i));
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
      out += keepLiterals ? src.slice(start, i) : '/x/' + newlinesOf(src.slice(start, i));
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

function formatArchFailure(location, rule, whatToDo, guide) {
  return `${location}\n  Rule: ${rule}\n  What to do: ${whatToDo}\n  Guide: ${guide}`;
}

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

  const msg = formatArchFailure('web/js/example.js:12', 'sample rule', 'split helper', 'AGENT_GUIDES/screens.md');
  assert.ok(msg.includes('web/js/example.js:12') && msg.includes('Rule:') && msg.includes('What to do:') && msg.includes('Guide:'));
});

// ---- Guardrail 1: Service Worker parity ----

test('guardrail 1: sw.js MODULES is exactly web/js/*.js (no missing, ghost or duplicate)', () => {
  const swText = readText(SW_PATH);
  const m = swText.match(/const MODULES\s*=\s*\[(.*?)\];/s);
  assert.ok(m, formatArchFailure('web/pwa/sw.js:1', 'sw.js must declare const MODULES = [...]', 'restore const MODULES = [...] in web/pwa/sw.js', 'AGENT_GUIDES/screens.md'));
  const modules = [...m[1].matchAll(/'([^']+)'/g)].map((x) => x[1]);
  const dups = modules.filter((x, idx) => modules.indexOf(x) !== idx);
  assert.deepEqual(dups, [], formatArchFailure(`web/pwa/sw.js (${dups.join(', ')})`, 'sw.js MODULES must have no duplicate entries', 'remove duplicate entries from MODULES in web/pwa/sw.js', 'AGENT_GUIDES/screens.md'));
  const modSet = new Set(modules);
  const diskSet = new Set(JS_FILES);
  const missing = JS_FILES.filter((f) => !modSet.has(f));
  const ghost = modules.filter((f) => !diskSet.has(f));
  assert.deepEqual(missing, [], formatArchFailure(`web/pwa/sw.js (${missing.join(', ')})`, 'every web/js/*.js module must be registered in sw.js MODULES', 'add the missing module path(s) to MODULES in web/pwa/sw.js', 'AGENT_GUIDES/screens.md'));
  assert.deepEqual(ghost, [], formatArchFailure(`web/pwa/sw.js (${ghost.join(', ')})`, 'sw.js MODULES must not reference deleted files', 'remove the ghost entry(ies) from MODULES in web/pwa/sw.js', 'AGENT_GUIDES/screens.md'));
});

// ---- Guardrail 2: CSS link parity ----

test('guardrail 2: index.html /static/css links are exactly web/css/*.css', () => {
  const links = [...INDEX_HTML.matchAll(/href="\/static\/css\/([^"]+\.css)"/g)].map((x) => x[1]);
  const dups = links.filter((x, idx) => links.indexOf(x) !== idx);
  assert.deepEqual(dups, [], formatArchFailure(`web/index.html (${dups.join(', ')})`, 'index.html must not duplicate CSS links', 'remove duplicate stylesheet <link> tags from web/index.html', 'AGENT_GUIDES/screens.md'));
  const linkSet = new Set(links);
  const diskSet = new Set(CSS_FILES);
  const broken = links.filter((f) => !diskSet.has(f));
  const orphan = CSS_FILES.filter((f) => !linkSet.has(f));
  assert.deepEqual(broken, [], formatArchFailure(`web/index.html (${broken.join(', ')})`, 'index.html must only link stylesheets present in web/css/', 'remove broken <link> tags or restore the missing CSS file(s)', 'AGENT_GUIDES/screens.md'));
  assert.deepEqual(orphan, [], formatArchFailure(`web/css/ (${orphan.join(', ')})`, 'every web/css/*.css stylesheet must be linked from index.html', 'add <link rel="stylesheet" href="/static/css/..."> in web/index.html', 'AGENT_GUIDES/screens.md'));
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
  assert.deepEqual(bare, [], formatArchFailure(bare.join('; '), 'bare (non-relative) imports are forbidden in zero-bundler web/', 'use a relative path (./ or ../) for the import specifier', 'AGENT_GUIDES/screens.md'));
  assert.deepEqual(unresolved, [], formatArchFailure(unresolved.join('; '), 'every ES module import must resolve to an existing file', 'fix the import path or restore the target file', 'AGENT_GUIDES/screens.md'));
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
  assert.deepEqual(dead, [], formatArchFailure(dead.join(', '), 'every web/js/*.js module must be reachable from index.html', 'import the module where it is used or delete the dead file', 'AGENT_GUIDES/screens.md'));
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
  assert.deepEqual(violations, [], formatArchFailure(violations.join('; '), '*-pure.js modules must stay DOM-free (no browser globals)', 'move DOM/browser access to the display module and pass plain values into *-pure.js', 'AGENT_GUIDES/screens.md'));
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
  assert.deepEqual(bad, [], formatArchFailure(bad.join('; '), '*-pure.js may only import *-pure.js or the frozen allow-list', 'extract pure helpers into a *-pure.js module instead of importing a DOM module', 'AGENT_GUIDES/screens.md'));
});

// ---- Guardrail 5: HTML hygiene and frozen innerHTML counts ----

test('guardrail 5a: index.html has no inline on*= handler and no inline style=', () => {
  const withoutComments = stripHtmlComments(INDEX_HTML);
  const tags = withoutComments.match(/<[^>]+>/g) || [];
  const onHits = tags.filter((t) => /\son[a-zA-Z]+\s*=/.test(t));
  const styleHits = tags.filter((t) => /\sstyle\s*=/.test(t));
  assert.deepEqual(onHits, [], formatArchFailure(`web/index.html (${onHits.join(' ')})`, 'inline on*= event handlers are forbidden in index.html', 'attach event listeners with addEventListener in JS instead of inline attributes', 'AGENT_GUIDES/screens.md'));
  assert.deepEqual(styleHits, [], formatArchFailure(`web/index.html (${styleHits.join(' ')})`, 'inline style= attributes are forbidden in index.html', 'move styles to web/css/*.css using design tokens', 'AGENT_GUIDES/styles.md'));
});

const FROZEN_INNERHTML = {
  'web/js/messages.js': 2,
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
    formatArchFailure(
      violations.join('; '),
      'innerHTML/outerHTML/insertAdjacentHTML occurrences must never exceed the frozen counts',
      'build DOM nodes or set textContent instead of raw HTML injection',
      'AGENT_GUIDES/screens.md',
    ),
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
  'documents-pure.js': 927,
  'machines-pure.js': 1406,
  'network-g5-pure.js': 2084,
  'network-pure.js': 2049,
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
    formatArchFailure(
      `web/odea.css:1 (${agoraLines} lines > ${FROZEN_AGORA_CSS_LINES})`,
      'web/odea.css must not grow past its frozen line cap',
      'move new styles to web/css/<screen>.css',
      'AGENT_GUIDES/screens.md',
    ),
  );

  const jsViolations = [];
  for (const f of JS_FILES) {
    if (f === 'i18n-pure.js') continue; // bilingual catalogue, explicitly exempt
    const n = lineCount(readText(path.join(JS_DIR, f)));
    const limit = FROZEN_JS_OVER_CAP[f] ?? JS_CAP;
    if (!withinFrozenCap(n, limit)) {
      jsViolations.push(`web/js/${f}:1 (${n} lines > ${limit} allowed)`);
    }
  }
  assert.deepEqual(
    jsViolations,
    [],
    formatArchFailure(
      jsViolations.join('; '),
      `web/js files must stay at most ${JS_CAP} lines (or their frozen cap)`,
      'split the file into smaller single-responsibility modules instead of raising the frozen cap',
      'AGENT_GUIDES/screens.md',
    ),
  );

  const cssViolations = [];
  for (const f of CSS_FILES) {
    const n = lineCount(readText(path.join(CSS_DIR, f)));
    const limit = FROZEN_CSS_OVER_CAP[f] ?? CSS_CAP;
    if (!withinFrozenCap(n, limit)) {
      cssViolations.push(`web/css/${f}:1 (${n} lines > ${limit} allowed)`);
    }
  }
  assert.deepEqual(
    cssViolations,
    [],
    formatArchFailure(
      cssViolations.join('; '),
      `web/css sheets must stay at most ${CSS_CAP} lines (or their frozen cap)`,
      'split the stylesheet by screen/panel instead of raising the frozen cap',
      'AGENT_GUIDES/screens.md',
    ),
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
    formatArchFailure(
      violations.join('; '),
      ':free/-free suffix parsing must never exceed the frozen counts',
      'read explicit plan metadata from model-pure.js instead of parsing :free/-free suffixes',
      'AGENT_GUIDES/axioms.md#the-model',
    ),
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
    formatArchFailure(
      [...new Set(cycles)].join(' ; '),
      '*-pure.js modules must have no import cycles',
      'move shared helpers into the lower module or extract a small shared *-pure.js module',
      'AGENT_GUIDES/screens.md',
    ),
  );
});

// ---- Guardrail 10: JS function length ceiling ----

const JS_FUNCTION_CAP = 120;

// Return the longest declared function or block-body arrow function in src
// (1-based startLine and inclusive line span). Comments, string literals,
// template literals and regex literals are stripped while keeping line numbers
// intact.
function longestJsFunction(src) {
  const cleaned = stripCode(src, false, true);
  const n = cleaned.length;
  const lineOf = new Int32Array(n + 1);
  let curLine = 1;
  for (let k = 0; k < n; k += 1) {
    lineOf[k] = curLine;
    if (cleaned[k] === '\n') curLine += 1;
  }
  lineOf[n] = curLine;

  function matchBrace(openIdx) {
    let depth = 1;
    let j = openIdx + 1;
    while (j < n && depth > 0) {
      if (cleaned[j] === '{') depth += 1;
      else if (cleaned[j] === '}') depth -= 1;
      j += 1;
    }
    return depth === 0 ? j - 1 : -1;
  }

  let best = { name: '', startLine: 0, lines: 0 };
  const seenOpen = new Set();

  const fnRe = /\bfunction\s*\*?\s*([A-Za-z_$][\w$]*)?\s*\(/g;
  let m;
  while ((m = fnRe.exec(cleaned)) !== null) {
    let depth = 1;
    let j = m.index + m[0].length;
    while (j < n && depth > 0) {
      if (cleaned[j] === '(') depth += 1;
      else if (cleaned[j] === ')') depth -= 1;
      j += 1;
    }
    if (depth !== 0) continue;
    while (j < n && /\s/.test(cleaned[j])) j += 1;
    if (cleaned[j] === '{') {
      seenOpen.add(j);
      const closeIdx = matchBrace(j);
      if (closeIdx !== -1) {
        const startLine = lineOf[m.index];
        const span = lineOf[closeIdx] - startLine + 1;
        if (span > best.lines) {
          best = { name: m[1] || '<anonymous>', startLine, lines: span };
        }
      }
    }
  }

  const arrowRe = /=>\s*\{/g;
  while ((m = arrowRe.exec(cleaned)) !== null) {
    const openIdx = m.index + m[0].length - 1;
    if (seenOpen.has(openIdx)) continue;
    seenOpen.add(openIdx);
    const closeIdx = matchBrace(openIdx);
    if (closeIdx !== -1) {
      const startLine = lineOf[m.index];
      const span = lineOf[closeIdx] - startLine + 1;
      if (span > best.lines) {
        best = { name: '<arrow>', startLine, lines: span };
      }
    }
  }

  // Shorthand object/class methods: `foo(...) {`, `async foo(...) {`,
  // `get foo() {`, `set foo(v) {`, `static foo(...) {`, `*foo(...) {`.
  // In valid JS, `ident(...) {` can only be a control-flow statement, a
  // `function` declaration (handled above), or a shorthand method definition.
  const controlKeywords = new Set(['if', 'for', 'while', 'switch', 'catch', 'with', 'function']);
  const methodRe = /(?:^|[\n{;,])\s*(?:(?:static|async|get|set)\s+)*\*?\s*([A-Za-z_$][\w$]*)\s*\(/g;
  while ((m = methodRe.exec(cleaned)) !== null) {
    const name = m[1];
    if (controlKeywords.has(name)) continue;
    let depth = 1;
    let j = m.index + m[0].length;
    while (j < n && depth > 0) {
      if (cleaned[j] === '(') depth += 1;
      else if (cleaned[j] === ')') depth -= 1;
      j += 1;
    }
    if (depth !== 0) continue;
    while (j < n && /\s/.test(cleaned[j])) j += 1;
    if (cleaned[j] === '{' && !seenOpen.has(j)) {
      seenOpen.add(j);
      const closeIdx = matchBrace(j);
      if (closeIdx !== -1) {
        const nameIdx = cleaned.indexOf(name, m.index);
        const startLine = lineOf[nameIdx >= 0 ? nameIdx : m.index];
        const span = lineOf[closeIdx] - startLine + 1;
        if (span > best.lines) {
          best = { name, startLine, lines: span };
        }
      }
    }
  }
  return best;
}

// ---- Guardrail 11: JS import cycle ceiling ----

// Tarjan's strongly connected components algorithm. Returns a Map of node ->
// count of outgoing edges staying inside the same cycle SCC (0 for acyclic
// nodes, omitted from the returned Map).
function importCycleEdgeCounts(graph) {
  let index = 0;
  const stack = [];
  const onStack = new Set();
  const indices = new Map();
  const lowlink = new Map();
  const sccs = [];

  function strongconnect(v) {
    indices.set(v, index);
    lowlink.set(v, index);
    index += 1;
    stack.push(v);
    onStack.add(v);
    for (const w of graph.get(v) || []) {
      if (!indices.has(w)) {
        strongconnect(w);
        lowlink.set(v, Math.min(lowlink.get(v), lowlink.get(w)));
      } else if (onStack.has(w)) {
        lowlink.set(v, Math.min(lowlink.get(v), indices.get(w)));
      }
    }
    if (lowlink.get(v) === indices.get(v)) {
      const scc = [];
      let w;
      do {
        w = stack.pop();
        onStack.delete(w);
        scc.push(w);
      } while (w !== v);
      if (scc.length > 1 || (graph.get(v) || []).includes(v)) {
        sccs.push(scc);
      }
    }
  }

  for (const node of graph.keys()) {
    if (!indices.has(node)) strongconnect(node);
  }

  const counts = new Map();
  for (const scc of sccs) {
    const sccSet = new Set(scc);
    for (const node of scc) {
      const backEdges = (graph.get(node) || []).filter((dep) => sccSet.has(dep)).length;
      if (backEdges > 0) counts.set(node, backEdges);
    }
  }
  return counts;
}

// ---- Guardrail 12: JS French identifier ceiling ----

// Closed list of unambiguously French words (matching Go's
// frenchIdentifierWords in server/internal/architecture_ceilings_test.go).
const FRENCH_IDENTIFIER_WORDS = new Set([
  'accueil', 'actif', 'actifs', 'afficher', 'ajout', 'ajouter',
  'alerte', 'alertes', 'ancien', 'ancienne', 'annuler', 'apercu',
  'appel', 'appels', 'attente', 'aucun', 'aucune', 'auteur',
  'autres', 'avec',
  'bascule', 'basculer', 'besoin', 'bienvenue', 'blocs',
  'boite', 'bordure', 'bouton', 'boutons', 'brouillon', 'brouillons',
  'cacher', 'cadre', 'calculer', 'carte', 'cartes', 'categorie',
  'champ', 'champs', 'charger', 'chargement', 'chemin', 'chemins',
  'chercher', 'choix', 'cible', 'cibles', 'cle', 'cles',
  'clore', 'cloture', 'colonne', 'colonnes', 'commande', 'commandes',
  'compte', 'comptes', 'connecte', 'connecteur', 'connecteurs',
  'connexion', 'contenu', 'contenus', 'couleur', 'couleurs',
  'courant', 'courriel', 'cout', 'couts', 'creer', 'critere', 'criteres',
  'debut', 'decalage', 'deconnexion', 'defaut', 'defiler', 'defilement',
  'delai', 'demande', 'demandes', 'demander', 'demarrage', 'demarrer',
  'depasse', 'deplacer', 'depot', 'depots', 'dernier', 'derniere',
  'destinataire', 'destinataires', 'deverrouiller', 'disponible', 'disponibles',
  'donnee', 'donnees', 'dossiers', 'droit', 'droits', 'duree',
  'echec', 'echecs', 'ecran', 'ecrans', 'ecrire', 'ecriture',
  'effacer', 'emetteur', 'emplacement', 'enregistrer', 'entree', 'entrees',
  'envoyer', 'envoi', 'epingle', 'epingler', 'equipe', 'equipes',
  'erreur', 'erreurs', 'espace', 'espaces', 'essai', 'etat', 'etats',
  'etiquette', 'etiquettes', 'evenement', 'evenements', 'expediteur',
  'fenetre', 'fenetres', 'ferme', 'fermer', 'fermeture', 'feuille',
  'fiche', 'fiches', 'fichier', 'fichiers', 'fil', 'fils',
  'filtre', 'filtres', 'filtrer', 'fleche', 'formulaire',
  'fournisseur', 'fournisseurs',
  'garder', 'gauche', 'generer', 'gestion', 'grille',
  'groupe', 'groupes', 'grouper', 'guichet',
  'hauteur', 'heure', 'heures', 'historique', 'hors', 'hote', 'hotes',
  'humain', 'humains',
  'icone', 'icones', 'identifiant', 'identifiants', 'identite', 'identites',
  'inconnu', 'inconnue', 'initialiser', 'inscrire', 'interdit',
  'jauge', 'jauges', 'jeton', 'jetons', 'joindre', 'jour', 'jours',
  'lancement', 'lancer', 'langue', 'langues', 'largeur',
  'lecteur', 'lecture', 'legende', 'libelle', 'libelles',
  'liens', 'ligne', 'lignes', 'limite', 'limites', 'lire',
  'liste', 'listes', 'lister', 'livraison', 'livrer',
  'marge', 'marquer', 'marqueur', 'masquer',
  'membre', 'membres', 'memoire', 'mesure', 'mesurer',
  'metrique', 'metriques', 'mettre', 'milieu', 'modele', 'modeles',
  'mois', 'montrer', 'mots',
  'naviguer', 'nettoyer', 'niveau', 'niveaux', 'noeud', 'noeuds',
  'nom', 'noms', 'nombre', 'nonlu', 'nonlus', 'nouveau', 'nouvelle',
  'numero',
  'objet', 'objets', 'obtenir', 'onglet', 'onglets', 'ordre',
  'outil', 'outils', 'ouvert', 'ouverte', 'ouverts', 'ouvrir',
  'panneau', 'panneaux', 'paquet', 'parametre', 'parametres',
  'partage', 'partager', 'partages', 'passerelle', 'periode', 'permis',
  'personne', 'personnes', 'plafond', 'plafonds', 'plage',
  'poids', 'portee', 'poste', 'postes', 'precedente', 'prefixe',
  'premier', 'premiere', 'preuve', 'priorite', 'prive', 'privee',
  'prochain', 'prochaine', 'profil', 'profils', 'projet', 'projets',
  'publier', 'puce', 'puces',
  'quitter',
  'rafraichir', 'raison', 'raisons', 'rappel', 'rappels',
  'recevoir', 'recherche', 'rechercher', 'recu', 'recus',
  'reduire', 'reduit', 'refus', 'refuser', 'reglage', 'reglages',
  'regle', 'regles', 'rejoindre', 'relais', 'releve', 'releves',
  'remarque', 'remarques', 'remplacer', 'rendu', 'renommer', 'renvoyer',
  'repertoire', 'repondre', 'reponse', 'reponses', 'reprendre',
  'requete', 'requetes', 'reseau', 'restant', 'restants', 'restaurer',
  'resultat', 'resultats', 'retirer', 'retour', 'reussi',
  'reveil', 'reveils', 'reveiller', 'revoquer', 'ruban',
  'saisie', 'saisir', 'sauvegarde', 'sauvegarder',
  'seconde', 'secondes', 'selectionner', 'semaine', 'separateur',
  'serveur', 'serveurs', 'seuil', 'seuils', 'sigle', 'signe', 'signes',
  'silencieux', 'sombre', 'sommaire', 'sortie', 'sourdine', 'sous',
  'statut', 'statuts', 'suivant', 'suivante', 'suivi', 'suivre',
  'sujet', 'sujets', 'supprimer', 'systeme',
  'tache', 'taches', 'taille', 'teinte', 'teintes',
  'telecharger', 'telechargement', 'telemetrie', 'temps', 'terminer',
  'texte', 'textes', 'tiroir', 'titre', 'titres', 'toile',
  'touche', 'touches', 'tous', 'tout', 'toutes', 'traduire',
  'traduction', 'traiter', 'travail', 'travaille', 'travailler',
  'trier', 'trouver', 'tuile', 'tuiles',
  'unite', 'unites', 'utilisateur', 'utilisateurs',
  'valeur', 'valeurs', 'valide', 'valider', 'veille', 'verifier',
  'verrou', 'verrouiller', 'vide', 'vider', 'visibilite',
  'visionneuse', 'visite', 'voir', 'voisinage', 'volet', 'volets',
  'vue', 'vues',
]);

function splitIdentifierWords(ident) {
  const words = [];
  for (const part of ident.split('_')) {
    if (!part) continue;
    let start = 0;
    for (let i = 1; i < part.length; i += 1) {
      const prevLower = part[i - 1] >= 'a' && part[i - 1] <= 'z';
      const curUpper = part[i] >= 'A' && part[i] <= 'Z';
      const prevUpper = part[i - 1] >= 'A' && part[i - 1] <= 'Z';
      const nextLower = i + 1 < part.length && part[i + 1] >= 'a' && part[i + 1] <= 'z';
      if ((prevLower && curUpper) || (prevUpper && curUpper && nextLower)) {
        words.push(part.slice(start, i).toLowerCase());
        start = i;
      }
    }
    words.push(part.slice(start).toLowerCase());
  }
  return words;
}

function isFrenchIdentifier(name) {
  if (!name || name === '_') return false;
  if (/[^\x00-\x7F]/.test(name)) return true;
  return splitIdentifierWords(name).some((w) => FRENCH_IDENTIFIER_WORDS.has(w));
}

// Count declared JS identifiers (function, const, let, var, class) whose name
// is French or non-ASCII, on comment- and string-stripped source.
function countJsFrenchIdentifiers(stripped) {
  const declRe = /\b(?:function\s*\*?|const|let|var|class)\s+([A-Za-z_$\u00C0-\u024F][\w$\u00C0-\u024F]*)/g;
  let count = 0;
  let m;
  while ((m = declRe.exec(stripped)) !== null) {
    if (isFrenchIdentifier(m[1])) count += 1;
  }
  return count;
}

test('unit: longestJsFunction measures declared, arrow and shorthand methods accurately and ignores control flow', () => {
  const src = [
    'if (true) {',
    '  for (let i = 0; i < 3; i += 1) {',
    '    console.log(i);',
    '  }',
    '}',
    '/* multi',
    '   line',
    '   comment */',
    'export function longFn(x) {',
    '  const s = `a',
    '  b`;',
    '  return x + s;',
    '}',
    'const obj = {',
    '  async renderItem(a) {',
    '    const x = 1;',
    '    const y = 2;',
    '    const z = 3;',
    '    return a + x + y + z;',
    '  },',
    '};',
  ].join('\n');
  assert.deepEqual(longestJsFunction(src), { name: 'renderItem', startLine: 15, lines: 6 });
});

test('unit: importCycleEdgeCounts returns 0 for acyclic graphs and intra-SCC edge counts for cycles', () => {
  const acyclic = new Map([['a.js', ['b.js']], ['b.js', ['c.js']], ['c.js', []]]);
  assert.equal(importCycleEdgeCounts(acyclic).size, 0);

  const cyclic = new Map([
    ['a.js', ['b.js', 'leaf.js']],
    ['b.js', ['a.js']],
    ['leaf.js', []],
    ['self.js', ['self.js']],
  ]);
  const counts = importCycleEdgeCounts(cyclic);
  assert.equal(counts.get('a.js'), 1);
  assert.equal(counts.get('b.js'), 1);
  assert.equal(counts.get('leaf.js'), undefined);
  assert.equal(counts.get('self.js'), 1);
});

test('unit: countJsFrenchIdentifiers catches French declarations and ignores English, comments, strings and wire fields', () => {
  const sample = [
    '// const titre = "raison";',
    'const title = "bonjour texte";',
    'const sansSerif = 1;',
    'const pourOver = 2;',
    'const dossierId = 3;',
    'const tableauName = 4;',
    'const versB = ev.raison;',
    'function loadDepots() {}',
    'const pxByUnite = 1;',
    'let état = 0;',
  ].join('\n');
  assert.equal(countJsFrenchIdentifiers(stripCommentsStrings(sample)), 3);
});

const ARCHITECTURE_CEILINGS = JSON.parse(readText(CEILINGS_PATH));

test('guardrail 10: JS function length never exceeds 120 lines or the per-file frozen ceiling', () => {
  const frozen = ARCHITECTURE_CEILINGS.max_function_lines;
  assert.deepEqual(
    Object.keys(frozen),
    [...Object.keys(frozen)].sort(),
    'architecture-ceilings.json max_function_lines keys must stay sorted',
  );
  const violations = [];
  for (const f of JS_FILES) {
    const best = longestJsFunction(readText(path.join(JS_DIR, f)));
    const limit = frozen[f] ?? JS_FUNCTION_CAP;
    if (!withinFrozenCap(best.lines, limit)) {
      violations.push(`${f}:${best.startLine} ${best.name} (${best.lines} lines > ${limit} allowed)`);
    }
  }
  assert.deepEqual(
    violations,
    [],
    formatArchFailure(
      violations.join('; '),
      `JS functions must stay at most ${JS_FUNCTION_CAP} lines (or the file's frozen ceiling)`,
      'extract smaller single-purpose functions instead of raising the frozen ceiling',
      'AGENT_GUIDES/axioms.md#the-code',
    ),
  );
});

test('guardrail 11: JS import cycles never exceed the per-file frozen intra-cycle edge ceilings', () => {
  const frozen = ARCHITECTURE_CEILINGS.import_cycle_edges;
  assert.deepEqual(
    Object.keys(frozen),
    [...Object.keys(frozen)].sort(),
    'architecture-ceilings.json import_cycle_edges keys must stay sorted',
  );
  const jsSet = new Set(JS_FILES);
  const graph = new Map();
  for (const f of JS_FILES) {
    const abs = path.join(JS_DIR, f);
    const deps = new Set();
    for (const spec of extractSpecifiers(readText(abs))) {
      const resolved = resolveSpecifier(abs, spec);
      if (resolved !== null && resolved.startsWith(JS_DIR + path.sep)) {
        const base = path.basename(resolved);
        if (jsSet.has(base)) deps.add(base);
      }
    }
    graph.set(f, [...deps].sort());
  }
  const counts = importCycleEdgeCounts(graph);
  const violations = [];
  for (const f of JS_FILES) {
    const actual = counts.get(f) ?? 0;
    const limit = frozen[f] ?? 0;
    if (!withinFrozenCap(actual, limit)) {
      violations.push(`${f}: ${actual} intra-cycle import(s) > ${limit} allowed`);
    }
  }
  assert.deepEqual(
    violations,
    [],
    formatArchFailure(
      violations.join('; '),
      'JS import cycles must not exceed the frozen per-file ceilings (new files must have 0)',
      'break the cycle by extracting shared functions into a lower module',
      'AGENT_GUIDES/screens.md',
    ),
  );
});

test('guardrail 12: JS French identifier declarations never exceed the per-file frozen ceilings', () => {
  const frozen = ARCHITECTURE_CEILINGS.french_identifiers;
  assert.deepEqual(
    Object.keys(frozen),
    [...Object.keys(frozen)].sort(),
    'architecture-ceilings.json french_identifiers keys must stay sorted',
  );
  const violations = [];
  for (const f of JS_FILES) {
    const count = countJsFrenchIdentifiers(stripCommentsStrings(readText(path.join(JS_DIR, f))));
    const limit = frozen[f] ?? 0;
    if (!withinFrozenCap(count, limit)) {
      violations.push(`${f}: ${count} French identifier(s) > ${limit} allowed`);
    }
  }
  assert.deepEqual(
    violations,
    [],
    formatArchFailure(
      violations.join('; '),
      'all JS identifiers must be in English (new files must have 0 French identifiers)',
      'rename the French identifier(s) to English',
      'AGENT_GUIDES/interface-texts.md',
    ),
  );
});
