// Every helper exported by warm-hibernate-pure.js that a web/js module calls
// must be imported or declared there (a missing import is a ReferenceError at run time).
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';

const dir = new URL('../../web/js/', import.meta.url);
const helperSrc = readFileSync(new URL('warm-hibernate-pure.js', dir), 'utf8');
const names = [...helperSrc.matchAll(/^export (?:async )?(?:function|const) (\w+)/gm)].map((m) => m[1]);

test('warm-hibernate helpers called in a module are imported or declared there', () => {
  assert.ok(names.length > 0);
  const problems = [];
  for (const f of readdirSync(dir).filter((n) => n.endsWith('.js'))) {
    if (f === 'warm-hibernate-pure.js') continue;
    const src = readFileSync(new URL(f, dir), 'utf8');
    for (const n of names) {
      if (!new RegExp(`(^|[^\\w.$])${n}\\(`).test(src)) continue;
      const known = new RegExp(`\\b(?:import[^;]*\\b${n}\\b[^;]*from|function\\s+${n}\\b|(?:const|let|var)\\s+${n}\\b)`, 's').test(src);
      if (!known) problems.push(`${f} calls ${n}() without importing it`);
    }
  }
  assert.deepEqual(problems, []);
});
