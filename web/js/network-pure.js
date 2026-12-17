// @ts-check
/*
 * Odea v2 — network-pure.js: the eighteen modules of the Network view, kept under one
 * name for their importers. Every symbol moved to the module that owns its concern, none
 * rewritten; this file only re-exports them. The dependency goes one way, bottom to top:
 * scene-state, arrival, electrons, strip, liveliness, long-periods, labels, framing,
 * identity, islets, curve, tree, link-style, then resumption, activity, ended, heat and
 * texts.
 */
export {
  createSceneLoop,
  createSwipe,
  decide,
  rebuildState
} from './network-scene-state-pure.js';

export {
  ARRIVAL,
  arrivalBrake,
  arrivalPlan,
  newIds,
  outOfFrame
} from './network-arrival-pure.js';

export {
  ELECTRONS,
  IMPACT_LEAD_MS,
  LIGHT,
  advance,
  createDeliveries,
  createIgnition,
  createQueue,
  electronLook,
  humanDeliveries,
  humanParticipations,
  recordDeliveries,
  recordDeliveryImpact,
  recordMessages,
  schedule,
  workingSynced
} from './network-electrons-pure.js';

export {
  MAX_SILENCE_MS,
  REREAD_BUSY_RETRY_MS,
  REREAD_MIN_GAP_MS,
  RESUME_S,
  createReading,
  createReread,
  createWaiter,
  mustReread,
  prepareReading,
  recordReading,
  rereadDecision,
  retain,
  startBase,
  takeBack
} from './network-resumption-pure.js';

export {
  HISTORY_MAX_MIN,
  HISTORY_STEP_MAX,
  MIN_MS,
  RECENT_BUCKET_MIN,
  RECENT_SLICES,
  barLevel,
  cutBound,
  cutOfPoint,
  heatAt,
  histogram,
  historyStep,
  moment,
  parisDay,
  queryTokens,
  readingStep,
  replayByStroke,
  replayTau,
  sinceRecent,
  sinceWindow,
  sliceStart,
  tokensBySlice,
  tokensTitle,
  volumeUpTo
} from './network-strip-pure.js';

export {
  LIVELINESS,
  liveliness,
  livelinessState,
  recency,
  recencyAt,
  strokeTint,
  threadDressing,
  tierAge
} from './network-liveliness-pure.js';

export {
  AGGREGATION,
  REPOS_SEPARATION,
  longPeriod,
  relativeSize,
  separateRepos,
  separationOn,
  shrinkWindow,
  sizeScale
} from './network-long-periods-pure.js';

export {
  armedWakeup,
  labelRankG5,
  permanentTags,
  visibleRepoName
} from './network-labels-pure.js';

export {
  drawnText,
  openClosedText,
  timelineSeries
} from './network-texts-pure.js';

export {
  FOG_DISTANCE_REF,
  FRAMING,
  fogDensity,
  framingBox,
  framingCorrection,
  zoneMargins
} from './network-framing-pure.js';

export {
  accountOf,
  machineOf,
  toolOf
} from './network-identity-pure.js';

export {
  ISLETS,
  layoutIslets
} from './network-islets-pure.js';

export {
  DAY_CURVE,
  TOKENS_CURVE,
  curvePath,
  lastActivity,
  sessionFactsText,
  tokenSeries
} from './network-curve-pure.js';

export {
  TREE,
  sceneHierarchy,
  treeLink,
  treeMass,
  treeStrength
} from './network-tree-pure.js';

export {
  dashedIndex,
  g5LinkOpacity,
  g5LinkWidth,
  threadLineKind
} from './network-link-style-pure.js';

export {
  actorOrder,
  actorSeries,
  axisMarkers,
  classifyThreads,
  heatLevel,
  initials,
  lastSlice,
  live,
  mainThread,
  pulsePath,
  shortAge
} from './network-activity-pure.js';

export {
  drawnHumanThreadCount,
  drawnHumanThreads,
  drawnSessionThreadCount,
  drawnThreadSessions,
  listedSessions,
  replaySlice,
  withoutClosedThreads,
  withoutTerminated
} from './network-ended-pure.js';

export {
  FINE_HEAT_MIN,
  liveHeat,
  parisDayStart
} from './network-heat-pure.js';
