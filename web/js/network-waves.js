/*
 * Agora v2 — the user's interface, network-waves.js:
 * the waves at the foot of the sessions of the Network view (their level), all drawn in a
 * single call: one flat square per session, on which the shader traces 0 to 4 waves. Their
 * drawing (shape, stroke, dashes, fill) comes from the theme, `paletteScene().wave`; what
 * they say, from network-waves-pure.js.
 */

import { paletteScene } from './network.js';
import { WAVES, waveReach } from './network-waves-pure.js';

const VERTEX = `
attribute vec4 place;   // x, y, z of the foot, number of waves
attribute vec2 state;    // strength, undulating (1) or still (0)
uniform float uReach;
varying vec2 vSpot;
varying vec3 vWave;
void main() {
  vSpot = position.xz * uReach;
  vWave = vec3(place.w, state);
  gl_Position = projectionMatrix * viewMatrix * vec4(place.xyz + vec3(vSpot.x, 0.0, vSpot.y), 1.0);
}`;

const FRAGMENT = `
uniform vec3 uColor;
uniform float uTime, uSides, uStroke, uDashes, uShare, uFill, uInk;
varying vec2 vSpot;
varying vec3 vWave;
const float TURN = 6.28318530718;
void main() {
  float dist = length(vSpot);
  float px = max(fwidth(dist), 0.0001);
  float angle = atan(vSpot.y, vSpot.x);
  float r = dist;
  if (uSides > 2.5) {
    float slice = TURN / uSides;
    r = dist * cos(mod(angle, slice) - slice * 0.5) / cos(slice * 0.5);   // corners on the circle
  }
  // never thinner than a pixel, never thick enough to touch the next wave
  float halfw = min(max(uStroke * 0.5, px * 0.6), STEP * 0.3);
  float alpha = 0.0;
  for (int i = 0; i < MAX_WAVES; i++) {
    float k = float(i);
    if (k > vWave.x - 0.5) break;
    float swell = sin(uTime - k * LAG);
    float radius = FIRST + STEP * k + SWAY * swell * vWave.z;
    float line = 1.0 - smoothstep(halfw - px * 0.5, halfw + px * 0.5, abs(r - radius));
    if (uDashes > 0.5) {
      float u = abs(fract(angle / TURN * uDashes + k * 0.5) - 0.5) * 2.0;
      float blur = px * uDashes / (TURN * radius) * 2.0;
      line *= 1.0 - smoothstep(uShare - blur, uShare + blur, u);
    }
    float fill = uFill * step(r, radius) * smoothstep(radius - STEP, radius, r);
    alpha = max(alpha, max(line, fill) * mix(1.0, LOW + (1.0 - LOW) * (0.5 + 0.5 * swell), vWave.z));
  }
  alpha *= vWave.y;
  // The scene blends in linear light: without this, a half-strength line would look almost
  // full on a dark ground and almost gone on a light one.
  alpha = uInk > 0.5 ? 1.0 - pow(1.0 - alpha, 2.2) : pow(alpha, 2.2);
  if (alpha < 0.004) discard;
  gl_FragColor = vec4(uColor, alpha);
  #include <tonemapping_fragment>
  #include <colorspace_fragment>
}`;

const real = (x) => x.toFixed(4);

/**
 * The waves of a scene. At each frame: `begin()`, `add(...)` for each session, `end(t)`.
 */
export function createWaves(THREE, scene) {
  let room = 0, count = 0, version = null;
  let place = null, state = null;   // instance attributes
  const mat = new THREE.ShaderMaterial({
    uniforms: { uColor: { value: new THREE.Color() }, uTime: { value: 0 }, uReach: { value: 1 },
      uSides: { value: 0 }, uStroke: { value: 1 }, uDashes: { value: 0 }, uShare: { value: 1 }, uFill: { value: 0 },
      uInk: { value: 0 } },
    defines: { MAX_WAVES: WAVES.max, FIRST: real(WAVES.first), STEP: real(WAVES.step),
      SWAY: real(WAVES.sway), LAG: real(WAVES.lag), LOW: real(WAVES.low) },
    vertexShader: VERTEX, fragmentShader: FRAGMENT,
    transparent: true, depthWrite: false, side: THREE.DoubleSide,
  });
  const mesh = new THREE.Mesh(new THREE.InstancedBufferGeometry(), mat);
  mesh.frustumCulled = false; mesh.renderOrder = 1; mesh.raycast = () => {};

  // a geometry holds a fixed number of sessions: more of them, a larger geometry
  const grow = (n) => {
    room = Math.max(n, room * 2, 64);
    const attribute = (old, size) => {
      const a = new THREE.InstancedBufferAttribute(new Float32Array(room * size), size);
      a.setUsage(THREE.DynamicDrawUsage);
      if (old) a.array.set(old.array);
      return a;
    };
    place = attribute(place, 4); state = attribute(state, 2);
    const geo = new THREE.InstancedBufferGeometry();
    geo.setAttribute('position', new THREE.BufferAttribute(
      new Float32Array([-1, 0, -1, -1, 0, 1, 1, 0, 1, 1, 0, -1]), 3));
    geo.setIndex([0, 1, 2, 0, 2, 3]);
    geo.setAttribute('place', place);
    geo.setAttribute('state', state);
    mesh.geometry.dispose();
    mesh.geometry = geo;
  };
  const dress = (P) => {
    version = P.version;
    const o = P.wave, u = mat.uniforms;
    u.uColor.value.set(o.color);
    u.uSides.value = o.sides; u.uStroke.value = o.stroke;
    u.uDashes.value = o.dashes; u.uShare.value = o.share; u.uFill.value = o.fill;
    u.uInk.value = P.clair ? 1 : 0;
    u.uReach.value = waveReach(o.stroke) + 1;
  };
  grow(1);
  scene.add(mesh);

  return {
    begin() { count = 0; },
    add(x, z, waves, strength, undulates) {
      if (!waves || strength <= 0) return;
      if (count >= room) grow(count + 1);
      place.array.set([x, WAVES.height, z, waves], count * 4);
      state.array.set([strength, undulates ? 1 : 0], count * 2);
      count += 1;
    },
    end(t) {
      mesh.geometry.instanceCount = count;
      mesh.visible = count > 0;
      if (!count) return;
      const P = paletteScene();
      if (version !== P.version) dress(P);
      mat.uniforms.uTime.value = (t / WAVES.beat) % (Math.PI * 2);
      place.needsUpdate = true; state.needsUpdate = true;
    },
  };
}
