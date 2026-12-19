// The source text of the 3D Network scene, split over several modules (lot B5): the
// scene itself plus the modules cut out of it, one per object. Source-reading tests use
// this union so their assertions keep following the code, wherever it lives.
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const JS = fileURLToPath(new URL('../../web/js/', import.meta.url));

export const SCENE_MODULES = [
  'network-scene.js',
  'network-graph.js',
  'network-textures.js',
  'network-metal.js',
  'network-render-kit.js',
  'network-render-holo.js',
  'network-render-plain.js',
  'network-renders.js',
  'network-facts.js',
  'network-curves.js',
  'network-caption.js',
  'network-names.js',
  'network-tips.js',
  'network-one-to-one.js',
  'network-tracking.js',
  'network-sieve.js',
  'network-birth.js',
  'network-sizes.js',
  'network-forces.js',
  'network-links.js',
  'network-electrons.js',
  'network-zone.js',
  'network-envelopes.js',
  'network-beams.js',
  'network-g5-facts.js',
  'network-plates.js',
  'network-perimeter.js',
  'network-islands.js',
  'network-tags.js',
  'network-viz.js',
  'network-follow.js',
  'network-frame.js',
  'network-arrival.js',
  'network-g5.js',
  'network-islets.js',
  'network-pointer.js',
  'network-geometries.js',
  'network-toolbar.js',
  'network-loop.js',
  'network-bundle.js',
  'network-render-switch.js',
  'network-init.js',
  'network-update.js',
  'network-update-engine.js',
  'network-update-nodes.js',
  'network-update-labels.js',
  'network-update-read.js',
  'network-filter-apply.js',
  'network-force-fields.js',
  'network-session-state.js',
];

/** The text of one module of the scene. */
export function moduleSource(name) {
  return readFileSync(JS + name, 'utf8');
}

/** The text of the whole scene: the union of its modules. */
export function sceneSource() {
  return SCENE_MODULES.map(moduleSource).join('\n');
}
