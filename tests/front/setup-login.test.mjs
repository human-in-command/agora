import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { isPrefilled, suggestShortLogin } from '../../web/js/logins-pure.js';

describe('sign-up wizard short identifier prefill (#1160)', () => {
  it('derives a short identifier from an e-mail address', () => {
    assert.equal(suggestShortLogin('Alice.Smith@example.com'), 'alice-smith');
    assert.equal(suggestShortLogin('name@example.com'), 'name');
    assert.equal(suggestShortLogin('not-an-email'), '');
  });

  it('reports prefilled only when the value still matches the e-mail suggestion', () => {
    assert.equal(isPrefilled('name', 'name@example.com'), true);
    assert.equal(isPrefilled('custom', 'name@example.com'), false);
    assert.equal(isPrefilled('', ''), false);
  });
});
