// Pure unit tests for the Editorial PBR metallic foundation in network-scene.js.
// Verifies CSS variable hooks, Editorial-only scoping, PMREM/MeshStandardMaterial
// usage, and GPU resource disposal on palette switch and teardown.
//
// COMMAND (from the repository root):
//   node --test tests/front/reseau-pbr-editorial.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
// the PBR foundation lives in network-metal.js; the scene calls it
const SCENE = readFileSync(STATIC + 'js/network-scene.js', 'utf8')
  + readFileSync(STATIC + 'js/network-metal.js', 'utf8');

test('Editorial PBR exposes all 5 CSS variable hooks with safe defaults', () => {
  for (const cssVar of [
    '--scene-metal-or',
    '--scene-metal-argent',
    '--scene-metal-env',
    '--scene-metal-or-rugosite',
    '--scene-metal-argent-rugosite',
  ]) {
    assert.ok(SCENE.includes(cssVar), `missing CSS variable hook: ${cssVar}`);
  }
  assert.match(SCENE, /goldDark:\s*0xe6c373/i);
  assert.match(SCENE, /goldLight:\s*0xb88f3b/i);
  assert.match(SCENE, /silverDark:\s*0xb6c0ce/i);
  assert.match(SCENE, /silverLight:\s*0x8a929e/i);
  assert.match(SCENE, /envDark:\s*1\.35/);
  assert.match(SCENE, /envLight:\s*1\.0/);
  assert.match(SCENE, /goldRoughness:\s*0\.22/);
  assert.match(SCENE, /silverRoughness:\s*0\.26/);
});

test('Editorial PBR builds procedural PMREM environment map and MeshStandardMaterial factories', () => {
  assert.match(SCENE, /new V\.THREE\.PMREMGenerator\(/);
  assert.match(SCENE, /fromEquirectangular\(/);
  assert.match(SCENE, /EquirectangularReflectionMapping/);
  assert.match(SCENE, /new V\.THREE\.MeshStandardMaterial\(/);
  assert.match(SCENE, /new V\.THREE\.DirectionalLight\(/);
  assert.match(SCENE, /new V\.THREE\.HemisphereLight\(/);
  assert.match(SCENE, /metalness:\s*0\.92/);
  assert.match(SCENE, /metalness:\s*0\.88/);
});

test('Editorial PBR is strictly gated on paletteScene().editorial and disposes cleanly when leaving Editorial', () => {
  assert.match(SCENE, /function syncEditorialPbr\([\s\S]*?if \(!P\.editorial\)\s*\{\s*disposeEditorialPbr\(G\);\s*return;\s*\}/);
  assert.match(SCENE, /scene\.environment = null;/);
  assert.match(SCENE, /pbr\.envRT\.dispose\(\)/);
  assert.match(SCENE, /beforeunload[\s\S]{0,60}disposeEditorialPbr/);
  assert.match(SCENE, /syncEditorialPbr\(G, V\);/);
});
