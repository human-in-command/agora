// @ts-check
// Network view, G5 layout: pure logic, neither DOM nor three: tested alone
// (tests/front/reseau-g5-197.test.mjs).
//
// The G5 mockup (docs/maquettes/reseau-3d-v5*, mockups branch, the one the human chose)
// carried into the scene:
// - each repository is an island on the ground, with a radius large enough for its sessions;
//   islands form a crown around the human, without ever overlapping nor hiding another's
//   foot, and two repositories sharing a thread are neighbors (`islandOrder`);
// - a session is a column on its island: its height says its context used; within the
//   island, sessions are arranged left to right according to their threads, so that lines do
//   not cross (`arrangeIsland`), threads towards the human and other islands included, then
//   place swaps that remove on-screen crossings (`refineIslands`);
// - discussion threads float above the columns, on three floors (`threadFloor`): on top those
//   the human takes part in, in the middle those across repositories, at the bottom those of
//   a single repository (the more participants a thread has, the higher); a thread of a
//   single repository above its sessions, a thread of several repositories between their
//   sessions;
// - the human is in the center, at the guests' level, above the floor of their threads: the
//   view turns around them;
// - a graduated ruler on the left says what height measures.
// The layout is computed, not simulated: the same data give the same places, from one load
// to the next.
//
// Frame: ground in x, z; y upward; the camera looks from +z.
//
// The seven modules below keep this file as their single name: every symbol moved
// to the module that owns its concern, none rewritten; this file only re-exports
// them, and the private helpers two modules share are exported where they live.

export {
  G5,
  NO_REPOSITORY,
  clearOf,
  cmp,
  columnHead,
  columnHeight,
  coversName,
  extentOf,
  floorHeights,
  footprint,
  hidesHuman,
  islandHeight,
  islandOrder,
  nameHalf,
  namesTouch,
  plateWidth,
  straddle,
  threadFloor,
  unitOf
} from './network-g5-measures-pure.js';

export {
  angularDiff,
  circularMeanAngle,
  normalizeAngle,
  resolveCompassSlots
} from './network-g5-angles-pure.js';

export {
  layoutB2Perimeter,
  lentByTeam,
  lentPlaces,
  lentPlan,
  lentTeamOf,
  normKey
} from './network-g5-perimeter-pure.js';

export {
  packFacing,
  growSequence,
  crossingsOf,
  FACING_VARIANTS
} from './network-g5-facing-pure.js';

export {
  countCrossings,
  screenLines
} from './network-g5-crossings-pure.js';

export {
  arrange,
  arrangeIsland,
  arrangeSessionsOrganic,
  insertOrganicIsland,
  islandAir,
  organicIslandRadius,
  ownThreads,
  packCrown,
  refineIslands,
  seenRank,
  separateIslandCollisions,
  setGuests,
  setOwnThreads
} from './network-g5-islands-pure.js';

export {
  GLIDE,
  applyGlide,
  makeRoomForBite,
  membership,
  placesOf,
  planGlide,
  regroup,
  shrinkIsland,
  tightenRing
} from './network-g5-glide-pure.js';

export {
  layoutG5Once
} from './network-g5-layout-pure.js';

export {
  layoutG5
} from './network-g5-choose-pure.js';

export {
  insideEllipse,
  vaultPoint,
  withSomeoneElse
} from './network-g5-vault-pure.js';
