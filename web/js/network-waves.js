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
attribute vec3 state;   // strength, undulating (1) or still (0), place in its beat
uniform float uReach;
varying vec2 vSpot;
varying vec4 vWave;
void main() {
  vSpot = position.xz * uReach;
  vWave = vec4(place.w, state);
  gl_Position = projectionMatrix * viewMatrix * vec4(place.xyz + vec3(vSpot.x, 0.0, vSpot.y), 1.0);
}`;

const FRAGMENT = `
uniform vec3 uColor;
uniform float uTime, uSides, uStroke, uDashes, uShare, uFill, uInk;
varying vec2 vSpot;
varying vec4 vWave;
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
  float stride = SPEED * BEAT;   // from one crest to the next
  float crest = FOOT + stride * fract(uTime + vWave.w);
  float alpha = 0.0, shine = 0.0;
  for (int i = 0; i < MAX_WAVES; i++) {
    float k = float(i);
    if (k > vWave.x - 0.5) break;
    float radius = FIRST + STEP * k;
    float past = crest - radius;
    float swell = vWave.z * (past < 0.0
      ? max(smoothstep(-RISE, 0.0, past), exp(-(past + stride) / FALL)) : exp(-past / FALL));
    radius += PUSH * swell;
    // never thinner than a pixel, never thick enough to touch the next wave
    float halfw = min(max(uStroke * 0.5 * (1.0 + SWELL * swell), px * (0.6 + 0.4 * swell)), STEP * 0.3);
    float line = 1.0 - smoothstep(halfw - px * 0.5, halfw + px * 0.5, abs(r - radius));
    if (uDashes > 0.5) {
      float u = abs(fract(angle / TURN * uDashes + k * 0.5) - 0.5) * 2.0;
      float blur = px * uDashes / (TURN * radius) * 2.0;
      line *= 1.0 - smoothstep(uShare - blur, uShare + blur, u);
    }
    float fill = uFill * step(r, radius) * smoothstep(radius - STEP, radius, r);
    float lit = max(line, fill) * mix(1.0, LOW + (1.0 - LOW) * swell, vWave.z);
    if (lit > alpha) { alpha = lit; shine = line * swell; }
  }
  // the light the crest leaves on the ground, from the foot to the last wave
  float last = FIRST + STEP * (vWave.x - 1.0);
  float behind = crest - r;
  alpha = max(alpha, vWave.z * GLOW * max(exp(-(behind + stride) / TRAIL),
    smoothstep(-px, px, behind) * exp(-max(behind, 0.0) / TRAIL))
    * smoothstep(FOOT, FIRST, r) * (1.0 - smoothstep(last, last + STEP * 0.5, r)));
  alpha *= vWave.y;
  // The scene blends in linear light: without this, a half-strength line would look almost
  // full on a dark ground and almost gone on a light one.
  alpha = uInk > 0.5 ? 1.0 - pow(1.0 - alpha, 2.2) : pow(alpha, 2.2);
  if (alpha < 0.004) discard;
  // on a dark ground the crest goes past white: the bloom makes it glow
  gl_FragColor = vec4(uColor * (uInk > 0.5 ? 1.0 : 1.0 + shine), alpha);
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
      LOW: real(WAVES.low), BEAT: real(WAVES.beat), FOOT: real(WAVES.foot), SPEED: real(WAVES.speed),
      RISE: real(WAVES.rise), FALL: real(WAVES.fall), PUSH: real(WAVES.push), SWELL: real(WAVES.swell),
      GLOW: real(WAVES.glow), TRAIL: real(WAVES.trail) },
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
    place = attribute(place, 4); state = attribute(state, 3);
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
    add(x, z, waves, strength, undulates, phase) {
      if (!waves || strength <= 0) return;
      if (count >= room) grow(count + 1);
      place.array.set([x, WAVES.height, z, waves], count * 4);
      state.array.set([strength, undulates ? 1 : 0, phase], count * 3);
      count += 1;
    },
    end(t) {
      mesh.geometry.instanceCount = count;
      mesh.visible = count > 0;
      if (!count) return;
      const P = paletteScene();
      if (version !== P.version) dress(P);
      mat.uniforms.uTime.value = (t / WAVES.beat) % 1;
      place.needsUpdate = true; state.needsUpdate = true;
    },
  };
}
