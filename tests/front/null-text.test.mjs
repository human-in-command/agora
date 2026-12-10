// An absent child must never be written on screen. The browser's own `append`, `prepend`,
// `replaceChildren`, `before`, `after` and `replaceWith` turn null into the word "null";
// `h(…)` and `appendAll(…)` (core.js) skip it.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';

const JS = fileURLToPath(new URL('../../web/js/', import.meta.url));

/** The arguments of a call, from just after its opening parenthesis. */
function callArguments(src, from) {
  const out = [];
  const templates = [];
  let depth = 0;
  let start = from;
  let quote = null;
  for (let i = from; i < src.length; i++) {
    const c = src[i];
    if (quote) {
      if (c === '\\') i++;
      else if (quote === '`' && c === '$' && src[i + 1] === '{') { templates.push(depth++); quote = null; i++; }
      else if (c === quote) quote = null;
    } else if (c === '/' && src[i + 1] === '/') i = src.indexOf('\n', i);
    else if (c === '/' && src[i + 1] === '*') i = src.indexOf('*/', i) + 1;
    else if (c === "'" || c === '"' || c === '`') quote = c;
    else if ('([{'.includes(c)) depth++;
    else if (')]}'.includes(c)) {
      if (depth === 0) { out.push(src.slice(start, i)); break; }
      depth--;
      if (c === '}' && templates.at(-1) === depth) { templates.pop(); quote = '`'; }
    } else if (c === ',' && depth === 0) { out.push(src.slice(start, i)); start = i + 1; }
  }
  return out.map((x) => x.trim()).filter(Boolean);
}

function mayBeAbsent(arg) {
  if (arg.startsWith('...[')) return !/\.filter\(/.test(arg) && /:\s*(null|undefined|false)\b/.test(arg);
  return /(^|[?:]\s*)(null|undefined|false)$/.test(arg) || /^!*[\w.]+(\(\w*\))?\s*&&/.test(arg);
}

function absentChildren(src) {
  const out = [];
  for (const m of src.matchAll(/\.(append|prepend|replaceChildren|before|after|replaceWith)\(/g)) {
    for (const arg of callArguments(src, m.index + m[0].length)) {
      if (mayBeAbsent(arg)) out.push(`line ${src.slice(0, m.index).split('\n').length}: ${arg.split('\n')[0]}`);
    }
  }
  return out;
}

test('the check sees an absent child, and only that', () => {
  for (const bad of ["el.append(a, x ? h('p', { text: 'a, b' }) : null, b)", 'el.append(x && h("p"))', 'el.append(null)',
    'el.append(...[x ? a : null])']) {
    assert.equal(absentChildren(bad).length, 1, bad);
  }
  for (const good of ["el.append(h('p', null, x ? a : null))", 'el.append(...[x ? a : null].filter(Boolean))',
    'el.append(x ? a : b)', 'el.append(`${x ? a : null}`)', 'appendAll(el, [x ? a : null])']) {
    assert.deepEqual(absentChildren(good), [], good);
  }
});

test('no screen writes an absent child as text', () => {
  const found = [];
  for (const name of readdirSync(JS).filter((n) => n.endsWith('.js'))) {
    for (const x of absentChildren(readFileSync(join(JS, name), 'utf8'))) found.push(`${name}, ${x}`);
  }
  assert.deepEqual(found, [], 'use appendAll(el, [...]) from core.js instead');
});
