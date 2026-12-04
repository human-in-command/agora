// the "Terminer les N" button of the À nettoyer group, on the phone.
import test from 'node:test';
import assert from 'node:assert/strict';
import { cleanButton } from '../../sentinel_agora/v2/static/js/sessions-pure.js';

test('N compte celles dont la fin peut partir', () => {
  const b = cleanButton(['process', 'process', 'agora_only', 'non', 'demandee']);
  assert.deepEqual(b, { n: 3, libelle: 'Terminer les 3', desactive: false });
});

test('une seule : « Terminer la session »', () => {
  assert.equal(cleanButton(['non', 'process']).libelle, 'Terminer la session');
});

test('aucune terminable : désactivé, et il le dit', () => {
  assert.deepEqual(cleanButton(['non', 'demandee']), { n: 0, libelle: 'Aucune ne peut être terminée', desactive: true });
  assert.equal(cleanButton([]).desactive, true);
});
