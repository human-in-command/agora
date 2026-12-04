// the fog of the Network view clears when the camera backs away — zooming out to see
// everything no longer veils the scene.
import assert from 'node:assert/strict';

const R = await import(new URL('../../sentinel_agora/v2/static/js/network-pure.js', import.meta.url));

let n = 0, echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.log(`# ÉCHEC : ${nom}\n#   ${e.message.split('\n')[0]}`); }
}

// The FogExp2 veil on an object at `d` from the camera.
const voile = (densite, d) => 1 - Math.exp(-((densite * d) ** 2));
const BASE = 0.0011;

cas('en deçà du recul habituel, la brume ne change pas', () => {
  assert.equal(R.fogDensity(BASE, 200), BASE);
  assert.equal(R.fogDensity(BASE, R.FOG_DISTANCE_REF), BASE);
});

cas('dézoomé, le centre de la scène garde le voile du recul habituel', () => {
  const habituel = voile(BASE, R.FOG_DISTANCE_REF);
  for (const recul of [700, 1500, 4000]) {
    const v = voile(R.fogDensity(BASE, recul), recul);
    assert.ok(Math.abs(v - habituel) < 1e-9, `recul ${recul} : voile ${v.toFixed(3)} au lieu de ${habituel.toFixed(3)}`);
  }
  // What the user saw: at fixed density, 93 % veil at 1,500.
  assert.ok(voile(BASE, 1500) > 0.9);
});

cas('la profondeur reste lisible : plus loin, plus voilé', () => {
  const d = R.fogDensity(BASE, 1500);
  assert.ok(voile(d, 2000) > voile(d, 1500));
});

cas('sans brume, aucune densité', () => {
  assert.equal(R.fogDensity(0, 1500), 0);
  assert.equal(R.fogDensity(undefined, 1500), 0);
});

console.log(`${n - echecs}/${n} cas verts`);
process.exit(echecs ? 1 : 0);
