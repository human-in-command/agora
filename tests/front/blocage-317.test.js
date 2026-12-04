// "livraison bloquée", the shared text (pure module).
import test from 'node:test';
import assert from 'node:assert/strict';
import { blockedText } from '../../sentinel_agora/v2/static/js/core-pure.js';

test('texteBlocage : la raison en clair, rien sans blocage', () => {
  assert.equal(blockedText({ delivery_blocked: { reason: 'hors dépôt git' } }), 'livraison bloquée : hors dépôt git');
  assert.equal(blockedText({ delivery_blocked: null }), null);
  assert.equal(blockedText(null), null);
});
