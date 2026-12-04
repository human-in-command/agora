// the Network view no longer draws closed threads; the sessions that only hold on to
// them leave with them, unless they are working. Live only: in replay, everything
// stays.
import assert from 'node:assert/strict';

const R = await import(new URL('../../sentinel_agora/v2/static/js/network-pure.js', import.meta.url));

let n = 0, echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.log(`# ÉCHEC : ${nom}\n#   ${e.message.split('\n')[0]}`); }
}

/** Thread 1 open: a, b (b also member of closed thread 2). Thread 2 closed: b, c, d.
 *  Thread 3 closed: e alone, Clara wrote there. Thread 4 open: f mute member.
 *  g: alive, without a thread over the period. */
function fenetre() {
  const s = (code) => ({ code, session_id: code.charCodeAt(0), state: 'ecoute', messages: 1 });
  return {
    sessions: ['a', 'b', 'c', 'd', 'e', 'f', 'g'].map(s),
    threads: [
      { id: 1, state: 'open', sessions: [{ code: 'a' }, { code: 'b' }], members: [], humans: [] },
      { id: 2, state: 'closed', sessions: [{ code: 'b' }, { code: 'c' }], members: ['d'], humans: [] },
      { id: 3, state: 'closed', sessions: [{ code: 'e' }], members: [], humans: [{ handle: 'clara@agora' }] },
      { id: 4, state: 'open', sessions: [], members: ['f'], humans: [] },
    ],
    humans: [{ handle: 'clara@agora', threads: [{ thread_id: 1 }, { thread_id: 3 }] }],
  };
}
const codes = (w) => w.sessions.map((s) => s.code).join('');
const ids = (w) => w.threads.map((t) => t.id).join(',');

cas('au direct, les fils fermés ne sont plus dessinés, muets ou non', () => {
  assert.equal(ids(R.withoutClosedThreads(fenetre())), '1,4');
});

cas('une session qui ne tient plus qu’à des fils fermés part (participante ou membre)', () => {
  assert.equal(codes(R.withoutClosedThreads(fenetre())), 'abfg');
});

cas('une session qui tient aussi à un fil ouvert reste ; sans fil du tout, elle reste', () => {
  const r = R.withoutClosedThreads(fenetre());
  assert.ok(r.sessions.some((s) => s.code === 'b'));
  assert.ok(r.sessions.some((s) => s.code === 'g'));
  assert.deepEqual(r.threads.find((t) => t.id === 1).sessions.map((p) => p.code), ['a', 'b']);
});

cas('une session au travail reste, même seule avec un fil fermé', () => {
  const r = R.withoutClosedThreads(fenetre(), new Set(['c', 'e']));
  assert.equal(codes(r), 'abcefg');
});

cas('les humains restent, leurs traits vers les fils fermés s’en vont', () => {
  const r = R.withoutClosedThreads(fenetre());
  assert.deepEqual(r.humans[0].threads.map((p) => p.thread_id), [1]);
});

cas('en rejeu rien ne bouge ; sans fil fermé, la fenêtre revient telle quelle', () => {
  const w = fenetre();
  assert.equal(R.withoutClosedThreads(w, new Set(), { debutMs: 0, finMs: 1 }), w);
  const ouverte = { ...w, threads: w.threads.filter((t) => t.state === 'open') };
  assert.equal(R.withoutClosedThreads(ouverte), ouverte);
  assert.equal(R.withoutClosedThreads(null), null);
});

cas('la fenêtre d’origine n’est pas modifiée', () => {
  const w = fenetre();
  const avant = JSON.stringify(w);
  R.withoutClosedThreads(w);
  assert.equal(JSON.stringify(w), avant);
});

console.log(`${n - echecs}/${n} ok`);
process.exit(echecs ? 1 : 0);
