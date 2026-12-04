// the "Îlots" rendering — one islet per machine, repositories as clusters, the band
// of humans, threads in the middle of those who speak in them.
import assert from 'node:assert/strict';

const R = await import(new URL('../../sentinel_agora/v2/static/js/network-pure.js', import.meta.url));

let n = 0, echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.log(`# ÉCHEC : ${nom}\n#   ${e.message.split('\n')[0]}`); }
}

const s = (id, machine, depot) => ({ id, machine, depot, r: 8 });
const ENTREE = {
  sessions: [s('a', 'sentinel', 'agora'), s('b', 'sentinel', 'agora'), s('c', 'sentinel', 'nexus'),
    s('d', 'sentinel', 'assistant'), s('e', 'nomade', 'nomad-control'), s('f', 'alien', 'alien-control')],
  humains: [{ id: 'clara', r: 10 }],
  fils: [{ id: 't1', r: 9, members: ['a', 'b', 'clara'] }, { id: 't2', r: 6, members: ['c', 'e'] },
    { id: 't3', r: 6, members: [] }],
};
const dans = (p, c) => p.x >= c.x0 && p.x <= c.x1 && p.y >= c.y0 && p.y <= c.y1;

cas('un îlot par machine, le plus peuplé d’abord, et la bande des humains', () => {
  const { cadres } = R.layoutIslets(ENTREE, 2);
  assert.deepEqual(cadres.map((c) => [c.type, c.nom, c.n]),
    [['humains', 'Humains', 1], ['machine', 'sentinel', 4], ['machine', 'alien', 1], ['machine', 'nomade', 1]]);
});

cas('chaque session dans l’îlot de sa machine, chaque humain dans sa bande', () => {
  const { positions, cadres } = R.layoutIslets(ENTREE, 2);
  const cadre = (nom) => cadres.find((c) => c.nom === nom);
  for (const x of ENTREE.sessions) assert.ok(dans(positions.get(x.id), cadre(x.machine)), x.id);
  assert.ok(dans(positions.get('clara'), cadre('Humains')));
});

cas('les îlots et la bande ne se recouvrent pas', () => {
  const { cadres } = R.layoutIslets(ENTREE, 2);
  for (let i = 0; i < cadres.length; i++) {
    for (let j = i + 1; j < cadres.length; j++) {
      const a = cadres[i], b = cadres[j];
      assert.ok(a.x1 <= b.x0 || b.x1 <= a.x0 || a.y1 <= b.y0 || b.y1 <= a.y0, `${a.nom} / ${b.nom}`);
    }
  }
});

cas('un fil se pose sans toucher les nœuds, même sans membre', () => {
  const { positions } = R.layoutIslets(ENTREE, 2);
  const tous = [...ENTREE.sessions, ...ENTREE.humains, ...ENTREE.fils];
  for (const f of ENTREE.fils) {
    const p = positions.get(f.id);
    assert.ok(Number.isFinite(p.x) && Number.isFinite(p.y), f.id);
    for (const o of tous) {
      if (o === f) continue;
      const q = positions.get(o.id);
      assert.ok(Math.hypot(p.x - q.x, p.y - q.y) >= f.r + o.r, `${f.id} touche ${o.id}`);
    }
  }
});

cas('déterministe, et sans humain ni session rien ne casse', () => {
  const a = R.layoutIslets(ENTREE, 2), b = R.layoutIslets(ENTREE, 2);
  assert.deepEqual([...a.positions], [...b.positions]);
  const vide = R.layoutIslets({}, 2);
  assert.equal(vide.positions.size, 0);
  assert.deepEqual(vide.cadres, []);
});

console.log(`${n - echecs}/${n} cas verts`);
process.exit(echecs ? 1 : 0);
