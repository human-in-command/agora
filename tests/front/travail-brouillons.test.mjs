// Pure unit tests: a typed and not yet sent remark is never lost — neither by a status,
// nor by a change of block, nor by a filter that leaves no block ("Retenu 0"), nor when
// the browser refuses storage. One draft per block, until sent.
//
// COMMAND (from the repository root):
//   node --test tests/front/travail-brouillons.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../web/js/decks-pure.js', import.meta.url));
const T = await import(chemin);

/** A fake storage, in the image of localStorage. */
function stockage(init = {}) {
  const m = new Map(Object.entries(init));
  return { getItem: (k) => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, String(v)),
    removeItem: (k) => m.delete(k), m };
}
/** A refused storage (private browsing, blocked data): everything throws. */
const refuse = { getItem() { throw new Error('refusé'); }, setItem() { throw new Error('refusé'); },
  removeItem() { throw new Error('refusé'); } };

test('un brouillon par bloc : changer de bloc garde celui de l’ancien et rend celui du nouveau', () => {
  const s = stockage();
  const b = T.drafts(s);
  b.garder(67, 'à revoir : la marge');
  b.garder(68, 'trop serré');
  assert.equal(b.lire(67), 'à revoir : la marge');
  assert.equal(b.lire(68), 'trop serré');
  assert.equal(b.lire(69), '');
  assert.equal(s.m.get(T.blockDraftKey(67)), 'à revoir : la marge');
});

test('le stockage refusé ne perd rien : le brouillon vit en mémoire', () => {
  const b = T.drafts(refuse);
  b.garder(67, 'dicté sans stockage');
  assert.equal(b.lire(67), 'dicté sans stockage');
  assert.deepEqual(b.blocs(), [67]);
});

test('sans stockage du tout (null) : en mémoire aussi', () => {
  const b = T.drafts(null);
  b.garder(3, 'x');
  assert.equal(b.lire(3), 'x');
});

test('un brouillon d’avant (rechargement de la page) se relit depuis le stockage', () => {
  const s = stockage({ [T.blockDraftKey(67)]: 'tapé hier' });
  const b = T.drafts(s);
  assert.equal(b.lire(67), 'tapé hier');
  assert.equal(b.a(67), true);
});

test('l’envoi efface le brouillon, en mémoire et dans le stockage', () => {
  const s = stockage();
  const b = T.drafts(s);
  b.garder(67, 'envoyé');
  b.garder(67, '');
  assert.equal(b.lire(67), '');
  assert.equal(b.a(67), false);
  assert.equal(s.m.has(T.blockDraftKey(67)), false);
  assert.deepEqual(b.blocs(), []);
});

test('un brouillon fait d’espaces seulement ne compte pas pour l’indicateur, mais se garde', () => {
  const b = T.drafts(stockage());
  b.garder(5, '  ');
  assert.equal(b.lire(5), '  ');
  assert.equal(b.a(5), false);
});

test('le bloc courant : un filtre qui ne laisse aucun bloc, puis « Tout », ramène au bloc d’avant', () => {
  // An observed case: remark typed on #67, click on the "Retenu 0" filter (taken for the
  // decision button), back to "Tout".
  const tout = [60, 67, 70];
  let garde = T.keptBeforeFilter(67, null);
  assert.equal(garde, 67);
  const vide = T.currentBlock([], 67, garde);
  assert.equal(vide, null);
  garde = T.keptBeforeFilter(vide, garde); // a second filter change does not forget it
  assert.equal(garde, 67);
  assert.equal(T.currentBlock(tout, vide, garde), 67, 'retour à #67, pas au premier bloc');
});

test('le bloc courant : resté dans la liste, il reste ; sorti, le gardé s’il y est, sinon le premier', () => {
  assert.equal(T.currentBlock([1, 2, 3], 2, 3), 2);
  assert.equal(T.currentBlock([1, 3], 2, 3), 3);
  assert.equal(T.currentBlock([1, 3], 2, 9), 1);
  assert.equal(T.currentBlock([1, 3], null, null), 1);
  assert.equal(T.currentBlock([], 2, 2), null);
});

test('le bloc gardé prime sur celui que l’écran a pris par défaut', () => {
  // #67 chosen, "À voir" filter without #67: the screen shows #60; "Tous" brings #67 back
  assert.equal(T.keptBeforeFilter(60, 67), 67);
  assert.equal(T.currentBlock([60, 67, 70], 67, 67), 67);
  assert.equal(T.keptBeforeFilter(null, null), null);
});

test('les filtres ne portent plus le libellé « Retenu » ni « Écarté » des boutons de décision', () => {
  // "À refaire" is invariable: the filter is told apart by its form (a single-piece
  // "Afficher" selector, without icon), not by the word.
  const decisions = new Set([T.LABELS.retenu, T.LABELS.ecarte]);
  for (const [, lib] of T.filtersOf()) assert.equal(decisions.has(lib), false, lib);
  assert.equal(T.accountLabel('kept', 3), '3 retenus');
  assert.equal(T.accountLabel('kept', 1), '1 retenu');
  assert.equal(T.accountLabel('discarded', 0), '0 écarté');
  assert.equal(T.accountLabel('to_redo', 2), '2 à refaire');
  for (const s of ['kept', 'discarded', 'to_redo', 'to_review']) assert.notEqual(T.accountLabel(s, 2), T.LABELS[s]);
});

test('un filtre qui ne laisse aucun bloc dit pourquoi et propose de le retirer', () => {
  const v = T.filterBanner('kept', 0, 12);
  assert.equal(v.vide, true);
  assert.equal(v.texte, 'Aucun bloc retenu : le filtre « Retenus » masque les 12 blocs de l’assemblage.');
  assert.equal(v.action, 'Tout afficher');
  assert.equal(T.filterBanner('captures', 0, 1).texte, 'Aucun fichier : le filtre « Fichiers » masque le seul bloc de l’assemblage.');
  const p = T.filterBanner('to_review', 2, 12);
  assert.equal(p.vide, false);
  assert.equal(p.texte, 'Filtre « À voir » : 2 blocs sur 12.');
  assert.equal(T.filterBanner('tout', 0, 12), null);
  assert.equal(T.filterBanner('inconnu', 0, 12), null);
});

test('l’envoi qui échoue (409 ou autre) ne touche pas au brouillon ; celui qui réussit l’efface', () => {
  const s = stockage();
  const b = T.drafts(s);
  b.garder(72, 'à reprendre');
  // the screen only erases after the 2xx response: a refusal leaves everything in place
  assert.equal(b.lire(72), 'à reprendre');
  assert.equal(T.sendClears('à reprendre', b.lire(72)), true);
  // typed again during sending: the rest is kept
  assert.equal(T.sendClears('à reprendre', 'à reprendre, et la marge'), false);
});

test('a remark just sent does not come back as a draft when its input leaves the page', () => {
  const b = T.drafts(stockage());
  const ta = Object.assign(new EventTarget(), { value: b.lire(72) });
  const type = (v) => { ta.value = v; ta.dispatchEvent(new Event('input')); };
  T.followDraft(ta, (text) => b.garder(72, text));
  type('à reprendre');
  assert.equal(b.lire(72), 'à reprendre');
  // sent: the draft is erased, then the rendering removes the focused input, and the
  // browser fires `change` with the text already kept
  b.garder(72, '');
  ta.dispatchEvent(new Event('change'));
  assert.equal(b.lire(72), '');
  // a text only `change` tells about (autofill) is still kept
  ta.value = 'la suite';
  ta.dispatchEvent(new Event('change'));
  assert.equal(b.lire(72), 'la suite');
});

/* -- Continued (defects found by the end-to-end test). */

test('409 : le bloc du refus garde les remarques connues s’il n’en porte pas', () => {
  const r1 = { id: 1, body: 'déjà là' };
  const connu = { id: 72, version: 2, status: 'to_review', remarks: [r1] };
  // the server returns the block without its remarks (empty list): ours are kept
  const sansListe = T.mergeConflict(connu, { id: 72, version: 3, status: 'kept', remarks: [] });
  assert.equal(sansListe.version, 3);
  assert.equal(sansListe.status, 'kept');
  assert.deepEqual(sansListe.remarks, [r1]);
  const absente = T.mergeConflict(connu, { id: 72, version: 3, status: 'kept' });
  assert.deepEqual(absente.remarks, [r1]);
  // a refusal that carries them is authoritative
  const r2 = { id: 2, body: 'nouvelle' };
  assert.deepEqual(T.mergeConflict(connu, { id: 72, version: 3, remarks: [r1, r2] }).remarks, [r1, r2]);
  assert.equal(T.mergeConflict(null, { id: 72, remarks: [] }).id, 72);
  assert.equal(T.mergeConflict(connu, null), connu);
});

test('409 : le texte est celui de l’écran, accentué, sans identifiant ni numéro de version', () => {
  const corps = { error: 'stale_version',
    why: 'Le bloc 72 est en version 3 (derniere ecriture : humain@x) ; vous ecriviez sur la version 2.',
    block: { id: 72, version: 3, status: 'kept', modified_by: { handle: 'humain@x' } } };
  const avecNom = T.conflict({ status: 409, body: corps }, () => 'Une personne');
  assert.equal(avecNom.message, 'Une personne a changé ce bloc entre-temps : il est maintenant « garder ». '
    + 'Ton choix n’est pas parti ; vérifie et recommence.');
  assert.doesNotMatch(avecNom.message, /version|@|\d/);
  const sansNom = T.conflict({ status: 409, body: { ...corps, block: { ...corps.block, modified_by: null } } }, () => 'X');
  assert.match(sansNom.message, /^Quelqu’un a changé ce bloc entre-temps : il est maintenant « garder »\./);
  assert.match(T.conflict({ status: 409, body: corps }).message, /^Quelqu’un/, 'sans fonction de nom');
});

test('le stockage persistant ou non : la question avant de quitter ne se pose que sans stockage', () => {
  assert.equal(T.drafts(stockage()).persistant(), true);
  assert.equal(T.drafts(refuse).persistant(), false);
  assert.equal(T.drafts(null).persistant(), false);
  assert.equal(T.leaveQuestion(true, [72], [72, 73]), null, 'avec stockage, le brouillon revient');
  assert.equal(T.leaveQuestion(false, [], [72, 73]), null);
  assert.equal(T.leaveQuestion(false, [99], [72, 73]), null, 'brouillon d’un autre document');
  assert.equal(T.leaveQuestion(false, [72], [72, 73]), 'Une remarque n’est pas envoyée : quitter quand même ?');
  assert.equal(T.leaveQuestion(false, [72, 73], [72, 73]), '2 remarques ne sont pas envoyées : quitter quand même ?');
  assert.equal(T.leaveQuestion(false, [], [72], true), 'Une remarque n’est pas envoyée : quitter quand même ?');
  assert.equal(T.leaveQuestion(false, [72], [72], true), '2 remarques ne sont pas envoyées : quitter quand même ?');
  const doc = T.drafts(stockage());
  doc.garderDocument(6, 'globale');
  assert.equal(doc.lireDocument(6), 'globale');
  assert.equal(doc.aDocument(6), true);
  doc.garderDocument(6, '');
  assert.equal(doc.aDocument(6), false);
  // the page memory keeps the draft, storage refused: the list returns it
  const b = T.drafts(refuse);
  b.garder(72, 'pas envoyée');
  assert.equal(T.leaveQuestion(b.persistant(), b.blocs(), [72]), 'Une remarque n’est pas envoyée : quitter quand même ?');
});

test('un brouillon masqué par le filtre se signale, avec de quoi y revenir', () => {
  const doc = [60, 67, 70, 72];
  const x = T.hiddenDrafts('kept', [70], doc, [67]);
  assert.equal(x.id, 67);
  assert.equal(x.texte, 'Remarque pas envoyée sur le bloc #67 (masqué par le filtre)');
  assert.equal(x.action, 'Y revenir');
  // empty filter: nothing is shown, the draft is hidden too
  assert.equal(T.hiddenDrafts('discarded', [], doc, [67]).id, 67);
  // several: in document order, the first one first
  const p = T.hiddenDrafts('to_review', [60], doc, [72, 67]);
  assert.deepEqual(p.ids, [67, 72]);
  assert.equal(p.texte, 'Remarques pas envoyées sur les blocs #67, #72 (masqués par le filtre)');
  // shown, "Tous", or block of another document: nothing
  assert.equal(T.hiddenDrafts('kept', [67], doc, [67]), null);
  assert.equal(T.hiddenDrafts('tout', [], doc, [67]), null);
  assert.equal(T.hiddenDrafts('kept', [], doc, [99]), null);
});

test('focus après une décision : la carte suivante, sinon le bouton, sinon la carte d’avant', () => {
  // "Tous": the card stays, focus moves to the next one
  assert.deepEqual(T.focusAfterDecision([1, 2, 3], 2, [1, 2, 3], 'kept'), { bloc: 3, quoi: 'carte' });
  // last card: focus stays on the button
  assert.deepEqual(T.focusAfterDecision([1, 2, 3], 3, [1, 2, 3], 'discarded'), { bloc: 3, quoi: 'st-discarded' });
  // "À voir" filter: the decided card leaves, the next one takes focus
  assert.deepEqual(T.focusAfterDecision([1, 2, 3], 2, [1, 3], 'kept'), { bloc: 3, quoi: 'carte' });
  // the last one leaves: the previous card
  assert.deepEqual(T.focusAfterDecision([1, 2, 3], 3, [1, 2], 'kept'), { bloc: 2, quoi: 'carte' });
  assert.equal(T.focusAfterDecision([3], 3, [], 'kept'), null);
});

test('le doigt sur l’image : un toucher l’agrandit, un glissé change de carte', () => {
  assert.equal(T.isTouch(0, 0), true);
  assert.equal(T.isTouch(4, -5), true);
  assert.equal(T.isTouch(12, 0), false);
  assert.equal(T.isTouch(-3, 15), false);
  assert.equal(T.isTouch(8, 0, 6), false, 'seuil donné');
  // a clear swipe stays a gesture, wherever it starts from
  assert.equal(T.swiped(150, 0), -1);
});
