// organic growth and anchoring of islands and sessions (network-g5-pure.js).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { G5, layoutG5, columnHeight } from '../../sentinel_agora/v2/static/js/network-g5-pure.js';

function sceneActive() {
  const sessions = [];
  const fils = [];
  // Very active main repository ("nexus", 18 sessions) + 5 other repositories
  for (let i = 0; i < 18; i++) {
    const code = `nx${String(i).padStart(2, '0')}`;
    sessions.push({
      id: `s:nexus#${code}`,
      code,
      repo: 'nexus',
      travaille: i % 3 === 0,
      pct: 10 + (i * 4) % 70,
    });
  }
  const autres = [
    ['tactique', 4],
    ['agora', 2],
    ['source-matrix', 3],
    ['assistant', 1],
    ['media-server', 2],
  ];
  for (const [repo, n] of autres) {
    for (let k = 0; k < n; k++) {
      const code = `${repo.slice(0, 3)}${k}`;
      sessions.push({
        id: `s:${repo}#${code}`,
        code,
        repo,
        travaille: k === 0,
        pct: 25 + k * 15,
      });
    }
  }
  fils.push(
    { id: 't:1', msgs: 20, membres: ['s:nexus#nx00', 's:nexus#nx01', 's:nexus#nx02'], humain: true },
    { id: 't:2', msgs: 12, membres: ['s:nexus#nx03', 's:nexus#nx04'], humain: false },
    { id: 't:3', msgs: 8, membres: ['s:nexus#nx05', 's:nexus#nx06', 's:nexus#nx07'], humain: false },
    { id: 't:4', msgs: 15, membres: ['s:nexus#nx08', 's:tactique#tac0'], humain: false },
    { id: 't:5', msgs: 30, membres: ['s:agora#ago0'], humain: true },
  );
  return { sessions, fils, humains: [{ id: 'h:clara' }] };
}

function ecartMaxXZ(avantMap, apresMap, ids) {
  let max = 0;
  for (const id of ids) {
    const a = avantMap.get(id), b = apresMap.get(id);
    assert.ok(a && b, `absent : ${id}`);
    max = Math.max(max, Math.hypot(a.x - b.x, a.z - b.z));
  }
  return max;
}

test('variations de % de contexte et d’état « travaille » ne déplacent aucune session ni aucune île', () => {
  const D = sceneActive();
  const d0 = layoutG5(D, { format: 16 / 9 });
  assert.ok(d0.memoire, 'disposerG5 expose sa mémoire');

  // Sharp context increases (up to 98 %) and complete flip of travaille
  for (const s of D.sessions) {
    s.pct = Math.min(98, (s.pct || 10) + 45);
    s.travaille = !s.travaille;
  }
  const d1 = layoutG5(D, { format: 16 / 9, memoire: d0.memoire });

  const ids = D.sessions.map((s) => s.id);
  assert.equal(ecartMaxXZ(d0.sessions, d1.sessions, ids), 0, 'aucune colonne ne glisse au sol');
  for (const il0 of d0.iles) {
    const il1 = d1.iles.find((x) => x.repo === il0.repo);
    assert.equal(Math.hypot(il0.x - il1.x, il0.z - il1.z), 0, `île ${il0.repo} immobile`);
    assert.equal(il0.R, il1.R, `rayon de ${il0.repo} stable`);
  }
  // Column heights do follow the new context
  for (const s of D.sessions) {
    assert.equal(d1.sessions.get(s.id).h, columnHeight(s.pct));
  }
});

test('l’arrivée d’une nouvelle session laisse toutes les existantes en place et pousse près de ses sœurs de fil', () => {
  const D = sceneActive();
  const d0 = layoutG5(D, { format: 16 / 9 });
  const existantes = D.sessions.map((s) => s.id);

  // New session in nexus, linked to internal thread t:2 (nx03, nx04)
  const neufId = 's:nexus#nx18';
  D.sessions.push({ id: neufId, code: 'nx18', repo: 'nexus', travaille: true, pct: 8 });
  D.fils.find((f) => f.id === 't:2').membres.push(neufId);

  const d1 = layoutG5(D, { format: 16 / 9, memoire: d0.memoire });

  // If the nexus radius did not hit a neighbor, absolutely 0 movement on the 18 existing sessions!
  const ile0 = d0.iles.find((x) => x.repo === 'nexus');
  const ile1 = d1.iles.find((x) => x.repo === 'nexus');
  for (const id of existantes.filter((k) => k.startsWith('s:nexus#'))) {
    const p0 = d0.sessions.get(id), p1 = d1.sessions.get(id);
    assert.ok(Math.abs((p0.x - ile0.x) - (p1.x - ile1.x)) < 1e-9, `lx fixe pour ${id}`);
    assert.ok(Math.abs((p0.z - ile0.z) - (p1.z - ile1.z)) < 1e-9, `lz fixe pour ${id}`);
  }

  // The new session is indeed on the nexus island, without overlapping any other column, and close to nx03/nx04
  const pn = d1.sessions.get(neufId);
  assert.ok(Math.hypot(pn.x - ile1.x, pn.z - ile1.z) < ile1.R, 'nouvelle session dans le disque de nexus');
  for (const id of existantes.filter((k) => k.startsWith('s:nexus#'))) {
    const p = d1.sessions.get(id);
    assert.ok(Math.hypot(pn.x - p.x, pn.z - p.z) >= G5.rayonColonne * 2 + 12, `pas de collision avec ${id}`);
  }
  const soeurs = ['s:nexus#nx03', 's:nexus#nx04'].map((id) => d1.sessions.get(id));
  const cx = (soeurs[0].x + soeurs[1].x) / 2, cz = (soeurs[0].z + soeurs[1].z) / 2;
  const distSoeurs = Math.hypot(pn.x - cx, pn.z - cz);
  assert.ok(distSoeurs < ile1.R * 0.95, `placée dans le voisinage de ses sœurs (${distSoeurs} < ${ile1.R * 0.95})`);
});

test('lors d’une relève inter-outils (relais), la nouvelle session hérite de la place exacte de l’ancienne', () => {
  const D = sceneActive();
  const d0 = layoutG5(D, { format: 16 / 9 });
  const anciennePos = d0.sessions.get('s:assistant#ass0');

  // ass0 (zcode) gives way to nilub (gemini), which carries relais: ['ass0']
  D.sessions = D.sessions.filter((s) => s.id !== 's:assistant#ass0');
  D.sessions.push({
    id: 's:assistant-gemini#nilub',
    code: 'nilub',
    relais: ['ass0'],
    repo: 'assistant',
    travaille: true,
    pct: 5,
  });

  const d1 = layoutG5(D, { format: 16 / 9, memoire: d0.memoire });
  const nouvellePos = d1.sessions.get('s:assistant-gemini#nilub');
  assert.ok(Math.hypot(nouvellePos.x - anciennePos.x, nouvellePos.z - anciennePos.z) < 1e-9,
    `héritage exact de la place : ${JSON.stringify(nouvellePos)} vs ${JSON.stringify(anciennePos)}`);
});

test('l’ouverture d’un nouveau fil interne ou inter-îles ne déracine ni les sessions ni les îles', () => {
  const D = sceneActive();
  const d0 = layoutG5(D, { format: 16 / 9 });
  const ids = D.sessions.map((s) => s.id);

  // New distant internal thread + new inter-island bridge nexus <-> source-matrix
  D.fils.push(
    { id: 't:neuf-interne', msgs: 3, membres: ['s:nexus#nx01', 's:nexus#nx15'], humain: false },
    { id: 't:neuf-pont', msgs: 4, membres: ['s:nexus#nx12', 's:source-matrix#sou1'], humain: false },
  );

  const d1 = layoutG5(D, { format: 16 / 9, memoire: d0.memoire });
  assert.equal(ecartMaxXZ(d0.sessions, d1.sessions, ids), 0, 'aucune session déplacée par un nouveau fil');
  for (const il0 of d0.iles) {
    const il1 = d1.iles.find((x) => x.repo === il0.repo);
    assert.equal(Math.hypot(il0.x - il1.x, il0.z - il1.z), 0, `île ${il0.repo} non déracinée`);
  }
  assert.equal(d1.fils.get('t:neuf-pont').y, d1.etages.entre, 'le pont flotte à l’étage inter-dépôts');
});

test('un nouveau dépôt s’insère dans la couronne près de son partenaire sans réordonner les îles existantes', () => {
  const D = sceneActive();
  const d0 = layoutG5(D, { format: 16 / 9 });
  const reposAvant = d0.iles.map((il) => il.repo);

  // New repository "forge" linked to "agora"
  D.sessions.push({ id: 's:forge#for0', code: 'for0', repo: 'forge', travaille: true, pct: 15 });
  D.fils.push({ id: 't:pont-forge', msgs: 2, membres: ['s:agora#ago0', 's:forge#for0'], humain: false });

  const d1 = layoutG5(D, { format: 16 / 9, memoire: d0.memoire });
  for (const repo of reposAvant) {
    const a = d0.iles.find((x) => x.repo === repo), b = d1.iles.find((x) => x.repo === repo);
    assert.equal(Math.hypot(a.x - b.x, a.z - b.z), 0, `île existante ${repo} ancrée`);
  }
  // No overlap with the new island
  for (let i = 0; i < d1.iles.length; i++) {
    assert.ok(Math.hypot(d1.iles[i].x, d1.iles[i].z) - d1.iles[i].R >= G5.coeur - 1e-6);
    for (let j = i + 1; j < d1.iles.length; j++) {
      const a = d1.iles[i], b = d1.iles[j];
      assert.ok(Math.hypot(a.x - b.x, a.z - b.z) >= a.R + b.R + G5.ecartIles - 1e-6, `${a.repo} / ${b.repo}`);
    }
  }
});
