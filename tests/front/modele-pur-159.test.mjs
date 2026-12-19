// Pure tests: the writing rule of the "model · effort" pill.
//   node --test tests/front/modele-pur-159.test.mjs
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { briefLabel, modelPill, sessionLevelInfo } from '../../web/js/model-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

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
  const src = readFileSync(new URL('../../web/js/core.js', import.meta.url), 'utf8');
  assert.match(src, /export function modelLabel\(m\) \{ return briefLabel\(m\); \}/);
  const sess = readFileSync(new URL('../../web/js/usage.js', import.meta.url), 'utf8');
  assert.match(sess, /of: \(s\) => modelReasoningKey\(s\.model, effectiveReasoning\(s\)\)/);
  assert.match(sess, /name: \(k\) => modelReasoningLabel\(k, modelLabel\)/);
  // catalog entries keep their declared label
  assert.equal(briefLabel({ id: 'claude-sonnet-5-5', libelle: 'Sonnet maison' }), 'Sonnet maison');
});

test('resolved Odea level replaces raw model · effort on the pill, keeping details on hover (FR & EN)', () => {
  try {
    setAppLanguage('fr');
    const pFr = modelPill('claude-opus-5-5', { level: 'medium', source: 'metric' }, 'advanced');
    assert.equal(pFr.texte, 'Avancé');
    assert.deepEqual(pFr.niveau, { rank: 30, key: 'advanced', label: 'Avancé' });
    assert.match(pFr.titre, /modèle : claude-opus-5-5/);
    assert.match(pFr.titre, /effort : medium \(servi, lu par le connecteur\)/);
    assert.doesNotMatch(pFr.texte, /Opus|medium/i);

    assert.deepEqual(
      ['basic', 'standard', 'advanced', 'expert', 'max'].map((k) => modelPill('claude-opus-5-5', null, k).texte),
      ['Basique', 'Standard', 'Avancé', 'Expert', 'Ultime'],
    );
    // Level known without model still renders the tier pill with a localized tooltip.
    const onlyLvlFr = modelPill(null, null, 'expert');
    assert.equal(onlyLvlFr.texte, 'Expert');
    assert.equal(onlyLvlFr.titre, 'niveau : Expert');

    setAppLanguage('en');
    const pEn = modelPill('claude-opus-5-5', { level: 'medium', source: 'metric' }, 'advanced');
    assert.equal(pEn.texte, 'Advanced');
    assert.deepEqual(pEn.niveau, { rank: 30, key: 'advanced', label: 'Advanced' });
    assert.match(pEn.titre, /model: claude-opus-5-5/);
    assert.match(pEn.titre, /effort: medium \(served, read by connector\)/);
    assert.deepEqual(
      ['basic', 'standard', 'advanced', 'expert', 'max'].map((k) => modelPill('claude-opus-5-5', null, k).texte),
      ['Basic', 'Standard', 'Advanced', 'Expert', 'Max'],
    );
    const onlyLvlEn = modelPill('', null, 50);
    assert.equal(onlyLvlEn.texte, 'Max');
    assert.equal(onlyLvlEn.titre, 'level: Max');

    // Unknown level falls back to raw model · effort.
    const fallback = modelPill('claude-opus-5-5', { level: 'medium', source: 'metric' }, 'unknown-tier');
    assert.equal(fallback.niveau, null);
    assert.equal(fallback.texte, 'Opus 5.5 · medium');

    // Object references and numeric ranks resolve too.
    assert.equal(sessionLevelInfo({ rank: 20 }).key, 'standard');
    assert.equal(sessionLevelInfo({ key: 'basic' }).rank, 10);
    assert.equal(sessionLevelInfo(null), null);
  } finally {
    setAppLanguage('fr');
  }
});

test('all session pill surfaces pass the resolved Odea level to modelBadge / modelPill', async () => {
  const { readFileSync } = await import('node:fs');
  const read = (rel) => readFileSync(new URL(`../../web/js/${rel}`, import.meta.url), 'utf8');

  assert.match(read('core.js'), /export function modelBadge\(model, effort, level = null\)/);
  assert.match(read('core.js'), /class: 'tag modele ppl-niveau'/);
  const sessionsSrc = [read('sessions.js'), read('sessions-cards.js'), read('sessions-tables.js')].join('\n');
  assert.match(sessionsSrc, /modelBadge\(s\.model, s\.effort, s\)/);
  assert.match(sessionsSrc, /modelPill\(s\.model, s\.effort, s\)/);
  const networkSrc = [read('network.js'), read('network-panels.js')].join('\n');
  assert.match(networkSrc, /requested_level: s\.requested_level/);
  // the session card (and its model pill) lives in network-tags.js, cut out of network-scene.js
  assert.match(read('network-tags.js'), /modelPill\(s\.model \|\| \(m && m\.model\), s\.effort, s\)/);
  // Consumption table intentionally shows model · reasoning instead of masking behind s.level (#437).
  assert.match(read('usage.js'), /modelBadge\(baseModel\(s\.model\),\s*sessionReasoningSummary\(s\)\s*\?/);
  assert.match(read('participants.js'), /tier \|\| modelBadge\(p\.model, p\.effort, p\)/);
  assert.match(read('thread.js'), /p\.model, p\.effort, p\.level/);
});

test('requested session level takes precedence over model-derived level and falls back when absent', () => {
  assert.equal(modelPill('claude-opus-5-5', null, { requested_level: 'standard', level: 'basic' }).niveau.key, 'standard');
  assert.equal(modelPill('claude-opus-5-5', null, {
    requested_level: null, level: 'basic', role: 'Ordonnanceur',
  }).niveau.key, 'basic');
  assert.equal(modelPill('claude-opus-5-5', null, {
    requested_level: 'standard', level: 'basic', role: 'Ouvrier',
  }).niveau.key, 'standard');
});
