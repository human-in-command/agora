// @ts-check
/*
 * Odea v2 — machines-pure.js: the eleven modules of the "Machines" screen, kept under one
 * name for their importers. Every symbol moved to the module that owns its concern, none
 * rewritten; this file only re-exports them. The dependency goes one way, bottom to top:
 * accounts, repos, effort, tools, session-marks, withdraw, then models, sheet and
 * participants, then model-variants and spawn-context.
 */
export {
  accountAutoPickToggle,
  accountMarkToggles,
  accountManualOnlyToggle,
  accountQuotaScopes,
  accountSuspendToggle,
  isLocalAccount,
  machineReadFailed,
  machineState,
  quotaUnmeasured,
  reliability,
  shownAccounts,
  subscriptionsSubtitle
} from './machines-accounts-pure.js';

export {
  approvalBody,
  approvalRequested,
  folderApproval,
  missingRefusal,
  repoGroups,
  repoSlot,
  rootOption,
  toApproveNote,
  trustedRoots,
  underRoot
} from './machines-repos-pure.js';

export {
  EFFORT_SHAPE,
  EFFORT_MAX,
  bodyEffort,
  effortField
} from './machines-effort-pure.js';

export {
  defaultToolChoice,
  deprecatedMark,
  mergeToolOrder,
  toolLabel,
  toolOrder,
  toolQuota,
  toolsInOrder
} from './machines-tools-pure.js';

export {
  gaugeLevel,
  sessionInitials
} from './machines-session-marks-pure.js';

export {
  WITHDRAW_REASON_MAX,
  mergeCandidates,
  mergeSummary,
  reasonCounter,
  refusalLabel,
  removedMachines,
  withdrawalCause,
  withdrawalSummary
} from './machines-withdraw-pure.js';

export {
  MODEL_LABEL_MAX,
  agoraModel,
  chosenModelLabel,
  creationModel,
  currentIndex,
  initialModel,
  launchFields,
  launchSelectionFields,
  listText,
  modelCatalog,
  pickerKey,
  sentModel
} from './machines-models-pure.js';

export {
  machineIsLively,
  machinesSheet
} from './machines-sheet-pure.js';

export {
  agentName,
  connectedMachines,
  filterCards,
  foldCard,
  footerText,
  initialMachine,
  inviteCards,
  launchSentence,
  machineForTool,
  machineRepos,
  noSessionFold,
  offeredTools,
  repoIndex
} from './machines-participants-pure.js';

export {
  RE_EFFORT_LABEL,
  extractModelEffort,
  modelDescriptionSummary,
  regroupModelsByBase
} from './machines-model-variants-pure.js';

export {
  autoLaunchRole,
  completeDraft,
  includeAutoDraft,
  machineForRepo,
  orderedRepos,
  sortThreadsByRepo,
  splitSessionsByRepo,
  threadContext
} from './machines-spawn-context-pure.js';
