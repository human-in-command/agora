// Pure tests: the writing rule of the "model · effort" pill.
//   node --test tests/front/modele-pur-159.test.mjs
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { briefLabel, modelPill } from '../../sentinel_agora/v2/static/js/model-pure.js';

test('le libellé court : Claude en « Famille x.y », le reste au dernier segment', () => {
  assert.equal(briefLabel('claude-sonnet-5-5'), 'Sonnet 5.5');
  assert.equal(briefLabel('claude-opus-5-5'), 'Opus 5.5');
  assert.equal(briefLabel('claude-opus-5-5-fast'), 'Opus 5.5 Fast');
  assert.equal(briefLabel('claude-sonnet-4-5-20250929'), 'Sonnet 4.5');
  assert.equal(briefLabel('claude-sonnet-5'), 'Sonnet 5');
  assert.equal(briefLabel('account:zai/GLM-5.3'), 'GLM-5.3');
  assert.equal(briefLabel({ id: 'x/y', libelle: 'Auto' }), 'Auto');
  assert.equal(briefLabel(null), '');
});

test('modèle puis effort connu', () => {
  const p = modelPill('claude-sonnet-5-5', { level: 'medium', source: 'metric' });
  assert.equal(p.texte, 'Sonnet 5.5 · medium');
  assert.equal(p.effort, 'medium');
  assert.match(p.titre, /claude-sonnet-5-5/);
  assert.match(p.titre, /lu par le connecteur/);
  assert.match(modelPill('claude-opus-5-5', { level: 'high', source: 'launch' }).titre,
    /demandé au lancement/);
  assert.equal(modelPill('gemini-4-neon-high', { level: 'high', source: 'metric' }).texte, 'Neon 4 · high');
  assert.equal(modelPill('gemini-4-neon-xhigh', { level: 'xhigh', source: 'metric' }).texte, 'Neon 4 · xhigh');
  assert.equal(modelPill('gemini-4-carbon-medium', { level: 'medium', source: 'metric' }).texte, 'Carbon 4 · medium');
});

test('effort inconnu : le modèle seul, jamais « défaut de l’outil »', () => {
  for (const e of [null, undefined, {}, { level: '' }]) {
    const p = modelPill('claude-opus-5-5', e);
    assert.equal(p.texte, 'Opus 5.5');
    assert.equal(p.effort, null);
    assert.doesNotMatch(p.titre + p.texte, /défaut/);
  }
});

test('sans modèle : rien', () => {
  assert.equal(modelPill(null, { level: 'high' }), null);
  assert.equal(modelPill('', null), null);
});

test('libelleModele (puces, camemberts « Par modèle ») dit comme la pastille', async () => {
  // core.js pulls the DOM: the delegation is checked in its source.
  const { readFileSync } = await import('node:fs');
  const src = readFileSync(new URL('../../sentinel_agora/v2/static/js/core.js', import.meta.url), 'utf8');
  assert.match(src, /export function modelLabel\(m\) \{ return briefLabel\(m\); \}/);
  const sess = readFileSync(new URL('../../sentinel_agora/v2/static/js/usage.js', import.meta.url), 'utf8');
  assert.match(sess, /name: modelLabel\(m\.name\), color: modelSlot\(m\.name\)/);
  // catalog entries keep their declared label
  assert.equal(briefLabel({ id: 'claude-sonnet-5-5', libelle: 'Sonnet maison' }), 'Sonnet maison');
});
