/*
 * Odea v2 — the user's interface, network-beams.js:
 * the plasma beams of the Network view: the animated lines drawn between a session and its
 * thread while it works. Owner of the beam objects (`graph.faisceaux`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { REDUCED, colorTemp, paletteScene } from './network.js';
import { graph } from './network-graph.js';
import { linkShown } from './network-sieve.js';
import { linkTemp } from './network-links.js';
import { mix } from './network-render-kit.js';
import { rendered } from './network-renders.js';

// -- plasma beams ------------------------------------
//
// The user wanted links to be less "links" and more "flow": a shimmering, moving, sober
// plasma beam. Around the line (the soft core, drawn by the library), 1 to 3 thin filaments
// wind in a helix, with offset phase, and undulate slowly; the envelope vanishes at both
// ends (the beam is born from the session and tightens on the thread). Thread heat sets
// everything: number of filaments (1 cold, 2 warm, 3 hot), amplitude, number of turns, speed
// and intensity; cold, only a nearly still thread remains. Electrons travel along the axis,
// within the beam. Cost: a 28-point Line per filament, recomputed on CPU at each frame (~60
// lines x 3 x 28 vertices, negligible); no geometry redone. Simple mode: the same filaments,
// frozen (t = 0).
const BEAM = { points: 28, ampMin: 0.35, ampMax: 3.2, toursMin: 1.2, toursMax: 3.2,
  vitMin: 0.00025, vitMax: 0.0016 };

export function updateBeams(t) {
  const V = graph.V, scene = graph.G.scene(), P = paletteScene();
  if (!graph.faisceaux) graph.faisceaux = new Map();
  const seenOnes = new Set();
  const frozen = rendered().simple || REDUCED;
  const tt = frozen ? 0 : t;
  const A = new V.THREE.Vector3(), B = new V.THREE.Vector3(), d = new V.THREE.Vector3();
  const u = new V.THREE.Vector3(), w = new V.THREE.Vector3(), top = new V.THREE.Vector3(0, 1, 0);
  for (const [key, l] of graph.links) {
    const s0 = l.source, s1 = l.target;
    if (l.membre || !s0 || !s1 || !Number.isFinite(s0.x) || !Number.isFinite(s1.x)) continue;
    seenOnes.add(key);
    const T = linkTemp(l);
    const count = T < 0.2 ? 1 : T < 0.55 ? 2 : 3;
    let f = graph.faisceaux.get(key);
    if (!f || f.version !== P.version || f.lignes.length !== count) {
      if (f) for (const ln of f.lignes) { scene.remove(ln); ln.geometry.dispose(); ln.material.dispose(); }
      const col = new V.THREE.Color(colorTemp(Math.min(1, T + 0.12))).lerp(new V.THREE.Color(P.vif), P.additif ? 0.12 : 0);
      f = { version: P.version, lignes: [], T };
      for (let j = 0; j < count; j++) {
        const geo = new V.THREE.BufferGeometry();
        geo.setAttribute('position', new V.THREE.BufferAttribute(new Float32Array(BEAM.points * 3), 3));
        const ln = new V.THREE.Line(geo, new V.THREE.LineBasicMaterial({ color: col, transparent: true,
          depthWrite: false, blending: mix(V) }));
        ln.frustumCulled = false; ln.raycast = () => {}; ln.renderOrder = 1;
        scene.add(ln);
        f.lignes.push(ln);
      }
      graph.faisceaux.set(key, f);
    } else if (f.T !== T) {
      // heat changes without changing the number of filaments (replay, or a cooling thread):
      // the color follows.
      f.T = T;
      const col = new V.THREE.Color(colorTemp(Math.min(1, T + 0.12))).lerp(new V.THREE.Color(P.vif), P.additif ? 0.12 : 0);
      for (const ln of f.lignes) ln.material.color.copy(col);
    }
    A.set(s0.x, s0.y, s0.z); B.set(s1.x, s1.y, s1.z);
    d.subVectors(B, A);
    const len = d.length() || 1;
    d.divideScalar(len);
    u.crossVectors(d, Math.abs(d.y) > 0.9 ? w.set(1, 0, 0) : top).normalize();
    w.crossVectors(d, u).normalize();
    const amp = (BEAM.ampMin + (BEAM.ampMax - BEAM.ampMin) * T) * Math.min(1, len / 60);
    const turns = BEAM.toursMin + (BEAM.toursMax - BEAM.toursMin) * T;
    const vit = BEAM.vitMin + (BEAM.vitMax - BEAM.vitMin) * T;
    const linked = !l.__absent && (!graph.hlNode || (graph.hlLinks && graph.hlLinks.has(l)));
    const breathes = frozen ? 1 : 0.8 + 0.2 * Math.sin(tt / 900 + key.length);
    const op = (P.additif ? 0.16 + 0.62 * T : 0.22 + 0.6 * T) * breathes * linkShown(l) * (linked ? 1 : 0.08);
    f.lignes.forEach((ln, j) => {
      const pos = ln.geometry.attributes.position;
      const phase = (j * Math.PI * 2) / f.lignes.length;
      const wavy = 1 + 0.28 * Math.sin(tt / 1300 + j * 1.7 + key.length);
      for (let i = 0; i < BEAM.points; i++) {
        const p = i / (BEAM.points - 1);
        const env = Math.pow(Math.sin(Math.PI * p), 0.8) * amp * wavy;
        const a = phase + Math.PI * 2 * turns * p - tt * vit;
        const cx = Math.cos(a) * env, cy = Math.sin(a) * env;
        pos.setXYZ(i, A.x + d.x * len * p + u.x * cx + w.x * cy,
          A.y + d.y * len * p + u.y * cx + w.y * cy,
          A.z + d.z * len * p + u.z * cx + w.z * cy);
      }
      pos.needsUpdate = true;
      ln.material.opacity = op * (j ? 0.75 : 1);
      ln.visible = op > 0.005;
    });
  }
  for (const [key, f] of graph.faisceaux) {
    if (seenOnes.has(key)) continue;
    for (const ln of f.lignes) { scene.remove(ln); ln.geometry.dispose(); ln.material.dispose(); }
    graph.faisceaux.delete(key);
  }
}

/**
 * The beams disappear ("Plain" rendering): the library line stays alone, thin and straight.
 */
export function clearBeams() {
  if (!graph.faisceaux || !graph.faisceaux.size) return;
  const scene = graph.G.scene();
  for (const f of graph.faisceaux.values()) {
    for (const ln of f.lignes) { scene.remove(ln); ln.geometry.dispose(); ln.material.dispose(); }
  }
  graph.faisceaux.clear();
}
