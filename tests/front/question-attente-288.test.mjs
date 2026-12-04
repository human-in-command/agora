// Pure unit tests: the answer arriving live sets its time on the question in memory,
// as questionRetiree sets the withdrawal; the bubble leading back to a question off
// screen is placed at its height in the scroll (question-bubble-pure.js).
//
// COMMAND (from the repository root):
//   node tests/front/question-attente-288.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
let E; let B;
try { E = await import(js('events-pure.js')); B = await import(js('question-bubble-pure.js')); }
catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}
const demande = (extra) => ({ id: 96315, thread_id: 385, kind: 'request',
  content: 'La question', author: { agent_type: 'claude' }, ...extra });

// -- questionRepondue: the answer arrives live -----------------------------------

cas('la réponse pose son heure sur la question, sans la toucher', () => {
  const q = demande();
  const r = E.answeredQuestion(q, { kind: 'message', created_at: '2026-11-20T12:34:56Z',
    author: { agent_type: 'humain' }, reply_to: 96315 });
  assert.equal(r.answered_at, '2026-11-20T12:34:56Z');
  assert.equal(q.repondu_a, undefined); // the received question does not change
});

// -- bullesQuestions: where to put the bubble -------------------------------------

const fen = { scrollTop: 2000, clientHeight: 500, scrollHeight: 3000 };

cas('une question à l\'écran n\'a pas de bulle', () => {
  assert.deepEqual(B.questionBubbles([{ rid: 1, haut: 2200, hauteur: 300 }], fen), []);
});

cas('une question à moitié sortie mais assez vue n\'a pas de bulle', () => {
  assert.deepEqual(B.questionBubbles([{ rid: 1, haut: 1800, hauteur: 300 }], fen), []);
});

cas('une question au-dessus : une bulle vers le haut, à sa hauteur dans le scroll', () => {
  const [b] = B.questionBubbles([{ rid: 7, haut: 1200, hauteur: 300 }], fen);
  assert.deepEqual(b.rids, [7]);
  assert.equal(b.sens, 'haut');
  assert.equal(b.y, Math.round((1200 + 60) / 3000 * 500)); // 210
});

cas('une question en dessous : la bulle dit « plus bas »', () => {
  const [b] = B.questionBubbles([{ rid: 7, haut: 2600, hauteur: 200 }], fen);
  assert.equal(b.sens, 'bas');
});

cas('la bulle reste dans la fenêtre (marges)', () => {
  const [haut] = B.questionBubbles([{ rid: 1, haut: 0, hauteur: 40 }], fen);
  assert.equal(haut.y, B.MARGIN);
});

cas('deux questions proches n\'en font qu\'une, avec le compte', () => {
  const l = B.questionBubbles([{ rid: 2, haut: 1300, hauteur: 100 }, { rid: 1, haut: 1200, hauteur: 80 }], fen);
  assert.equal(l.length, 1);
  assert.deepEqual(l[0].rids, [1, 2]);
});

cas('deux questions éloignées : deux bulles', () => {
  const l = B.questionBubbles([{ rid: 1, haut: 100, hauteur: 80 }, { rid: 2, haut: 1500, hauteur: 80 }], fen);
  assert.equal(l.length, 2);
});

cas('fenêtre vide ou carte sans hauteur : rien', () => {
  assert.deepEqual(B.questionBubbles([{ rid: 1, haut: 0, hauteur: 0 }], fen), []);
  assert.deepEqual(B.questionBubbles([{ rid: 1, haut: 0, hauteur: 50 }], {}), []);
});

cas('le libellé dit combien et où', () => {
  assert.equal(B.bubbleLabel(1, 'haut'), 'Une question t’attend plus haut — y aller');
  assert.equal(B.bubbleLabel(2, 'bas'), '2 questions t’attendent plus bas — y aller');
});

console.log(`${n - echecs}/${n} cas passent`);
if (echecs) process.exit(1);
