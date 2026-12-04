// Pure unit tests: emoji reactions on a message — the palette, the "who reacted"
// text, the action of a click on a pill, what can receive a reaction, the path of the
// action and the pills to redraw on the thread heartbeat.
//
// COMMAND (from the repository root):
//   node --test tests/front/

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const charger = (f) => import(fileURLToPath(new URL(
  `../../sentinel_agora/v2/static/js/${f}`, import.meta.url)));
let R;
try {
  R = await charger('reactions-pure.js');
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const p = (emoji, who, extra) => ({ emoji, libelle: R.LABELS[emoji] || emoji, count: who.length,
  mine: who.some((w) => w.me), who, ...extra });
const moi = { name: 'Clara', me: true };
const cam = { name: 'Camille', me: false };
const ana = { name: 'Ana', me: false };

cas('la palette : douze émojis, dans l’ordre, avec leur libellé', () => {
  assert.deepEqual(R.SET.map(([e]) => e),
    ['👍', '❤️', '🎉', '👏', '🙏', '✅', '👀', '🤔', '🚀', '⚠️', '😕', '👎']);
  assert.equal(R.LABELS['👎'], 'Pas d’accord');
  assert.equal(R.LABELS['❤️'], 'J’adore');
  assert.equal(R.LABELS['⚠️'], 'Attention');
});

cas('le chemin du geste encode le sélecteur de variante (❤️, ⚠️)', () => {
  assert.equal(R.reactionPath(253, 7, '❤️'), '/api/v3/ui/threads/253/messages/7/reactions/%E2%9D%A4%EF%B8%8F');
  assert.equal(decodeURIComponent(R.reactionPath(253, 7, '⚠️').split('/').pop()), '⚠️');
});

cas('qui : « Toi » à la place de son nom, dans l’ordre de pose', () => {
  assert.equal(R.whoText(p('👍', [moi])), 'Toi');
  assert.equal(R.whoText(p('👍', [cam, moi])), 'Camille et toi');
  assert.equal(R.whoText(p('👍', [moi, cam])), 'Toi et Camille');
  assert.equal(R.whoText(p('👍', [moi, cam, ana])), 'Toi, Camille et Ana');
  assert.equal(R.whoText(p('👍', [])), '');
});

cas('la bulle : qui · libellé, et ce que fait un clic', () => {
  assert.deepEqual(R.bubble(p('👍', [moi, cam])),
    { qui: 'Toi et Camille', libelle: 'D’accord', aide: 'Clic : retirer ta réaction' });
  assert.deepEqual(R.bubble(p('👏', [cam])),
    { qui: 'Camille', libelle: 'Bravo', aide: 'Clic : réagir aussi' });
  assert.equal(R.tagLabel(p('👏', [cam])), 'Bravo, 1 : Camille. Clic : réagir aussi');
});

cas('un clic : retire la sienne, sinon pose', () => {
  const ps = [p('👍', [moi, cam]), p('👏', [cam])];
  assert.equal(R.action(ps, '👍'), 'retirer');
  assert.equal(R.action(ps, '👏'), 'poser');
  assert.equal(R.action(ps, '🎉'), 'poser');
  assert.equal(R.action(undefined, '🎉'), 'poser');
});

cas('les émojis déjà posés par soi (marqués dans la palette)', () => {
  assert.deepEqual(R.setOnes([p('👍', [moi, cam]), p('👏', [cam]), p('😕', [moi])]), ['👍', '😕']);
  assert.deepEqual(R.setOnes(null), []);
});

cas('ce qui reçoit une réaction : un message d’auteur, ni effacé ni masqué', () => {
  const a = { agent_type: 'claude', handle: 'x@s' };
  assert.equal(R.canReact({ id: 1, thread_id: 3, kind: 'message', author: a }), true);
  assert.equal(R.canReact({ id: 1, thread_id: 3, kind: 'request', author: { agent_type: 'humain' } }), true);
  assert.equal(R.canReact({ id: 1, thread_id: 3, kind: 'system', author: null }), false);
  assert.equal(R.canReact({ id: 1, thread_id: 3, kind: 'message', author: null }), false);
  assert.equal(R.canReact({ id: 1, thread_id: 3, kind: 'message', author: a, deleted: true }), false);
  assert.equal(R.canReact({ id: 1, thread_id: 3, kind: 'message', author: a, hidden: true }), false);
  assert.equal(R.canReact({ id: 1, kind: 'message', author: a }), false);
});

cas('le chemin du geste : l’émoji encodé dans la route', () => {
  assert.equal(R.reactionPath(253, 14301, '👍'),
    '/api/v3/ui/threads/253/messages/14301/reactions/%F0%9F%91%8D');
});

cas('la signature des pastilles : change avec le nombre, le sien, qui', () => {
  const a = [p('👍', [moi, cam])];
  assert.equal(R.fingerprint(a), R.fingerprint([p('👍', [moi, cam])]));
  assert.notEqual(R.fingerprint(a), R.fingerprint([p('👍', [moi])]));
  assert.notEqual(R.fingerprint(a), R.fingerprint([p('👍', [cam, moi])]));
  assert.equal(R.fingerprint(undefined), '');
  assert.equal(R.fingerprint([]), '');
});

cas('au battement : seuls les messages dont les pastilles changent', () => {
  const affiches = new Map([[1, R.fingerprint([p('👍', [moi])])], [2, ''], [3, R.fingerprint([p('🙏', [cam])])]]);
  const carte = { 1: [p('👍', [moi])], 2: [p('🎉', [cam])] };
  // 1: identical; 2: appears; 3: disappeared from the map, hence emptied.
  assert.deepEqual(R.toRedraw(affiches, carte), [2, 3]);
  // a message out of view is not redrawn
  assert.deepEqual(R.toRedraw(new Map(), { 9: [p('👍', [moi])] }), []);
});

console.log(`${n - echecs}/${n} cas passent`);
process.exit(echecs ? 1 : 0);
