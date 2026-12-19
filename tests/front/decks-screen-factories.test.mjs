// The deck screen is cut into factories (lot B5): `createX({ deps })` returns what the rest of
// `mountWork` reads. This guards the wiring statically: every factory is called with every
// dependency it declares, the call destructures only what the factory returns, and the
// factory returns only names it defines or receives. (The screen cannot be mounted without
// an application, so a missed name would only show in the browser.)
//
// COMMAND: node --test tests/front/decks-screen-factories.test.mjs
import assert from 'node:assert/strict';
import test from 'node:test';
import { DECK_SCREEN_MODULES, moduleSource } from './decks-screen-source.mjs';

const topLevelCommaSplit = (text) => {
  const parts = []; let depth = 0; let cur = '';
  for (const ch of text) {
    if ('([{'.includes(ch)) depth += 1;
    if (')]}'.includes(ch)) depth -= 1;
    if (ch === ',' && depth === 0) { parts.push(cur); cur = ''; } else cur += ch;
  }
  if (cur.trim()) parts.push(cur);
  return parts.map((p) => p.trim()).filter(Boolean);
};
const keyOf = (part) => part.replace(/\/\/[^\n]*/g, '').trim().match(/^[A-Za-z_$][\w$]*/)?.[0];
const names = (text) => topLevelCommaSplit(text.replace(/\/\/[^\n]*/g, '')).map(keyOf).filter(Boolean);

const screen = moduleSource('decks-screen.js');
const factories = DECK_SCREEN_MODULES.filter((m) => m !== 'decks-screen.js')
  .map((m) => ({ file: m, src: moduleSource(m) }))
  .flatMap(({ file, src }) => [...src.matchAll(/export function (create\w+)\(\{([^}]*)\}\)\s*\{/g)]
    .map((m) => ({ file, src, name: m[1], params: names(m[2]) })));

test('every cut module of the deck screen exports a factory', () => {
  for (const m of DECK_SCREEN_MODULES.filter((x) => x !== 'decks-screen.js')) {
    assert.ok(factories.some((f) => f.file === m), `${m} exports a createX factory`);
  }
});

for (const f of factories) {
  test(`${f.name}: called once with all its dependencies, destructures only what it returns`, () => {
    const at = screen.indexOf(`} = ${f.name}({`);
    assert.ok(at > 0, `${f.name} is called in decks-screen.js`);
    assert.equal(screen.split(`} = ${f.name}({`).length, 2, `${f.name} is called once`);
    const open = screen.lastIndexOf('const {', at);
    const end = screen.indexOf('\n  });', at);
    const call = [null, screen.slice(open + 'const {'.length, at), screen.slice(at + `} = ${f.name}({`.length, end)];
    const wanted = names(call[1]);
    const given = new Set(names(call[2]));
    for (const p of f.params) assert.ok(given.has(p), `${f.name} gets its dependency ${p}`);
    for (const g of given) assert.ok(f.params.includes(g), `${f.name} declares the dependency ${g} it is given`);
    const ret = f.src.match(/\n  return \{([^}]*)\};\n\}\s*$/);
    assert.ok(ret, `${f.name} ends with a return of its members`);
    const returned = new Set(names(ret[1]));
    for (const w of wanted) assert.ok(returned.has(w), `${f.name} returns ${w}, which the screen reads`);
    // what it returns is defined in it or received
    for (const r of returned) {
      const esc = r.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');   // every special character, every occurrence
      const defined = new RegExp(`(?:function\\*?|const|let|class)\\s+${esc}\\b|\\b${esc}\\s*=>`).test(f.src)
        || f.params.includes(r) || new RegExp(`[\\{,]\\s*${esc}\\s*[,}]\\s*=\\s*`).test(f.src);
      assert.ok(defined, `${f.name} defines or receives ${r}`);
    }
  });
}
