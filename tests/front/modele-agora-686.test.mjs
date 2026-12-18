// the "Lancer" door opens on Odea's default model (`modele_agora` of the offer, set
// in odea.yaml); "Défaut de l'outil" remains a choice and then goes as the catalogue
// default the label names, so the proposed model is the launched model (#1039).
// Pure logic of
// machines-pure.js, neither DOM nor network.
//
// COMMAND (from the repository root):
//   node --test tests/front/modele-agora-686.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL(
  '../../web/js/machines-pure.js', import.meta.url)));

const CURSOR = [
  { id: 'auto', label: 'Auto', default: true },
  { id: 'gpt-6', label: 'GPT-6' },
  ...Array.from({ length: 20 }, (_, i) => ({ id: `m-${i}`, label: `Modèle ${i}` })),
  { id: 'claude-sonnet-5-5-high', label: 'Claude Sonnet 5.5 High' },
];
const ZCODE = [
  { id: 'account:zai-individual-coding-plan/GLM-5.3', label: null, default: false },
  { id: 'account:zai-individual-coding-plan/GLM-5.3-Flash', label: null, default: false },
];
const OFFRE_CURSOR = { machine: 'host', tool: 'cursor-agent', models: CURSOR,
  agora_model: 'claude-sonnet-5-5-high' };
const OFFRE_ZCODE = { machine: 'host', tool: 'zcode', models: ZCODE,
  agora_model: 'account:zai-individual-coding-plan/GLM-5.3-Flash' };

test('le modèle initial est le défaut d’Odea, s’il est au catalogue', () => {
  assert.equal(P.initialModel(OFFRE_CURSOR), 'claude-sonnet-5-5-high');
  assert.equal(P.initialModel(OFFRE_ZCODE), 'account:zai-individual-coding-plan/GLM-5.3-Flash');
  assert.equal(P.initialModel({ ...OFFRE_CURSOR, agora_model: 'parti' }), '');
  assert.equal(P.initialModel({ ...OFFRE_CURSOR, agora_model: null }), '');
  assert.equal(P.initialModel({ models: CURSOR }), '');
  assert.equal(P.initialModel(null), '');
});

test('le bouton nomme le modèle présélectionné, lisiblement', () => {
  const a = OFFRE_CURSOR.agora_model;
  assert.equal(P.chosenModelLabel(CURSOR, a, a), 'Claude Sonnet 5.5 High · défaut Odea');
  // Without a declared label (ZCode): the end of the identifier.
  const z = OFFRE_ZCODE.agora_model;
  assert.equal(P.chosenModelLabel(ZCODE, z, z), 'GLM-5.3-Flash · défaut Odea');
  // "Défaut de l'outil" chosen: unchanged.
  assert.equal(P.chosenModelLabel(CURSOR, '', a), 'Défaut de l’outil · Auto');
  // Another choice: its label alone.
  assert.equal(P.chosenModelLabel(CURSOR, 'gpt-6', a), 'GPT-6');
});

test('le corps du lancement dit le choix, et « Défaut de l’outil » explicitement', () => {
  const a = OFFRE_CURSOR.agora_model;
  assert.deepEqual(P.launchFields(a, CURSOR, a), { model: a });
  assert.deepEqual(P.launchFields('gpt-6', CURSOR, a), { model: 'gpt-6' });
  // "Défaut de l'outil" chosen: the catalogue default its label names ('auto').
  assert.deepEqual(P.launchFields('', CURSOR, a), { model: 'auto' });
  // Without an Odea default (or outside the catalog): still the named default.
  assert.deepEqual(P.launchFields('', CURSOR, null), { model: 'auto' });
  assert.deepEqual(P.launchFields('', CURSOR, 'parti'), { model: 'auto' });
  assert.deepEqual(P.launchFields('', CURSOR), { model: 'auto' });
});

test('à la création d’un fil, le modèle par ref suit la même règle', () => {
  const a = OFFRE_CURSOR.agora_model;
  assert.equal(P.creationModel(a, CURSOR, a), a);
  assert.equal(P.creationModel('gpt-6', CURSOR, a), 'gpt-6');
  assert.equal(P.creationModel('', CURSOR, a), 'auto');
  assert.equal(P.creationModel('', CURSOR, null), 'auto');
  assert.equal(P.creationModel('parti', CURSOR, null), 'auto');
});
