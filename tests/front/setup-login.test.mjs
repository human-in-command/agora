import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  createPrefillSelection,
  onShortLoginBlur,
  onShortLoginFocus,
  onShortLoginInput,
  onShortLoginMouseDown,
  onShortLoginMouseUp,
  prefillShortLoginOnEmailBlur,
  suggestShortLogin,
} from '../../web/js/logins-pure.js';

describe('sign-up wizard short identifier prefill and selection (#1160)', () => {
  it('derives a short identifier from an e-mail address', () => {
    assert.equal(suggestShortLogin('Alice.Smith@example.com'), 'alice-smith');
    assert.equal(suggestShortLogin('name@example.com'), 'name');
    assert.equal(suggestShortLogin('not-an-email'), '');
  });

  it('prefills only when the short identifier is empty and marks it prefilled', () => {
    let state = createPrefillSelection();
    const res = prefillShortLoginOnEmailBlur(state, 'name@example.com', '');
    assert.equal(res.value, 'name');
    assert.equal(res.state.prefilled, true);

    const kept = prefillShortLoginOnEmailBlur(res.state, 'other@example.com', 'custom');
    assert.equal(kept.value, null);
  });

  it('selects the prefilled value on keyboard focus and clears prefilled on input', () => {
    let state = createPrefillSelection();
    const pre = prefillShortLoginOnEmailBlur(state, 'name@example.com', '');
    state = pre.state;

    assert.deepEqual(onShortLoginFocus(state, 'name'), { select: true });

    state = onShortLoginInput(state);
    assert.equal(state.prefilled, false);
    assert.deepEqual(onShortLoginFocus(state, 'other'), { select: false });
  });

  it('preserves selection on mouse click entry and allows cursor placement on a second click', () => {
    let state = createPrefillSelection();
    state = prefillShortLoginOnEmailBlur(state, 'name@example.com', '').state;

    // First click into the field (not yet focused): mousedown -> focus -> mouseup.
    state = onShortLoginMouseDown(state, false);
    assert.deepEqual(onShortLoginFocus(state, 'name'), { select: true });
    const up1 = onShortLoginMouseUp(state, 'name');
    assert.equal(up1.preventDefault, true);
    state = up1.state;

    // Second click while already focused: should allow normal caret placement.
    state = onShortLoginMouseDown(state, true);
    const up2 = onShortLoginMouseUp(state, 'name');
    assert.equal(up2.preventDefault, false);
  });

  it('clears enteringByMouse on blur', () => {
    let state = createPrefillSelection();
    state = prefillShortLoginOnEmailBlur(state, 'name@example.com', '').state;
    state = onShortLoginMouseDown(state, false);
    state = onShortLoginBlur(state);
    assert.equal(state.enteringByMouse, false);
  });
});
