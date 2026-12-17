/*
 * Odea v2 — network-badge.js:
 * the two marks set in the corners of a session's icon of the Network view: the machine
 * pill at the bottom right, the provider badge at the top right — the subscription or the
 * machine behind the session, decided by `provider-badge-pure.js` from what the server
 * already sends. The badge is null when the tool says its provider.
 *
 * Native ES module, no build tool; leaf module imported by `network-scene.js`.
 */

import { badgeOf, badgeTint } from './provider-badge-pure.js';
import { drawBadge, drawMachine } from './network-style.js';
import { machineOf } from './network-pure.js';

/**
 * The marks of a session: `[pill, badge]`, both painted by `texture` (a cached canvas
 * painter of the scene) and turned into sprites by `sprite`; the badge is null when the
 * tool says its provider. The pill keeps the bottom corner, the badge takes the top one,
 * and follows the pill when the session dims or ends (`network-scene.js`).
 */
export function sessionMarks(s, tool, P, texture, sprite) {
  const letter = (machineOf(s.agent_handle)[0] || '?').toUpperCase();
  const pill = sprite(texture(`m:${letter}:${P.version}`,
    (g, m) => drawMachine(g, m, letter, P.fond, P.vif)), '#ffffff');
  pill.center.set(-0.35, 1.35);   // bottom right of the icon
  const badge = badgeOf(s.provider, s.model || (s.metrics && s.metrics.model), tool);
  const mark = badge
    ? sprite(texture(`badge:${badge.letter}:${badge.tint}:${P.version}`,
      (g, m) => drawBadge(g, m, badge.letter, badgeTint(P, badge.tint), P.fond)), '#ffffff') : null;
  if (mark) {
    mark.center.set(-0.35, -0.35);   // top right of the icon, over its edge like the pill
    mark.userData.badge = true;
    mark.renderOrder = 5;   // above the head and its sign: a badge stays readable
  }
  return [pill, mark];
}
