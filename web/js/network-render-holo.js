/*
 * Odea v2 — the user's interface, network-render-holo.js:
 * the hologram rendering of the Network scene ("Advanced" mode, base of "Simple" and
 * "Islands"): wireframe sessions, double-structure thread crystals, meshed humans.
 * Stateless: a rendering is a table of drawing functions over `graph`.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { HALO_K, colorsHuman, openGuest, paletteScene } from './network.js';
import { accountOf, toolOf } from './network-pure.js';
import { backgroundTexture, gradientRing, icon, iconTexture, ringTexture, stripTexture } from './network-textures.js';
import { editorialGoldMat } from './network-metal.js';
import { graph } from './network-graph.js';
import { mat, sessionEnded } from './network-render-kit.js';
import { sessionBands } from './network-bands.js';
import { tp } from './i18n-pure.js';

// C, hologram: structures, not masses. Session as a wireframe icosahedron around a small
// core, a scanning ring running over it when listening; unreachable: grey structure, no
// core. Thread: double-structure crystal (the inside spins the other way). Human: meshed
// sphere and ring. Mist, no ground plane.
export const HOLO = {
  get nom() { return tp('net.rend_adv'); },
  scene(G, V) {
    const P = paletteScene();
    G.scene().background = backgroundTexture(V);
    G.scene().fog = P.brume ? new V.THREE.FogExp2(P.fond, P.brume) : null;
    if (G.scene().fog) G.scene().fog.base = P.brume;  // density at the usual distance
    return { bloom: P.lueur, decor: [] };
  },
  // mockup M1: a session is the icon of its tool, full, in the color of its repository; a
  // ring in the color of its account; its two name bands (`network-bands.js`): the
  // machine as a plinth below, the subscription as a lintel above. Sprites
  // (always facing); the invisible sphere `sph` remains the hover target and gives the
  // scale, as before.
  agent(n, r, col) {
    const V = graph.V;
    const s = n.sess || {};
    const grp = new V.THREE.Group();
    const sph = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: col, opacity: 0, depthWrite: false }));
    sph.userData.col = col;
    const halo = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: col, opacity: 0, depthWrite: false }));
    halo.visible = false;
    const sprite = (tex, color) => {
      const o = new V.THREE.Sprite(new V.THREE.SpriteMaterial({ map: tex, color: color, transparent: true,
        depthWrite: false }));
      o.raycast = () => {};   // hover targets the sphere
      return o;
    };
    const toolSprite = sprite(iconTexture(toolOf(s.agent_type)), col);
    const account = accountOf(s.agent_type, s.model || (s.metrics && s.metrics.model));
    const ring = sprite(ringTexture(false), paletteScene().comptes[account] || paletteScene().comptes.autre);
    ring.userData.compte = account;
    const [plinth, lintel] = sessionBands(s, s.agent_type, paletteScene(), stripTexture, sprite);
    sph.scale.setScalar(r);
    grp.add(halo, sph, ring, toolSprite, plinth, ...(lintel ? [lintel] : []));
    return { grp, sph, halo, extras: [{ obj: toolSprite, k: 2.3 }, { obj: ring, k: 3.1 }, { obj: plinth, k: 1.05 },
      ...(lintel ? [{ obj: lintel, k: 1.15 }] : [])] };
  },
  // the human is light: warm white core (deep ink on pearl), light mesh, ring in a violet ->
  // cyan gradient.
  humain(n, r) {
    const V = graph.V;
    const P = paletteScene();
    const Hc = colorsHuman(n);
    const grp = new V.THREE.Group();
    if (P.editorial) {
      const closedGuest = !!(n.invite && !openGuest(n));
      const sph = new V.THREE.Mesh(graph.geo.sphMetal, editorialGoldMat(V, { opacity: closedGuest ? 0.45 : 1, depthWrite: true }));
      const ring = new V.THREE.Mesh(graph.geo.ringMetal, editorialGoldMat(V, { opacity: closedGuest ? 0.35 : 0.96, depthWrite: true }));
      ring.rotation.x = Math.PI / 2.6;
      const halo = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: Hc.de, opacity: 0.05, depthWrite: false }));
      const meridian = new V.THREE.Mesh(graph.geo.meridianMetal, editorialGoldMat(V, { opacity: closedGuest ? 0.25 : 0.85, depthWrite: true }));
      meridian.rotation.set(Math.PI / 5, Math.PI / 3, 0);
      meridian.raycast = () => {};
      sph.scale.setScalar(r); ring.scale.setScalar(r); halo.scale.setScalar(r * HALO_K);
      grp.add(halo, sph, ring, meridian);
      return { grp, sph, ring, halo, pbr: true, extras: [{ obj: meridian, k: 1 }] };
    }
    const sph = new V.THREE.Mesh(graph.geo.wsph, mat(V, { color: Hc.maille, wireframe: true }));
    const ring = new V.THREE.Mesh(gradientRing(V, Hc), mat(V, {
      color: '#ffffff', vertexColors: true, opacity: 0.95, side: V.THREE.DoubleSide }));
    ring.rotation.x = Math.PI / 2.6;
    const halo = new V.THREE.Mesh(graph.geo.sph, mat(V, {
      color: Hc.de, opacity: 0.05, depthWrite: false }));
    const core = new V.THREE.Mesh(graph.geo.sph, mat(V, { color: Hc.coeur }));
    sph.scale.setScalar(r); ring.scale.setScalar(r); halo.scale.setScalar(r * HALO_K);
    grp.add(halo, sph, ring, core);
    return { grp, sph, ring, halo, extras: [{ obj: core, k: 0.35 }] };
  },
  fil() {
    const V = graph.V;
    const grp = new V.THREE.Group();
    const faces = new V.THREE.Mesh(graph.geo.octa, mat(V, { depthWrite: false }));
    const edges = new V.THREE.LineSegments(graph.octaEdges,
      new V.THREE.LineBasicMaterial({ transparent: true }));
    const heart = new V.THREE.LineSegments(graph.octaEdges,
      new V.THREE.LineBasicMaterial({ transparent: true, opacity: 0.6 }));
    grp.add(faces, edges, heart);
    return { grp, faces, edges, extras: [{ obj: heart, k: 0.5 }] };
  },
  // three readable states, one shape each: listening: core and scanning ring; busy: core
  // alone (working, will read at end of turn);
  // Working (activity "travaille"), the ring becomes a spinning arc; listening or busy, full
  // icon; unreachable or ended, greyed and dimmed.
  peindreSession(v, state) {
    const [icon, ring, plinth] = (v.extras || []).map((e) => e.obj);
    const lintel = ((v.extras || []).find((e) => e.obj.userData.band === 'lintel') || {}).obj;
    v.sph.material.opacity = 0;
    v.halo.visible = false;
    if (!icon) return;
    const working = !!v.travaille, job = !working && !!v.jobDeFond;
    if (v.dim) {
      icon.material.opacity = 0.08; ring.material.opacity = 0.04; plinth.material.opacity = 0.06;
      if (lintel) lintel.material.opacity = 0.06;
      return;
    }
    const off = state === 'injoignable', ended = sessionEnded(v);
    const hib = state === 'hibernated';   // repo hue stays, calm dotted ring, never dead grey
    const painted = `${state}|${ended}|${working}|${job}|${hib}|${v.sph.userData.col}`;
    if (v.etatPeint !== painted) {
      v.etatPeint = painted;
      icon.material.color.set(off && !hib ? (ended ? paletteScene().sessionEteinte : paletteScene().repos) : v.sph.userData.col);
      const tex = ringTexture(working || (job || hib ? 'points' : false));
      if (ring.material.map !== tex) { ring.material.map = tex; ring.material.needsUpdate = true; }
      if (!working) ring.material.rotation = 0;
    }
    icon.material.opacity = hib ? 0.72 : ended ? 0.45 : off ? 0.85 : 1;
    ring.material.opacity = hib ? 0.55 : ended ? 0.22 : off ? 0.5 : working ? 1 : job ? 0.85 : 0.6;
    plinth.material.opacity = hib ? 0.75 : ended ? 0.45 : off ? 0.8 : 0.9;
    if (lintel) lintel.material.opacity = plinth.material.opacity;
  },
  peindreHumain(v) {
    v.sph.material.opacity = v.dim ? 0.08 : 0.55;
    v.halo.visible = false;
    v.ring.material.opacity = v.dim ? 0.06 : 0.95;
    const core = v.extras && v.extras[0] && v.extras[0].obj;
    if (core) core.visible = !v.dim;
  },
  anime(v, type, t, dt) {
    if (type === 'agent') {
      // the account arc spins while the session works.
      const ring = v.extras && v.extras[1] && v.extras[1].obj;
      if (ring && v.travaille && !v.dim) ring.material.rotation -= dt * 0.0035;
    } else if (type === 'humain') {
      v.sph.rotation.y += dt * 0.0002;
      v.ring.rotation.z += dt * 0.0004;
    } else if (type === 'fil') {
      const heart = v.extras && v.extras[0] && v.extras[0].obj;
      if (heart) {
        heart.rotation.y -= dt * 0.0006;
        heart.rotation.x += dt * 0.0002;
        heart.material.color.set(v.coeurCol || v.edges.material.color);
        heart.material.opacity = v.dim ? 0.08 : v.etat === 'actif'
          ? 0.45 + 0.35 * (0.5 + 0.5 * Math.sin(t / 480)) : 0.35;
      }
      if (!v.dim) { v.faces.material.opacity = v.opF * 0.4; v.faces.visible = v.opF > 0; }
    }
  },
};
