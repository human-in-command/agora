// Pure unit tests: the automatic handoff above a context threshold, interface side —
// the header button (on/off and threshold), the threshold menu, the day's counter,
// the "Ne pas relever automatiquement" item of the ⋯ menu (Cursor never, a session
// outside a spawn greyed), the Sessions labels and the thread line
// (auto-handoff-pure.js, session-actions-pure.js, events-pure.js).
//
// COMMAND (from the repository root):
//   node --test tests/front/releve-auto-182.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../web/js/${f}`, import.meta.url));
const P = await import(js('auto-handoff-pure.js'));
const G = await import(js('session-actions-pure.js'));
const E = await import(js('events-pure.js'));

const REGLAGE = { active: true, threshold: 300000, default: 300000, min: 150000, max: 900000,
  proposed: [150000, 200000, 300000, 400000], outils: ['claude-code', 'zcode'], today: 0 };

test('le bouton de l’en-tête dit l’état et le seuil', () => {
  assert.equal(P.button(null), null);
  const b = P.button(REGLAGE);
  assert.equal(b.etat, 'marche');
  assert.equal(b.texte, 'Relais auto · 300 k');
  assert.match(b.titre, /300 k/);
  const a = P.button({ ...REGLAGE, active: false, today: 2 });
  assert.equal(a.etat, 'arret');
  assert.equal(a.texte, 'Relais auto · arrêt');
  assert.match(a.titre, /2 relais automatiques aujourd’hui/);
  assert.doesNotMatch(JSON.stringify([b, a]), /Clara/);
});

test('le compteur du jour', () => {
  assert.equal(P.counter(0), '');
  assert.equal(P.counter(1), '1 relais automatique aujourd’hui');
  assert.equal(P.counter(3), '3 relais automatiques aujourd’hui');
});

test('le menu du threshold : les proposés, plus le seuil posé, triés', () => {
  const l = P.thresholds({ ...REGLAGE, threshold: 350000 });
  assert.deepEqual(l.map((s) => s.valeur), [150000, 200000, 300000, 350000, 400000]);
  assert.deepEqual(l.filter((s) => s.choisi).map((s) => s.texte), ['350 k']);
  assert.deepEqual(l.filter((s) => s.defaut).map((s) => s.valeur), [300000]);
});

const session = (x) => ({ id: 10, code: 'bobaj', ended_at: null, tool: 'claude-code',
  origin: { agora: true }, auto_handoff_excluded: false, end: { mode: 'process', via: 'launch' },
  threads: { open: [], closed: [] }, handoff: null, ...x });
const f = () => {};
const tous = { ouvrirFil: f, ajouterAFil: f, renommer: f, effort: f, relayer: f, passation: f,
  releveAuto: f, retirer: f, terminer: f };
const item = (s, ctx = tous) => G.sessionItems(s, ctx).find((i) => i !== '-' && /relever automatiquement/i.test(i.label));

test('menu ⋯ : « Ne pas relever automatiquement », puis sa levée', () => {
  const i = item(session());
  assert.equal(i.label, 'Ne pas relever automatiquement');
  assert.equal(i.desactive, false);
  const l = item(session({ auto_handoff_excluded: true }));
  assert.equal(l.label, 'Relever automatiquement de nouveau');
  assert.equal(l.desactive, false);
  assert.equal(item(session({ tool: 'gemini' })).desactive, false);
  assert.equal(item(session({ tool: 'zcode' })).desactive, false);
});

test('menu ⋯ : Cursor jamais, hors lancement et terminée grisés avec leur raison', () => {
  const c = item(session({ tool: 'cursor-agent' }));
  assert.equal(c.desactive, true);
  assert.match(c.aide, /Cursor/);
  const h = item(session({ origin: { agora: false } }));
  assert.equal(h.desactive, true);
  assert.match(h.aide, /hors d’Agora/);
  const t = item(session({ ended_at: '2026-11-10T10:00:00Z' }));
  assert.equal(t.desactive, true);
  assert.equal(t.aide, 'session terminée');
  const a = G.sessionItems(null, { agent: true, retirer: f })
    .find((x) => x !== '-' && /relever/.test(x.label));
  assert.equal(a.desactive, true);
  assert.match(a.aide, /agent entier/);
});

test('étiquettes de Sessions : relève auto, pas de relève auto', () => {
  assert.deepEqual(P.tags(session()), []);
  const en = P.tags(session({ handoff: { state: 'handoff_note', trigger: 'auto',
    triggered_context: 312000, triggered_threshold: 300000 } }));
  assert.equal(en[0].texte, 'relais auto');
  assert.match(en[0].titre, /312 k .* 300 k/);
  const rel = P.tags(session({ takeover_of: { id: 9, name: 'Dev', trigger: 'auto' } }));
  assert.equal(rel[0].texte, 'relais auto');
  assert.deepEqual(P.tags(session({ takeover_of: { id: 9, trigger: 'manuel' } })), []);
  assert.equal(P.tags(session({ auto_handoff_excluded: true }))[0].texte, 'pas de relais auto');
});

test('la ligne du fil dit la relève automatique, sa mesure et son seuil', () => {
  const m = { kind: 'system', event: 'invited', event_data: { par: 'relais',
    ancienne: 'agora-claude@sentinel#volak', releve: 'agora-claude@sentinel#bobaj',
    declencheur: 'auto', contexte: 312000, seuil: 300000 } };
  assert.equal(E.eventRendering(m).texte, 'agora-claude repart dans une session neuve · relève automatique, 312 k > 300 k');
  const manuel = { ...m, event_data: { ...m.event_data, declencheur: undefined } };
  assert.equal(E.eventRendering(manuel).texte, 'agora-claude repart dans une session neuve');
});

test('la ligne du fil dit le nom une fois, qui a demandé le relais, ce qui change et le motif', () => {
  const ligne = (d) => E.eventRendering({ kind: 'system', event: 'invited', event_data: { par: 'relais',
    ancienne: 'agora-claude@sentinel#Assistant personnel', releve: 'agora-claude@sentinel#Assistant personnel', ...d } }).texte;
  assert.equal(ligne({ requested_by: 'agent', reason: 'tâche plus dure', changes: { effort: ['medium', 'high'] } }),
    'Assistant personnel repart dans une session neuve, à sa demande : tâche plus dure · effort medium → high');
  assert.equal(ligne({ requested_by: 'agent', requester: 'agora-claude@sentinel#Pilote', reason: 'contexte plein' }),
    'Assistant personnel repart dans une session neuve, à la demande de Pilote : contexte plein');
  assert.equal(ligne({ requested_by: 'human', requester: 'clara@agora' }),
    'Assistant personnel repart dans une session neuve, à la demande de Clara');
  assert.equal(ligne({ declencheur: 'auto', account_switch: true, changes: { tool: ['claude-code', 'gemini'] } }),
    'Assistant personnel repart dans une session neuve · changement d’abonnement · outil claude-code → gemini');
});
