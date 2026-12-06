import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { blockLineDiff } from '../../sentinel_agora/v2/static/js/decks-pure.js';

describe('blockLineDiff (in-place block versioning)', () => {
  it('returns empty diff for identical texts', () => {
    const d = blockLineDiff('hello\nworld', 'hello\nworld');
    assert.equal(d.ajouts, 0);
    assert.equal(d.retraits, 0);
    assert.deepEqual(d.lines, []);
  });

  it('computes added, removed and context lines accurately', () => {
    const d = blockLineDiff('line 1\nold line\nline 3', 'line 1\nnew line\nline 3');
    assert.equal(d.ajouts, 1);
    assert.equal(d.retraits, 1);
    assert.ok(d.lines.some((l) => l.genre === 'retrait' && l.texte === 'old line'));
    assert.ok(d.lines.some((l) => l.genre === 'ajout' && l.texte === 'new line'));
    assert.ok(d.lines.some((l) => l.genre === 'contexte' && l.texte === 'line 1'));
  });
});
