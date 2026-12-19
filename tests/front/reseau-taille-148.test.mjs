// the Network scene follows the size of its area (ResizeObserver on the host), not
// only that of the window — view hidden then shown again after a resize, growing
// column, scrollbar. The WebGL scene is not tested here: source guard.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { sceneSource } from './network-scene-source.mjs';

const src = sceneSource();   // the scene start (network-init.js) and the modules cut out of it

let echecs = 0;
function cas(nom, f) {
  try { f(); } catch (e) { echecs += 1; console.log(`# ÉCHEC : ${nom}\n#   ${e.message.split('\n')[0]}`); }
}

cas("un ResizeObserver observe l'hôte de la scène", () => {
  assert.match(src, /new ResizeObserver\(adjust\)\.observe\(host\)/);
});

cas('la taille n’est pas écrite quand la zone est masquée (0 x 0)', () => {
  assert.match(src, /if \(!w \|\| !hgt\) return;/);
});

cas('le recadrage suit la nouvelle taille, sans reprendre la main de l’utilisateur', () => {
  const i = src.indexOf('const adjust');
  const bloc = src.slice(i, i + 1800);
  assert.match(bloc, /G\.width\(w\)\.height\(hgt\)/);
  assert.match(bloc, /frameView\(false, 150\)/);   // `false`: no force, userMoved respected
});

if (echecs) process.exit(1);
console.log('ok');
