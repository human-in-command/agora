// Pure unit tests: the Sessions screen — filter by context size (sessions-pure.js) and
// batch handoff on the selection (handoff-pure.js): who leaves, who is excluded and why,
// the limit of 10, the effect said before sending, the report per session. No import
// in the tested modules, neither DOM nor network.
//
// COMMAND (from the repository root):
//   node tests/front/sessions-539.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
let S; let R;
try {
  S = await import(fileURLToPath(new URL(dossier + 'sessions-pure.js', import.meta.url)));
  R = await import(fileURLToPath(new URL(dossier + 'handoff-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const ses = (id, pct, extra) => ({ id, role: `s${id}`, code: `c${id}`, machine: 'sentinel', state: 'listening',
  ended_at: null, handoff: null, end: { mode: 'process', via: 'launch' },
  metrics: pct == null ? null : { percent: pct, context_used: 1000 }, ...extra });
const ids = (l) => l.map((x) => x.id);

// -- filter by context ---------------------------------------------------------------

cas('filtre : trois choix lisibles, « tout » d’abord, puis ≥ 50 % et ≥ 75 %', () => {
  assert.deepEqual(S.CONTEXT_FILTERS.map(([v]) => v), [null, 50, 75]);
  assert.deepEqual(S.CONTEXT_FILTERS.map(([, l]) => l), ['tout', '≥ 50 %', '≥ 75 %']);
});

cas('filtre : sans seuil, tout passe (copie, ordre gardé)', () => {
  const l = [ses(1, 10), ses(2, null), ses(3, 90)];
  const r = S.filterContext(l, null);
  assert.deepEqual(ids(r), [1, 2, 3]);
  assert.notEqual(r, l);
});

cas('filtre : au seuil pile compris, les sessions sans mesure exclues, ordre gardé', () => {
  const l = [ses(1, 49.9), ses(2, 50), ses(3, null), ses(4, 88), ses(5, 75)];
  assert.deepEqual(ids(S.filterContext(l, 50)), [2, 4, 5]);
  assert.deepEqual(ids(S.filterContext(l, 75)), [4, 5]);
});

// -- batch handoff ----------------------------------------------------------------------

cas('lot : la limite est 10', () => { assert.equal(R.HANDOFF_BATCH_MAX, 10); });

cas('lot : seules les sessions relayables partent ; les autres exclues avec leur raison', () => {
  const l = [ses(1, 80), ses(2, 60, { handoff: { id: 4, state: 'handoff_note' } }),
    ses(3, 70, { ended_at: '2026-10-09T10:00:00Z' }), ses(4, 50, { handoff: { id: 5, state: 'done', successor: { name: 'x' } } })];
  const r = R.handoffBatch(l);
  assert.deepEqual(ids(r.parties), [1]);
  assert.deepEqual(r.exclues.map((x) => [x.s.id, x.raison]), [[2, 'relais en cours'], [3, 'terminée'], [4, 'relayée']]);
  assert.equal(r.desactive, false);
  assert.equal(r.libelle, 'Passer le relais à la sélection…');
});

cas('lot : au-delà de 10 relayables, le bouton le dit et se désactive', () => {
  const l = Array.from({ length: 11 }, (_, i) => ses(i + 1, 80));
  const r = R.handoffBatch(l);
  assert.equal(r.trop, true);
  assert.equal(r.desactive, true);
  assert.equal(r.libelle, 'Relais : 10 au plus (11 sélectionnées)');
  const dix = R.handoffBatch(l.slice(0, 10));
  assert.equal(dix.trop, false);
  assert.equal(dix.desactive, false);
});

cas('lot : rien de relayable → désactivé, et le titre dit pourquoi', () => {
  const r = R.handoffBatch([ses(1, 80, { handoff: { id: 4, state: 'launch' } })]);
  assert.equal(r.desactive, true);
  assert.equal(r.titre, 'Aucune session sélectionnée ne peut passer le relais');
});

cas('lot : l’effet dit avant d’envoyer (une, plusieurs)', () => {
  assert.equal(R.batchHandoffEffect(1), '1 relève lancée ; l’ancienne terminée une fois sa passation écrite.');
  assert.equal(R.batchHandoffEffect(3),
    '3 relèves lancées l’une après l’autre ; les anciennes terminées une fois leur passation écrite.');
});

cas('lot : l’effet par session vient de `fin` (terminée, fermée, marquée)', () => {
  assert.equal(R.shortHandoffEffect(ses(1, 1)), 'relève lancée, puis terminée par sa machine');
  assert.equal(R.shortHandoffEffect(ses(1, 1, { end: { mode: 'agora_only' } })), 'relève lancée, puis fermée dans Agora');
  assert.equal(R.shortHandoffEffect(ses(1, 1, { end: { mode: 'none', code: 'pas_lancee' } })),
    'relève lancée ; tenue hors d’Agora, marquée « relayée » : à fermer toi-même');
});

cas('lot : le compte rendu par session (la ligne du serveur, ou le refus et sa raison)', () => {
  assert.equal(R.handoffResult({ session_id: 1, ok: true, line: 'Relais demandé à s1.' }), 'Relais demandé à s1.');
  assert.equal(R.handoffResult({ session_id: 1, ok: true }), 'relais demandé');
  assert.equal(R.handoffResult({ session_id: 2, ok: false, code: 'relais_en_cours', reason: 'Un relais est déjà en cours.' }),
    'refusé : Un relais est déjà en cours');
  assert.equal(R.handoffResult({ session_id: 2, ok: false, code: 'x' }), 'refusé : x');
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
