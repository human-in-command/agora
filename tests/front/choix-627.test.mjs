// Pure unit tests: a document to decide carries the choices set by the agent
// (`choix` = [{cle, libelle, reprise}]); without them (server before v65, document
// without choices), Retenu / À refaire / Écarté.
//
// COMMAND (from the repository root):
//   node --test tests/front/choix-627.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const T = await import(fileURLToPath(new URL('../../web/js/decks-pure.js', import.meta.url)));

// The choices as the screen normalizes them, and as the server sends them.
const OUI_NON = [{ cle: 'oui', libelle: 'Oui', reprise: false }, { cle: 'non', libelle: 'Non', reprise: true },
  { cle: 'je_ne_sais_pas', libelle: 'Je ne sais pas', reprise: false }];
const SENT = OUI_NON.map((c) => ({ key: c.cle, label: c.libelle, resume: c.reprise }));
const bloc = (id, status, extra = {}) => ({ id, type: 'text', content: `Bloc ${id}`, status, version: 1, archived: false,
  remarks: [], ...extra });
const BLOCS = [bloc(1, 'oui'), bloc(2, 'non'), bloc(3, 'to_review'), bloc(4, 'oui'), bloc(5, 'je_ne_sais_pas'),
  bloc(6, 'oui', { archived: true })];

test('les choix du document : ceux que le serveur donne, aucun pour un document à lire', () => {
  assert.deepEqual(T.documentChoices({ choices: SENT }).map((c) => c.cle), ['oui', 'non', 'je_ne_sais_pas']);
  for (const none of [{}, null, { choices: [] }]) assert.deepEqual(T.documentChoices(none), []);
  // a_voir is reserved; a duplicate key does not make two buttons
  assert.deepEqual(T.documentChoices({ choices: [{ key: 'to_review', label: 'x' }, ...SENT, SENT[0]] }).map((c) => c.cle),
    ['oui', 'non', 'je_ne_sais_pas']);
});

test('les filtres suivent les choix ; les trois par défaut restent au pluriel', () => {
  assert.deepEqual(T.filtersOf(OUI_NON), [['tout', 'Tous'], ['to_review', 'À voir'], ['oui', 'Oui'], ['non', 'Non'],
    ['je_ne_sais_pas', 'Je ne sais pas'], ['captures', 'Fichiers']]);
  assert.deepEqual(T.filtersOf(), [['tout', 'Tous'], ['to_review', 'À voir'], ['kept', 'Retenus'],
    ['to_redo', 'Reprendre'], ['discarded', 'Écartés'], ['captures', 'Fichiers']]);
  // a "Tout" choice does not take the place of the "Tous" filter
  assert.equal(T.filterId('tout'), 'ch_tout');
  const tout = [{ cle: 'tout', libelle: 'Tout' }, { cle: 'rien', libelle: 'Rien' }];
  assert.deepEqual(T.filteredView([bloc(1, 'tout'), bloc(2, 'rien')], 'ch_tout', tout).cartes.map((b) => b.id), [1]);
  assert.equal(T.accounts([bloc(1, 'tout'), bloc(2, 'rien')], tout).tout, 2);
});

test('des panneaux aux choix différents : seuls les filtres qui trouvent quelque chose gardent leur bouton', () => {
  const f = ['a', 'b', 'c', 'd', 'e'].map((k) => [k, k.toUpperCase()]);
  const tous = [['tout', 'Tous'], ['to_review', 'À voir'], ...f, ['captures', 'Fichiers']];
  const shown = (counts, courant) => T.usefulFilters(tous, counts, courant).map(([k]) => k);
  assert.deepEqual(shown({ a: 0, b: 2 }, 'tout'), ['tout', 'to_review', 'b', 'captures']);
  assert.deepEqual(shown({ a: 0, b: 2 }, 'd'), ['tout', 'to_review', 'b', 'd', 'captures']);
  // four choices at most: each keeps its button, even at zero
  assert.equal(T.usefulFilters(T.filtersOf(OUI_NON), {}, 'tout').length, 6);
});

test('filtre, comptes et bilan d’un document « Oui / Non / Je ne sais pas »', () => {
  const ids = (f) => T.filteredView(BLOCS, f, OUI_NON).cartes.map((b) => b.id);
  assert.deepEqual(ids('oui'), [1, 4]);
  assert.deepEqual(ids('to_review'), [3]);
  assert.deepEqual(ids('kept'), [1, 2, 3, 4, 5, 6]); // not a choice of this document: everything
  assert.deepEqual(T.accounts(BLOCS, OUI_NON), { tout: 5, to_review: 1, captures: 0, oui: 2, non: 1, je_ne_sais_pas: 1 });
  const b = T.summary(BLOCS, OUI_NON);
  assert.equal(b.tranches, 4);
  assert.deepEqual(b.parts.map((p) => [p.statut, p.pct, p.classe]), [['oui', 40, 'st-neutre ch-1'], ['non', 20, 'st-neutre ch-2'],
    ['je_ne_sais_pas', 20, 'st-neutre ch-3'], ['commente', 0, 'st-commente']]);
  // a status outside the choices counts as decided, without a counter
  assert.equal(T.summary([bloc(1, 'kept')], OUI_NON).tranches, 1);
});

test('sans choix, les comptes et le bilan d’aujourd’hui', () => {
  const v = [bloc(1, 'kept'), bloc(2, 'to_review'), bloc(3, 'discarded')];
  assert.deepEqual(T.accounts(v), { tout: 3, to_review: 1, kept: 1, discarded: 1, to_redo: 0, captures: 0 });
  assert.deepEqual(T.summary(v).parts.map((p) => p.classe), ['st-kept', 'st-to_redo', 'st-discarded', 'st-commente']);
});

test('raccourcis : 1 à 6 dans l’ordre des choix, R F E pour ceux par défaut', () => {
  assert.deepEqual(T.keyStroke('1', OUI_NON), { statut: 'oui' });
  assert.deepEqual(T.keyStroke('3', OUI_NON), { statut: 'je_ne_sais_pas' });
  assert.equal(T.keyStroke('4', OUI_NON), null);
  assert.equal(T.keyStroke('r', OUI_NON), null);
  assert.equal(T.keyStroke('e', OUI_NON), null);
  assert.deepEqual(T.keyStroke('j', OUI_NON), { aller: 1 });
  assert.deepEqual(T.keyStroke('1'), { statut: 'kept' });
  assert.deepEqual(T.keyStroke('2'), { statut: 'to_redo' });
  assert.deepEqual(T.keyStroke('R'), { statut: 'kept' });
  assert.deepEqual(OUI_NON.map((c, i) => T.choiceShortcut(c, i)), ['1', '2', '3']);
  assert.deepEqual(T.DEFAULT_CHOICE.map((c, i) => T.choiceShortcut(c, i)), ['R', 'F', 'E']);
});

test('glisser à droite ou à gauche ne tranche qu’avec Retenu et Écarté ; vers le haut, toujours plus tard', () => {
  assert.equal(T.swiped(150, 0, 80, OUI_NON), null);
  assert.equal(T.swiped(-150, 0, 80, OUI_NON), null);
  assert.equal(T.swiped(0, -150, 80, OUI_NON), 'plus_tard');
  assert.equal(T.swiped(150, 0), 'kept');
});

test('libellés : le choix de l’agent tel quel, couleur neutre ; les trois par défaut gardent la leur', () => {
  assert.equal(T.statusLabel('je_ne_sais_pas', OUI_NON), 'Je ne sais pas');
  assert.equal(T.statusLabel('to_review', OUI_NON), 'À voir');
  assert.equal(T.statusLabel('kept', OUI_NON), 'Garder');
  assert.deepEqual(T.blockSign(bloc(1, 'non'), OUI_NON), { cle: 'neutre', libelle: 'Non' });
  assert.deepEqual(T.blockSign(bloc(1, 'kept')), { cle: 'kept', libelle: 'Garder' });
  assert.equal(T.blockSign(bloc(1, 'to_review'), OUI_NON), null);
  assert.equal(T.statusClass('oui'), 'neutre');
  assert.equal(T.statusClass('discarded'), 'discarded');
  assert.equal(T.accountLabel('oui', 2, OUI_NON), '2 Oui');
  assert.equal(T.accountLabel('kept', 2, OUI_NON), '2 retenus');
  const c = T.conflict({ status: 409, body: { error: 'stale_version', block: bloc(1, 'je_ne_sais_pas') } }, null, OUI_NON);
  assert.match(c.message, /« je ne sais pas »/);
  assert.equal(T.filterBanner('oui', 0, 4, T.filtersOf(OUI_NON)).texte, 'Aucun bloc « Oui » : le filtre « Oui » masque les 4 blocs de l’assemblage.');
});

test('fin de la pile avec les choix de l’agent', () => {
  assert.equal(T.stackBottom([bloc(1, 'oui'), bloc(2, 'to_review')], new Set([2]), OUI_NON).sousTitre, '1 bloc tranché sur 2 · 1 à voir.');
});

test('choice keys that are stored status names take the name blocks carry', () => {
  // the server sends the default choices with their stored keys, and block statuses translated
  const stored = [{ key: 'retenu', label: 'Retenu', resume: false }, { key: 'a_refaire', label: 'À refaire', resume: true },
    { key: 'ecarte', label: 'Écarté', resume: false }];
  const ch = T.documentChoices({ choices: stored });
  assert.deepEqual(ch.map((c) => c.cle), ['kept', 'to_redo', 'discarded']);
  assert.deepEqual(ch.map((c) => c.libelle), ['Garder', 'Reprendre', 'Écarter']);
  // a block decided "Retenu" comes back as `kept`: it counts, and its button is the lit one
  const blocks = [bloc(1, 'kept'), bloc(2, 'discarded'), bloc(3, 'to_review')];
  const s = T.summary(blocks, ch);
  assert.equal(s.tranches, 2);
  assert.equal(s.par.kept, 1);
  assert.equal(s.par.discarded, 1);
  assert.equal(T.statusLabel('kept', ch), 'Garder');
  // the swipe sides exist as soon as both kept and discarded are among the choices
  const mixed = T.documentChoices({ choices: [stored[0], { key: 'pas_assez', label: 'Pas assez', resume: true }, stored[2]] });
  assert.deepEqual(mixed.map((c) => c.cle), ['kept', 'pas_assez', 'discarded']);
  assert.equal(T.swiped(120, 0, 80, mixed), 'kept');
  assert.equal(T.swiped(-120, 0, 80, mixed), 'discarded');
});

test('a set mixing default and agent choices keeps digit shortcuts', () => {
  const mixed = [{ cle: 'kept', libelle: 'Retenu' }, { cle: 'pas_assez', libelle: 'Pas assez' }, { cle: 'discarded', libelle: 'Écarté' }];
  assert.deepEqual(mixed.map((c, i) => T.choiceShortcut(c, i, mixed)), ['1', '2', '3']);
  assert.deepEqual(T.DEFAULT_CHOICE.map((c, i) => T.choiceShortcut(c, i, T.DEFAULT_CHOICE)), ['R', 'F', 'E']);
  assert.equal(T.choiceShortcut(T.DEFAULT_CHOICE[0], 0), 'R');
});
