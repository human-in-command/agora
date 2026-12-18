// the choice of the model (search, short list, keyboard) of a spawn; no more mode.
// Pure logic of machines-pure.js — neither DOM nor network.
//
// COMMAND (from the repository root):
//   node tests/front/lancement-597.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../web/js/machines-pure.js', import.meta.url));
const P = await import(chemin);

const LONG = 'Claude Fable 5.1 1M Extra High Thinking (NO ZDR)';

function catalogue(n = 256) {
  const out = [
    { id: 'auto', label: 'Auto', default: true },
    { id: 'claude-fable', label: LONG },
  ];
  for (let i = 0; i < n - 2; i += 1) out.push({ id: `m-${i}`, label: `Modèle ${String(i).padStart(3, '0')}` });
  return out;
}

test('le catalogue mesure tient : 256 entrées, libellé long, un seul défaut', () => {
  const l = P.modelCatalog(catalogue());
  assert.equal(l.length, 256);
  assert.equal(l[1].label, LONG);
  assert.equal(l.filter((m) => m.default).length, 1);
  assert.equal(l[0].id, 'auto');
});

test('overlong label truncated to 60; plain strings accepted; duplicates, blanks and second default discarded', () => {
  const long = 'x'.repeat(80);
  const l = P.modelCatalog([
    { id: 'a', label: long, default: true },
    { id: 'a', label: 'bis', default: true },
    'a',
    'm-1',
    '  ',
    42,
    null,
    { id: '  ', label: 'vide' },
    { id: 'b', default: true },
  ]);
  assert.equal(l.length, 3);
  assert.equal(l[0].id, 'a');
  assert.equal(l[0].label.length, P.MODEL_LABEL_MAX);
  assert.equal(l[0].default, true);
  assert.deepEqual(l[1], { id: 'm-1', label: 'm-1', default: false });
  assert.equal(l[2].id, 'b');
  assert.equal(l[2].default, false);
  assert.equal(l[2].label, 'b');
});

test('modelCatalog accepts plain model strings alongside {id, label} objects', () => {
  const raw = [
    'claude-opus-5-5',
    'provider/gemini-4-neon-medium',
    { id: 'gpt-6', label: 'GPT-6', default: true },
    'gpt-6',
  ];
  const cat = P.modelCatalog(raw);
  assert.deepEqual(cat, [
    { id: 'claude-opus-5-5', label: 'claude-opus-5-5', default: false },
    { id: 'provider/gemini-4-neon-medium', label: 'gemini-4-neon-medium', default: false },
    { id: 'gpt-6', label: 'GPT-6', default: true },
  ]);
  assert.deepEqual(P.launchFields('claude-opus-5-5', raw), { model: 'claude-opus-5-5' });
});

test('sans choix, le bouton nomme le défaut de l’outil', () => {
  const cat = catalogue();
  assert.equal(P.chosenModelLabel(cat, ''), 'Défaut de l’outil · Auto');
  assert.equal(P.chosenModelLabel(cat, 'parti'), 'Défaut de l’outil · Auto');
  assert.equal(P.chosenModelLabel(cat, 'auto'), 'Auto · défaut');
  assert.equal(P.chosenModelLabel(cat, 'claude-fable'), LONG);
  assert.equal(P.chosenModelLabel([], ''), 'Défaut de l’outil');
});

test('texteListe et indexCourant', () => {
  assert.equal(P.listText({ lignes: [{ id: 'a' }], reste: 248 }), '248 autres — précise la recherche');
  assert.equal(P.listText({ lignes: [{ id: 'a' }], reste: 1 }), '1 autre — précise la recherche');
  assert.equal(P.listText({ lignes: [{ id: 'a' }], reste: 0 }), '');
  assert.equal(P.listText({ lignes: [], reste: 0 }), 'Aucun modèle.');
  const lignes = [{ id: '' }, { id: 'auto' }, { id: 'claude-fable' }];
  assert.equal(P.currentIndex(lignes, 'claude-fable'), 2);
  assert.equal(P.currentIndex(lignes, ''), 0);
  assert.equal(P.currentIndex(lignes, 'auto'), 1);
  assert.equal(P.currentIndex(lignes, 'absent'), 0);
  assert.equal(P.currentIndex([], 'auto'), -1);
});

test('clavier : flèches, début, fin, Entrée, Échap', () => {
  const e = (index, key, requete = '') => P.pickerKey({ index, n: 4, requete }, key);
  assert.deepEqual(e(-1, 'ArrowDown'), { index: 0, action: 'rien' });
  assert.deepEqual(e(1, 'ArrowDown'), { index: 2, action: 'rien' });
  assert.deepEqual(e(3, 'ArrowDown'), { index: 3, action: 'rien' });
  assert.deepEqual(e(0, 'ArrowUp'), { index: 0, action: 'rien' });
  assert.deepEqual(e(2, 'ArrowUp'), { index: 1, action: 'rien' });
  assert.deepEqual(e(2, 'Home'), { index: 0, action: 'rien' });
  assert.deepEqual(e(0, 'End'), { index: 3, action: 'rien' });
  assert.deepEqual(e(2, 'Enter'), { index: 2, action: 'choisir' });
  assert.deepEqual(e(-1, 'Enter'), { index: -1, action: 'rien' });
  assert.deepEqual(e(1, 'Escape', 'fable'), { index: 0, action: 'effacer' });
  assert.deepEqual(e(1, 'Escape', ''), { index: 1, action: 'fermer' });
  assert.deepEqual(P.pickerKey({ index: 0, n: 0, requete: '' }, 'ArrowDown'), { index: -1, action: 'rien' });
  assert.deepEqual(e(1, 'a'), { index: 1, action: 'rien' });
});

test('plus aucun choix de mode exporté', () => {
  for (const nom of ['choixModes', 'texteMode', 'modeEnvoye', 'modesCreation', 'champsLancementAgentique']) {
    assert.equal(nom in P, false, nom);
  }
});

test('le corps de POST …/lancer envoie le défaut nommé, jamais de mode (#1039)', () => {
  const cat = catalogue(4);
  // No choice: the form names the catalogue default ('auto'), the launch sends it.
  assert.deepEqual(P.launchFields('', cat), { model: 'auto' });
  assert.deepEqual(P.launchFields('  ', cat), { model: 'auto' });
  assert.deepEqual(P.launchFields('auto', cat), { model: 'auto' });
  assert.deepEqual(P.launchFields(' claude-fable ', cat), { model: 'claude-fable' });
  assert.deepEqual(P.launchFields('absent', cat), { model: 'auto' });
  assert.equal('mode' in P.launchFields('auto', cat), false);
});

test('launchSelectionFields sends level alone when a tier is chosen, else model + effort', () => {
  const cat = catalogue(4);
  assert.deepEqual(
    P.launchSelectionFields({ level: 'expert', model: 'claude-opus-5-5', catalogue: cat, effort: 'high' }),
    { level: 'expert' },
  );
  assert.deepEqual(
    P.launchSelectionFields({ level: '  Advanced ', model: 'claude-fable', catalogue: cat, effort: 'medium' }),
    { level: 'advanced' },
  );
  assert.deepEqual(
    P.launchSelectionFields({ level: '', model: 'claude-fable', catalogue: cat, effort: 'high' }),
    { model: 'claude-fable', reasoning: 'high' },
  );
  assert.deepEqual(
    P.launchSelectionFields({ level: '', model: '', catalogue: cat, effort: '' }),
    { model: 'auto' },
  );
});
