// The screen types generated from the Go response types (api.generated.d.ts, written by
// `cd server && go run ./cmd/odea-webcontract`; CI fails when it is out of date):
// - a screen that names its route with Reply<'METHOD /path'> really calls that route;
// - the count of Untyped (a Go value without a type yet) only goes down;
// - the Usage row carries requests_measure, required, with its closed list of values.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';

const ROOT = new URL('../../', import.meta.url);
const GENERATED = readFileSync(new URL('tests/front/types/api.generated.d.ts', ROOT), 'utf8');
const CEILING = JSON.parse(readFileSync(new URL('tests/front/types/api-untyped-ceiling.json', ROOT), 'utf8'));
const WEB = new URL('web/js/', ROOT);
const MODULES = readdirSync(WEB).filter((f) => f.endsWith('.js'))
  .map((f) => ({ file: f, src: readFileSync(new URL(f, WEB), 'utf8') }));

const ROUTES = new Set([...GENERATED.matchAll(/^ {2}'([A-Z]+ [^']+)': /gm)].map((m) => m[1]));

/** The text between the parenthesis at `open` and its match. */
function balanced(src, open) {
  let depth = 0;
  for (let i = open; i < src.length; i++) {
    if (src[i] === '(') depth++;
    else if (src[i] === ')' && --depth === 0) return src.slice(open + 1, i);
  }
  return '';
}

/** Splits call arguments on top-level commas. */
function args(text) {
  const out = [];
  let depth = 0;
  let cur = '';
  for (const c of text) {
    if ('([{'.includes(c)) depth++;
    if (')]}'.includes(c)) depth--;
    if (c === ',' && depth === 0) { out.push(cur.trim()); cur = ''; } else cur += c;
  }
  out.push(cur.trim());
  return out;
}

/** The string and template literals of an expression, cut before any query string. */
function literals(expr) {
  return [...expr.matchAll(/'([^']*)'|"([^"]*)"|`([^`]*)`/g)]
    .map((m) => (m[1] ?? m[2] ?? m[3]).split('?')[0]);
}

/** Whether a literal path is the route path: `{param}` matches one `${…}` or plain segment. */
function samePath(literal, routePath) {
  const re = routePath.replace(/[.*+?^$()|[\]\\]/g, '\\$&').replace(/\\?\{[^}]+\\?\}|\{[^}]+\}/g, '[^/]+');
  return new RegExp(`^${re}$`).test(literal);
}

/** The literals an identifier path argument stands for: a const of the module, or what the
 * exported function that computed it returns. */
function resolved(name, src) {
  const def = src.match(new RegExp(`const ${name} = ([^;\\n]+)`));
  if (!def) return [];
  const call = def[1].match(/^(\w+)\(/);
  if (!call) return literals(def[1]);
  const owner = MODULES.find((m) => m.src.includes(`export function ${call[1]}(`));
  if (!owner) return [];
  const start = owner.src.indexOf(`export function ${call[1]}(`);
  const body = owner.src.slice(owner.src.indexOf('{', owner.src.indexOf(')', start)), owner.src.indexOf('\n}\n', start));
  return [...body.matchAll(/return ([^;]+);/g)].flatMap((m) => literals(m[1]));
}

const ANNOTATIONS = MODULES.flatMap(({ file, src }) => [...src.matchAll(/Reply<'([A-Z]+) ([^']+)'>/g)]
  .map((m) => ({ file, src, at: m.index, method: m[1], path: m[2] })));

test('the screens name at least the three routes of the first typed screens', () => {
  const named = new Set(ANNOTATIONS.map((a) => `${a.method} ${a.path}`));
  for (const r of ['GET /api/v3/ui/usage', 'GET /api/v3/ui/settings/auto-handoff', 'GET /api/v3/ui/people']) {
    assert.ok(named.has(r), `no module names ${r}`);
  }
});

test('every Reply<route> names a JSON route of the generated contract', () => {
  for (const a of ANNOTATIONS) {
    assert.ok(ROUTES.has(`${a.method} ${a.path}`), `${a.file}: ${a.method} ${a.path} is not in api.generated.d.ts`);
  }
});

test('a Reply<route> on an api() call types the route that call really reads', () => {
  let calls = 0;
  for (const a of ANNOTATIONS) {
    const rest = a.src.slice(a.at);
    const callAt = rest.search(/\bapi\(/);
    if (callAt < 0 || callAt > 200) continue; // a parameter or typedef, not a call site
    calls++;
    const [method, path] = args(balanced(rest, callAt + 3));
    assert.equal(method, `'${a.method}'`, `${a.file}: Reply<'${a.method} ${a.path}'> on an api(${method}, …) call`);
    const candidates = /^\w+$/.test(path) ? resolved(path, a.src) : literals(path);
    assert.ok(candidates.length > 0 && candidates.every((l) => samePath(l, a.path)),
      `${a.file}: Reply<'${a.method} ${a.path}'> on api(${method}, ${path}), which reads ${candidates.join(', ') || 'an unknown path'}`);
  }
  assert.ok(calls >= 3, `only ${calls} annotated api() calls found`);
});

test('the count of Untyped in the generated contract matches its descending ceiling', () => {
  const count = GENERATED.split('\n')
    .filter((l) => !/^\s*(\/\/|\/\*\*)/.test(l) && !l.startsWith('export type Untyped'))
    .reduce((n, l) => n + (l.match(/\bUntyped\b/g) || []).length, 0);
  assert.ok(count <= CEILING.untyped, `${count} Untyped, over the ceiling ${CEILING.untyped}: type the Go response instead`);
  assert.ok(count >= CEILING.untyped,
    `${count} Untyped, under the ceiling ${CEILING.untyped}: lower it in tests/front/types/api-untyped-ceiling.json`);
});

test('the Usage row carries requests_measure, required, with its closed list', () => {
  const row = GENERATED.match(/export interface UiUsageSessionItem \{[^}]*\}/);
  assert.ok(row, 'UiUsageSessionItem is missing');
  assert.match(row[0], /\n {2}requests_measure: DomainRequestsMeasure;\n/);
  assert.match(GENERATED, /export type DomainRequestsMeasure = 'measured' \| 'not_reported';/);
});
