/*
 * Odea v2 — the user's interface, network-scene.js:
 * the 3D scene of the Network view, as the rest of the app sees it. The scene itself is cut
 * into one module per object (state: network-graph.js, bundle: network-bundle.js, start:
 * network-init.js, rebuild at each read: network-update.js, frame loop: network-loop.js,
 * renderings, textures, labels, links, islands, electrons, tooltips...); this file only names
 * what app.js and network.js read from it. app.js loads it lazily, at the first opening of the
 * view.
 *
 * Nodes and links keep their object from one refresh to the next: their place is not
 * recomputed from zero, the scene does not rebuild. The scene is organized by thread: threads
 * are the anchors; sessions group around the threads where they speak.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

export { graph } from './network-graph.js';
export { loadBundle3d, pauseScene, resumeScene } from './network-bundle.js';
export { updateGraph, noteOverviewMode } from './network-update.js';
export { networkActivity } from './network-electrons.js';
export { closeDialogOneForOne } from './network-one-to-one.js';
