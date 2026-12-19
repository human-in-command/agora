/*
 * Odea v2 — the user's interface, network-geometries.js:
 * the shared three.js geometries of the Network scene (spheres, rings, column shaft, base,
 * orbit, hologram structures, PBR metal rings, collar and cap), built once per scene, and the
 * cumulative line distance of the thread diamond edges (so that a dash does not restart at
 * each corner). Owner of `graph.geo` and `graph.octaEdges`.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { G5 } from './network-g5-pure.js';
import { DA } from './network-style.js';
import { graph } from './network-graph.js';

/** Build the shared geometries from the loaded 3D bundle `V`. */
export function buildGeometries(V) {
  graph.geo = {
    sph: new V.THREE.SphereGeometry(1, 22, 16),
    octa: new V.THREE.OctahedronGeometry(1),
    // The ring of a human: torus at the equator of the sphere, tilted with the group (one
    // torus serves all, scale follows the radius).
    ring: new V.THREE.TorusGeometry(1.55, 0.045, 8, 64),
    // the shaft of a session column, of height 1, top at origin (the y scale gives the
    // height); the ring of a thread the human writes in.
    colonne: new V.THREE.CylinderGeometry(G5.rayonColonne, G5.rayonColonne, 1, 6).translate(0, -0.5, 0),
    anneauFil: new V.THREE.TorusGeometry(1, 0.05, 6, 48),
    // the base of a column, a flat square (its texture draws the ring)
    socle: new V.THREE.PlaneGeometry(G5.rayonColonne * 2 * /** @type {any} */ (DA).socle, G5.rayonColonne * 2 * /** @type {any} */ (DA).socle).rotateX(-Math.PI / 2),
    // The orbit of a listening session (Aura rendering).
    orbite: new V.THREE.TorusGeometry(1, 0.018, 6, 96),
    // Hologram rendering: structure of a session, mesh of a human.
    ico: new V.THREE.IcosahedronGeometry(1, 1),
    wsph: new V.THREE.SphereGeometry(1, 14, 10),
    // Editorial PBR metallic geometries (smooth spheres, beveled rings, column armatures).
    sphMetal: new V.THREE.SphereGeometry(0.85, 32, 24),
    ringMetal: new V.THREE.TorusGeometry(1.48, 0.088, 16, 72),
    meridianMetal: new V.THREE.TorusGeometry(1.2, 0.04, 12, 64),
    colCollar: new V.THREE.TorusGeometry(G5.rayonColonne * 1.28, 0.24, 10, 32).rotateX(-Math.PI / 2),
    colCap: new V.THREE.TorusGeometry(G5.rayonColonne * 1.08, 0.2, 10, 32).rotateX(-Math.PI / 2),
  };
  graph.octaEdges = new V.THREE.EdgesGeometry(graph.geo.octa);
  graph.geo.colonneAretes = new V.THREE.EdgesGeometry(graph.geo.colonne);
  // Dashed edges (closed threads) read the distance traveled in a `lineDistance` attribute
  // that only the Line object can compute; the shared geometry does not have it. It is set
  // here, once for all diamonds, like LineSegments.computeLineDistances: cumulative from one
  // segment to the next, so that a dash does not intersect at each corner. Dash sizes follow
  // each one's scale in breathe.
  {
    const pos = graph.octaEdges.attributes.position;
    const dist = new Float32Array(pos.count);
    const a = new V.THREE.Vector3(), b = new V.THREE.Vector3();
    for (let i = 0; i < pos.count; i += 2) {
      a.fromBufferAttribute(pos, i);
      b.fromBufferAttribute(pos, i + 1);
      dist[i] = i === 0 ? 0 : dist[i - 1];
      dist[i + 1] = dist[i] + a.distanceTo(b);
    }
    graph.octaEdges.setAttribute('lineDistance',
      new V.THREE.BufferAttribute(dist, 1));
  }
}
