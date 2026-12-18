// Human teammate presence (online / recent / offline) and golden human-to-thread links in the
// 3D Network view: i18n parity, formatting, thread links and compass orientation.
//
// COMMAND (from the repository root):
//   node --test tests/front/human-presence-teammate.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
import { sceneSource } from './network-scene-source.mjs';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../web/js/${f}`, import.meta.url));
const I = await import(js('i18n-pure.js'));
const P = await import(js('human-presence-pure.js'));
const G = await import(js('network-g5-pure.js'));
const S = await import(js('share-pure.js'));

test('presence i18n keys exist in French and English', () => {
  for (const k of ['hp.online', 'hp.recent', 'hp.offline', 'hp.never']) {
    assert.ok(I.DICT.fr[k], `fr ${k}`);
    assert.ok(I.DICT.en[k], `en ${k}`);
  }
  assert.equal(I.translate('fr', 'hp.online'), 'En ligne');
  assert.equal(I.translate('en', 'hp.online'), 'Online');
  assert.equal(I.translate('fr', 'hp.offline'), 'Hors ligne');
  assert.equal(I.translate('en', 'hp.offline'), 'Offline');
});

test('humanPresenceLine formats online / recent / offline / never in both languages', () => {
  I.setAppLanguage('en');
  assert.equal(P.humanPresenceLine(null), null);
  assert.deepEqual(P.humanPresenceLine({ state: 'online', since_s: 5, online: true }), { etat: 'online', texte: 'Online' });
  assert.equal(P.humanPresenceLine({ state: 'recent', since_s: 720 }).texte, 'Seen 12 min ago');
  assert.equal(P.humanPresenceLine({ state: 'recent', since_s: 7300 }).texte, 'Seen 2 h ago');
  assert.equal(P.humanPresenceLine({ state: 'offline', last_seen_at: '2026-12-01T00:00:00Z' }).texte, 'Offline');
  assert.equal(P.humanPresenceLine({ state: 'offline', last_seen_at: null }).texte, 'Never seen');
  I.setAppLanguage('fr');
  assert.equal(P.humanPresenceLine({ state: 'online' }).texte, 'En ligne');
  assert.equal(P.humanPresenceLine({ state: 'recent', since_s: 720 }).texte, 'Vu il y a 12 min');
  assert.equal(P.humanPresenceLine({ state: 'offline', last_seen_at: 'x' }).texte, 'Hors ligne');
});

test('halo is gold-pulsing only while online', () => {
  assert.equal(P.presenceHaloOpacity(null, 1), 0);
  assert.equal(P.presenceHaloOpacity({ state: 'recent' }, 1), 0);
  assert.ok(P.presenceHaloOpacity({ state: 'online', online: true }, 1) > 0.09);
});

test('share model carries member presence to the teammate', () => {
  const m = S.collectB2SharingModel({
    sharing: { active: true },
    teams: [{ id: 1, name: 'T', is_default: false, members: [
      { user_id: 2, display_name: 'Peer Two', has_machine: false, presence: { state: 'online', since_s: 3 } },
    ] }],
  }, [], []);
  assert.equal(m.peers[0].userId, 2);
  assert.equal(m.peers[0].presence.state, 'online');
});

test('humanThreadIdsByUser links a teammate to every thread they joined, without agents', () => {
  const map = P.humanThreadIdsByUser([
    { id: 10, human_participants: [{ user_id: 2 }, { user_id: 3 }] },
    { id: 11, human_participants: [{ user_id: 2 }] },
    { id: 12, human_participants: [] },
  ]);
  assert.deepEqual([...map.get(2)].sort(), [10, 11]);
  assert.deepEqual([...map.get(3)], [10]);
});

test('a human-only teammate is oriented next to their shared thread', () => {
  const angularDistance = (a, b) => Math.abs(Math.atan2(Math.sin(a - b), Math.cos(a - b)));
  const d = G.layoutG5({
    sessions: [
      { id: 's:r1', repo: 'repo-east', travaille: true, pct: 50, isMine: true },
      { id: 's:r2', repo: 'repo-west', travaille: true, pct: 40, isMine: true },
    ],
    fils: [
      { id: 't:1', msgs: 10, membres: ['s:r1'], humain: false, shared: true, teamId: 10 },
      { id: 't:2', msgs: 8, membres: ['s:r2'], humain: true, shared: true, teamId: 20 },
    ],
    humains: [
      { id: 'h:me', invite: false, teammate: false },
      { id: 'h:peer-2', invite: false, teammate: true, peerName: 'Peer Two', fils: ['t:2'] },
    ],
    sharing: { teams: [
      { id: 10, name: 'A', peers: [] },
      { id: 20, name: 'B', peers: [{ handle: 'peer-2', name: 'Peer Two', hasMachine: false }] },
    ], standalonePeers: [], organization: { name: 'Org' } },
  });
  const il = d.iles.find((i) => i.repo === 'repo-west');
  const sat = d.b2.satellites.find((s) => s.name === 'Peer Two');
  assert.ok(angularDistance(sat.angle, Math.atan2(il.z, il.x)) < 0.45);
});

test('network scene wires golden thread links, compass feed and presence', () => {
  const src = sceneSource();
  assert.match(src, /humanThreadIdsByUser\(threadList\)/);
  assert.match(src, /teamThreadIds: peerThreadIds/);
  assert.match(src, /existing\.teamThreadIds =/);
  assert.match(src, /presenceHaloOpacity\(v\.n\.presence/);
  assert.match(src, /humanPresenceLine\(n\.presence\)/);
  const part = readFileSync(js('participants.js'), 'utf8');
  assert.match(part, /humanPresenceLine\(p\.presence\)/);
});

test('main human, teammates and external guests share the exact same elevation', () => {
  const base = {
    sessions: [{ id: 's:r1', repo: 'repo-east', travaille: true, pct: 50, isMine: true }],
    fils: [{ id: 't:1', msgs: 10, membres: ['s:r1'], humain: true, shared: true, teamId: 10 }],
  };
  const humains = [
    { id: 'h:me', invite: false, teammate: false },
    { id: 'h:peer-2', invite: false, teammate: true, peerName: 'Peer Two', fils: ['t:1'] },
    { id: 'h:guest', invite: true, teammate: false, fils: ['t:1'] },
    { id: 'h:free', invite: true, teammate: false, fils: [] },
  ];
  const sharing = { teams: [{ id: 10, name: 'A', peers: [{ handle: 'peer-2', name: 'Peer Two', hasMachine: false }] }],
    standalonePeers: [], organization: { name: 'Org' } };
  for (const entry of [{ ...base, humains, sharing }, { ...base, humains }]) {
    const d = G.layoutG5(entry);
    const me = d.humains.get('h:me');
    for (const id of ['h:peer-2', 'h:guest', 'h:free']) {
      const p = d.humains.get(id);
      if (p) assert.equal(p.y, me.y, `${id} elevation`);
    }
    assert.equal(d.humains.get('h:guest').y, G.G5.hautHumain);
  }
});
