/*
 * Odea v2 — participant-picker-launch.js: the configurator of one launch in the
 * participant picker modal (see participant-picker.js). Owns the "Spawn an agent" tab:
 * project then machine choice, arbitration levels (the source of truth of a spawn), the
 * manual tool/model override, role and brief fields.
 * Native ES module, no build tool; wired through the shared context object.
 */

/** @typedef {ReturnType<typeof modelSelectionRoleCards>[number] & { effort?: string, explication?: string }} LevelCard */
import { tp } from './i18n-pure.js';
import { h } from './core.js';
import { lengthWarning } from './composer.js';
import {
  completeDraft, connectedMachines, defaultToolChoice, folderApproval, machineForRepo, machineForTool,
  machineRepos, offeredTools, toolOrder,
} from './machines-pure.js';
import { modelSelectionRoleCards } from './model-selection-pure.js';
import {
  detailOf, renderArbitrationUi, renderDescriptionModel, renderEffortUi, renderNote, renderPlaceUi, renderToolsGrid,
} from './participant-picker-launch-ui.js';

const quickRolesNames = () => [tp('cp.role_reviewer'), tp('cp.role_coder'), 'Architecture', 'UX / UI'];

function buildLaunchControls(ctx, onModelPick) {
  const { draft, created } = ctx;
  const toolsGrid = h('div', { class: 'fp-tools-grid', role: 'listbox', 'aria-label': tp('cp.tools') });
  const zoneEffortPills = h('div', { class: 'fp-effort-col' });
  const roleIn = h('input', {
    type: 'text', class: 'ppl-add-sel fp-role', maxlength: 60,
    placeholder: tp('cp.auto_opt'), 'aria-label': tp('cp.role_aria'),
  });
  const quickRoles = h('div', { class: 'fp-roles-quick' },
    quickRolesNames().map((r) => h('button', {
      type: 'button', class: 'fp-role-chip', text: `+ ${r}`,
      onclick: () => {
        draft.role = r; draft.touche = true; roleIn.value = r;
        ctx.updateSentenceAndFooter(); roleIn.focus();
      },
    })));
  const brief = h('textarea', {
    class: 'ppl-add-sel lc-brief', rows: 2,
    placeholder: created ? tp('cp.brief_aria') : tp('cp.brief_ph'),
    'aria-label': tp('cp.brief'),
  });
  const briefWarning = lengthWarning(brief);
  const bModelSel = ctx.modelPicker(draft, tp('cp.session_model'), onModelPick);
  const qEffort = h('input', {
    type: 'text', class: 'ppl-add-sel cp-effort', maxlength: 40, placeholder: tp('cp.effort_ph'),
    hidden: true, autocomplete: 'off', spellcheck: 'false', 'aria-label': tp('cp.effort_session'),
  });
  const note = h('div', { class: 'fp-note', role: 'note' });
  const addOther = h('button', {
    type: 'button', class: 'fp-batch-btn', text: tp('cp.batch'), title: tp('cp.batch_tip'),
  });
  const modelDescEl = h('div', { class: 'fp-model-desc', hidden: true });
  const arbitrationBlock = h('div', { class: 'fp-arb-block', hidden: true });
  Object.assign(ctx, {
    toolsGrid, zoneEffortPills, roleIn, quickRoles, brief, briefWarning, bModelSel, qEffort,
    note, addOther, modelDescEl, arbitrationBlock,
  });
}

function createLaunchSelection(ctx) {
  const { draft, opts, created } = ctx;

  const draftNeedsApproval = () => {
    const o = ctx.offerOf(draft);
    if (!o) return false;
    return draft.dossier ? folderApproval(draft.dossier.chemin, detailOf(o), draft.dossier)
      : !!(detailOf(o).find((x) => x.name === draft.depot) || {}).to_approve;
  };

  function chooseProject(name) {
    draft.depot = name;
    draft.dossier = null;
    draft.touche = true;
    const prefMach = (ctx.inheritedPlace && ctx.inheritedPlace.machine) || opts.machineInitiale || '';
    const m = machineForRepo(ctx.offers, name, draft.machine, prefMach);
    if (m && m !== draft.machine) draft.machine = m;
    ensureToolValid();
    if (!created && name) ctx.choosePlaceOpen = false;
    ctx.paintAll();
  }

  function chooseMachine(m) {
    if (m === draft.machine) return;
    draft.machine = m;
    draft.touche = true;
    if (draft.depot && !machineRepos(ctx.offers, m).some((d) => d.nom === draft.depot)) draft.depot = '';
    ensureToolValid();
    ctx.paintAll();
  }

  function ensureToolValid() {
    // A chosen arbitration level is the source of truth: it carries its own tool + model,
    // so a project or machine change re-resolves it instead of wiping the selection — but
    // its tool must exist on the fixed machine, else completeDraft would never hold.
    if (draft.niveau) {
      const c = levelCardOf(draft.niveau);
      const onMachine = !!(c && c.disponible && (!draft.machine
        || ctx.offers.some((o) => o.machine === draft.machine && o.tool === c.outil)));
      if (onMachine) {
        if (c.outil !== draft.outil || c.modeleId !== draft.modele
          || (c.effort || '') !== (draft.effort || '')) applyLevelCard(c);
        return;
      }
      draft.niveau = ''; // the level no longer resolves on this machine: default tool back
    }
    const prop = offeredTools({
      outils: ctx.byName.outils, indispos: ctx.unavailableOnes,
      machine: draft.machine, sansLieu: !draft.machine,
    });
    const ord = toolOrder(prop.lancables,
      draft.machine ? ctx.toolsRefs.filter((o) => o.machine === draft.machine) : ctx.toolsRefs);
    const chosen = defaultToolChoice(ord, {
      deprecies: new Set(ord.filter((o) => ctx.deprecatedTool(o))),
      garder: draft.outil,
    }) || '';
    if (chosen !== draft.outil) {
      draft.outil = chosen;
      draft.modele = '';
      draft.modeleCle = null;
      draft.niveau = '';
      draft.effort = '';
      draft.effortCle = null;
    }
  }

  /** @param {string} slug @returns {LevelCard | null} */
  function levelCardOf(slug) {
    if (!slug || !ctx.arbitrationView) return null;
    return modelSelectionRoleCards(ctx.arbitrationView, ctx.offers, draft.machine)
      .find((c) => c.slug === slug) || null;
  }

  function applyLevelCard(c) {
    const repoMachines = draft.depot
      ? ((ctx.byName.depots.find((d) => d.nom === draft.depot) || {}).machines || [])
      : connectedMachines(ctx.offers);
    const m = machineForTool(repoMachines, ctx.byName.outils, c.outil, draft.machine);
    if (m && m !== draft.machine) draft.machine = m;
    draft.outil = c.outil || draft.outil;
    draft.modele = c.modeleId || '';
    draft.modeleCle = null;
    draft.niveau = c.slug || '';
    draft.effort = c.effort || '';
    draft.effortCle = null;
    draft.touche = true;
  }

  function chooseTool(o) {
    if (o === draft.outil) return;
    const repoMachines = draft.depot
      ? ((ctx.byName.depots.find((d) => d.nom === draft.depot) || {}).machines || [])
      : connectedMachines(ctx.offers);
    const m = machineForTool(repoMachines, ctx.byName.outils, o, draft.machine);
    if (m && m !== draft.machine) draft.machine = m;
    draft.outil = o;
    draft.touche = true;
    draft.modele = ''; draft.modeleCle = null; draft.niveau = ''; draft.effort = ''; draft.effortCle = null;
    ctx.paintAll();
  }

  return { draftNeedsApproval, chooseProject, chooseMachine, ensureToolValid, applyLevelCard, chooseTool };
}

function appendDraftLine(ctx) {
  const { draft, roleIn, brief, briefWarning } = ctx;
  if (!completeDraft(draft, ctx.offers)) return;
  ctx.setLine({
    etat: 'nouvelle',
    machine: draft.machine,
    outil: draft.outil,
    depot: draft.depot,
    dossier: draft.dossier,
    role: ctx.draftAutoRole(draft),
    brief: draft.brief,
    modele: draft.modele,
    modeleCle: draft.modeleCle,
    niveau: draft.niveau,
    effort: draft.effort,
    effortCle: draft.effortCle,
  });
  draft.role = ''; draft.brief = ''; draft.touche = false;
  roleIn.value = '';
  brief.value = '';
  if (briefWarning.maj) briefWarning.maj();
  ctx.paintAll();
}

export function createLaunch(ctx) {
  const { draft } = ctx;
  let selection = null;
  const updatePlaceUi = () => renderPlaceUi(ctx, selection.chooseProject);
  const updateToolsGrid = () => renderToolsGrid(ctx);
  const updateDescriptionModel = () => renderDescriptionModel(ctx);
  const updatePlaceholderRole = () => {
    ctx.roleIn.placeholder = tp('cp.auto_role', { auto: ctx.draftAutoRole(draft) });
  };
  const updateNote = () => renderNote(ctx, selection.draftNeedsApproval);
  const updateArbitrationUi = () => renderArbitrationUi(ctx, selection.applyLevelCard);
  const onModelEffortChange = () => {
    updateEffortUi(); updatePlaceholderRole(); updateToolsGrid(); updateArbitrationUi();
  };
  const updateEffortUi = () => renderEffortUi(ctx, onModelEffortChange);

  buildLaunchControls(ctx, () => {
    draft.niveau = ''; draft.touche = true;
    onModelEffortChange();
  });
  selection = createLaunchSelection(ctx);

  function updateSteps() {
    if (ctx.updateFirstFold) ctx.updateFirstFold();
    selection.ensureToolValid();
    updatePlaceUi();
    updateArbitrationUi();
    updateToolsGrid();
    ctx.bModelSel.maj();
    updateEffortUi();
    updateDescriptionModel();
    updatePlaceholderRole();
    updateNote();
    ctx.addOther.disabled = !completeDraft(draft, ctx.offers);
  }

  ctx.addOther.addEventListener('click', () => appendDraftLine(ctx));

  return {
    chooseProject: selection.chooseProject,
    chooseMachine: selection.chooseMachine,
    ensureToolValid: selection.ensureToolValid,
    chooseTool: selection.chooseTool,
    updatePlaceUi,
    updateToolsGrid,
    updateEffortUi,
    updateDescriptionModel,
    updatePlaceholderRole,
    updateNote,
    updateArbitrationUi,
    updateSteps,
  };
}
