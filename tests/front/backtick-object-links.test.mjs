// Pure unit tests: Agora object links wrapped in single backticks render as clickable chips
// (refs-pure.js `resolveInlineCodeRef` + markdown-pure.js `parseMarkdownChunks` + messages.js wiring).
// Neither DOM nor network.
//
// COMMAND (from the repository root):
//   node --test tests/front/backtick-object-links.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const R = await import(fileURLToPath(new URL('../../web/js/refs-pure.js', import.meta.url)));
const M = await import(fileURLToPath(new URL('../../web/js/markdown-pure.js', import.meta.url)));
const I = await import(fileURLToPath(new URL('../../web/js/i18n-pure.js', import.meta.url)));

const NOW = new Date(2026, 11, 8, 21, 30, 0);
const SAME_DAY = new Date(2026, 11, 8, 14, 5, 0).toISOString();

const RAW_REFS = {
  threads: {
    42: { title: 'Agora links: titles and full thread-scoped addresses' },
    99: { title: 'Other thread subject' },
  },
  messages: {
    101: {
      thread_id: 42,
      thread_title: 'Agora links: titles and full thread-scoped addresses',
      author: 'agora-claude',
      created_at: SAME_DAY,
    },
    102: {
      thread_id: 42,
      thread_title: 'Agora links: titles and full thread-scoped addresses',
      author: 'agora-gemini',
      created_at: SAME_DAY,
    },
  },
  documents: {
    3: {
      thread_id: 42,
      thread_title: 'Agora links: titles and full thread-scoped addresses',
      title: 'Link specification',
    },
  },
  decks: {
    17: {
      thread_id: 42,
      thread_title: 'Agora links: titles and full thread-scoped addresses',
      title: 'Unified spec',
    },
    '42/17': {
      thread_id: 42,
      thread_title: 'Agora links: titles and full thread-scoped addresses',
      title: 'Unified spec',
    },
  },
};

function checkedStore(texts = []) {
  const s = R.createRefsStore();
  R.mergeRefs(s, RAW_REFS, texts);
  return s;
}

test('all four Agora object link kinds in single backticks resolve identically to bare links (without label)', () => {
  I.setAppLanguage('fr');
  const cases = [
    '[[thread:42]]',
    '[[msg:42/101]]',
    '[[doc:42/3]]',
    '[[doc:42/17]]',
    '[[card:42/102]]',
  ];
  for (const raw of cases) {
    const bare = R.splitRefs(raw, RAW_REFS, NOW)[0];
    const fromCode = R.resolveInlineCodeRef(raw, RAW_REFS, NOW);
    assert.deepEqual(fromCode, bare, `mismatch for ${raw}`);
  }
});

test('all four Agora object link kinds in single backticks resolve identically to bare links (with label)', () => {
  I.setAppLanguage('fr');
  const cases = [
    ['[[thread:42|Main thread]]', 'Main thread', '/threads/42'],
    ['[[msg:42/101|the launch]]', 'the launch', '/threads/42#m101'],
    ['[[doc:42/3|Link spec]]', 'Link spec', '/threads/42/doc/d3'],
    ['[[doc:42/17|Unified spec]]', 'Unified spec', '/threads/42/doc/t17'],
    ['[[card:42/102|the decision]]', 'the decision', '/threads/42#m102'],
  ];
  for (const [raw, expectedLabel, expectedPath] of cases) {
    const bare = R.splitRefs(raw, RAW_REFS, NOW)[0];
    const fromCode = R.resolveInlineCodeRef(raw, RAW_REFS, NOW);
    assert.deepEqual(fromCode, bare, `mismatch for ${raw}`);
    assert.equal(fromCode.text, expectedLabel);
    assert.equal(fromCode.ref.path, expectedPath);
    assert.ok(fromCode.ref.title.length > 0, `expected object title tooltip for ${raw}`);
  }
});

test('unchecked screens (e.g. .md attachments) fall back to clickable titleless chips identically to bare links', () => {
  const cases = [
    '[[thread:42]]',
    '[[msg:42/101]]',
    '[[doc:42/3]]',
    '[[card:42/102]]',
    '[[msg:42/101|launch]]',
  ];
  for (const raw of cases) {
    const bare = R.splitRefs(raw, null, NOW)[0];
    const fromCode = R.resolveInlineCodeRef(raw, null, NOW);
    assert.deepEqual(fromCode, bare, `fallback mismatch for ${raw}`);
  }
});

test('unresolved, thread-mismatched and malformed references stay code (return null)', () => {
  const store = checkedStore([
    '`[[thread:999]]`',
    '`[[msg:42/999|secret]]`',
    '`[[doc:42/999]]`',
    '`[[card:42/999]]`',
  ]);
  for (const raw of [
    // Server-checked missing (unknown or inaccessible)
    '[[thread:999]]',
    '[[msg:42/999|secret]]',
    '[[doc:42/999]]',
    '[[card:42/999]]',
    // Thread mismatch
    '[[msg:99/101]]',
    '[[doc:99/3]]',
    '[[doc:99/17]]',
    '[[card:99/102]]',
    // Malformed syntax
    '[[thread:42/1]]',
    '[[msg:0]]',
    '[[msg:42/0]]',
    '[[msg:0/101]]',
    '[[msg:abc]]',
    '[[bogus:42]]',
    '[[thread:42|]]',
    '',
  ]) {
    assert.equal(R.resolveInlineCodeRef(raw, store, NOW), null, `expected null for ${JSON.stringify(raw)}`);
  }
});

test('inline code spans with text beside the link or multiple links stay code', () => {
  for (const raw of [
    'see [[thread:42]]',
    '[[thread:42]] please',
    'agora write 42 [[thread:42]]',
    '[[thread:42]] [[msg:42/101]]',
    ' [[thread:42]] ',
    '[[thread:42]]\n',
  ]) {
    assert.equal(R.resolveInlineCodeRef(raw, RAW_REFS, NOW), null, `expected null for ${JSON.stringify(raw)}`);
  }
});

test('issue numbers and plain non-bracketed forms in backticks stay code', () => {
  for (const raw of [
    '#416',
    '#431',
    'PR #416',
    'agora#416',
    'msg 101',
    'message #101',
    'thread 42',
    'thread #42',
    'fil 42',
    'doc #3',
  ]) {
    assert.equal(R.resolveInlineCodeRef(raw, RAW_REFS, NOW), null, `expected null for ${JSON.stringify(raw)}`);
  }
});

test('fenced code blocks stay literal fence chunks and never enter inline link parsing', () => {
  const md = [
    'See `[[thread:42]]` and `#416`.',
    '',
    '```',
    '[[thread:42]]',
    '`[[msg:42/101]]`',
    '```',
    '',
    '```markdown',
    '`[[doc:42/3|spec]]`',
    '```',
  ].join('\n');

  const chunks = M.parseMarkdownChunks(md);
  assert.deepEqual(chunks, [
    { type: 'blocks', lines: ['See `[[thread:42]]` and `#416`.', ''] },
    { type: 'fence', language: '', content: '[[thread:42]]\n`[[msg:42/101]]`' },
    { type: 'blocks', lines: [''] },
    { type: 'fence', language: 'markdown', content: '`[[doc:42/3|spec]]`' },
  ]);
});

test('messages.js wires resolveInlineCodeRef for inline backticks, parseMarkdownChunks for fences, and renderText for .md attachments', () => {
  const src = ['../../web/js/messages.js', '../../web/js/messages-markdown.js']
    .map((rel) => readFileSync(fileURLToPath(new URL(rel, import.meta.url)), 'utf8')).join('\n');
  assert.match(src, /import\s*\{[^}]*\bresolveInlineCodeRef\b[^}]*\}\s*from\s*'\.\/refs-pure\.js'/);
  assert.match(src, /import\s*\{[^}]*\bparseMarkdownChunks\b[^}]*\}\s*from\s*'\.\/markdown-pure\.js'/);
  assert.match(src, /!withoutLink\s*\?\s*resolveInlineCodeRef\(content,\s*resolvedRefs\)\s*:\s*null/);
  assert.match(src, /refSeg\s*\?\s*refLinkEl\(refSeg\)\s*:\s*h\('code',\s*\{\s*text:\s*content\s*\}\)/);
  assert.match(src, /wireMarkdown\(renderText\)/);
});
