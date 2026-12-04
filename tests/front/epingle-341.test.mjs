// Pure unit tests: pinning documents and review decks on the interface side (a
// dedicated "Épinglés" section protected from "Tout ranger", persistence even after
// reading/filing or on a note, API paths, card fingerprint and discreet system
// lines). Neither DOM nor network.
//
// COMMAND (from the repository root):
//   node --test tests/front/epingle-341.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
const D = await import(js('documents-pure.js'));
const E = await import(js('events-pure.js'));
const T = await import(js('decks-pure.js'));

const l = (id, plus = {}) => ({
  genre: 'travail', cle: `t${id}`, id, titre: `Doc ${id}`, nature: 'read', audience: 'human', ...plus,
});

test('classerCarte : les épinglés vivants ont leur section dédiée, même rangés ou en note, et échappent à Pour toi / Tout ranger', () => {
  const c = D.classifyCard([
    l(10, { state: 'new' }),
    l(953, { pinned_at: '2026-11-26T18:52:00Z', pinned_by: 'source-matrix-claude@sentinel', audience: 'agents', state: 'open' }),
    l(954, { pinned_at: '2026-11-26T18:50:00Z', pinned_by: 'clara@agora', state: 'filed', comment: 'read' }),
    l(11, { state: 'filed', comment: 'read' }),
    l(12, { archived_at: '2026-11-26T19:00:00Z', pinned_at: '2026-11-26T18:40:00Z' }),
  ]);
  // Sorted by pinning order (954 pinned before 953)
  assert.deepEqual(c.epingles.map((x) => x.id), [954, 953]);
  // Neither in pourToi ("Tout ranger" only touches c.pourToi), nor hidden in ranges/notes
  assert.deepEqual(c.pourToi.map((x) => x.id), [10]);
  assert.deepEqual(c.notes, []);
  // An archived document (12) goes into ranges, never into epingles
  assert.deepEqual(c.ranges.map((x) => x.id), [11, 12]);
  assert.equal(c.nouveaux, 1);
});

test('fusionner, signatureCarte et cheminEpingle portent pinned_at / pinned_by', () => {
  const lignes = D.merge([], null, [
    { id: 7, title: 'Cadre', owner: { handle: 'clara@agora' }, created_at: '2026-11-26T18:00:00Z',
      nature: 'read', block_count: 1, pinned_at: '2026-11-26T18:10:00Z', pinned_by: 'clara@agora' },
  ]);
  assert.equal(lignes[0].pinned_at, '2026-11-26T18:10:00Z');
  assert.equal(lignes[0].pinned_by, 'clara@agora');

  const sigAvant = D.cardSignature([{ ...lignes[0], pinned_at: null }]);
  const sigApres = D.cardSignature(lignes);
  assert.notEqual(sigAvant, sigApres);

  assert.equal(D.pinPath(2479, 'travail', 1204, 'pin'), '/api/v3/ui/threads/2479/decks/1204/pin');
  assert.equal(D.pinPath(2479, 'texte', 954, 'unpin'), '/api/v3/ui/threads/2479/documents/954/unpin');
});

test('lignes système epingle_doc : reconnues, jamais confondues avec un dépôt, et restent discrètes (Niveau 3)', () => {
  const sys = (event_data) => ({ id: 1, kind: 'system', event: 'document', event_data });
  const epDoc = sys({ epingle_doc: 'epingler', qui: 'clara@agora', titre: 'Cadre', document: 954, travail_id: 1204 });
  const desepTr = sys({ epingle_doc: 'desepingler', qui: 'assistant-claude@sentinel « Assistant »', titre: 'Plan', document: 7, travail: true });

  assert.equal(D.isPinLine(epDoc), true);
  assert.equal(D.isPinLine(desepTr), true);
  assert.equal(D.isDepositLine(epDoc), false);
  assert.equal(T.isDeckLine(desepTr), false);

  assert.equal(E.eventRendering(epDoc).texte, 'Clara a épinglé « Cadre »');
  assert.equal(E.eventRendering(desepTr).texte, 'Assistant a désépinglé « Plan »');
  assert.equal(E.classifyEvent(epDoc), null);
  assert.equal(E.classifyEvent(desepTr), null);
});
