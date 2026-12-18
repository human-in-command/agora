/*
 * Odea v2 — participant-picker-launch.js: the configurator of one launch in the
 * participant picker modal (see participant-picker.js). Owns the "Spawn an agent" tab:
 * project then machine choice, arbitration levels (the source of truth of a spawn), the
 * manual tool/model override, role and brief fields, and the folder browser.
 * Native ES module, no build tool; wired through the shared context object.
 */

import { tp } from './i18n-pure.js';
import { api, appendAll, clear, h } from './core.js';
import { lengthWarning } from './composer.js';
import { chosenModelLabel, completeDraft, connectedMachines, defaultToolChoice, effortField, extractModelEffort,
  folderApproval, initialModel, isFirstThread, machineForRepo, machineForTool, machineRepos, modelCatalog, modelDescriptionSummary, offeredTools,
  orderedRepos, regroupModelsByBase, toApproveNote, toolOrder, toolQuota } from './machines-pure.js';
import { formatLaunchAddress, offerModelSubscription } from './agent-address-pure.js';
import { compactLaunchAccountSummary, launchAccountChip, modelSelectionRoleCards, modelSelectionRoleName } from './model-selection-pure.js';
import { fold } from './participant-picker-models.js';

const detailOf = (o) => (o.repository_details && o.repository_details.length ? o.repository_details
  : (o.repositories || []).map((item) => (item && typeof item === 'object'
    ? { path: null, source: null, to_approve: false, ...item } : { name: item, path: null, source: null, to_approve: false })));

const quickRolesNames = () => [tp('cp.role_reviewer'), tp('cp.role_coder'), 'Architecture', 'UX / UI'];

export function createLaunch(ctx) {
  const {
    draft, opts, created, barPlace, reposQ, reposPills, machZone, projectsBlock,
  } = ctx;

  // -- "Spawn an agent" tab
  // ------------------------------------------------------------------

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
  const bModelSel = ctx.modelPicker(draft, tp('cp.session_model'), () => {
    draft.niveau = ''; draft.touche = true;
    updateEffortUi(); updatePlaceholderRole(); updateToolsGrid(); updateArbitrationUi();
  });
  const qEffort = h('input', {
    type: 'text', class: 'ppl-add-sel cp-effort', maxlength: 40, placeholder: tp('cp.effort_ph'),
    hidden: true, autocomplete: 'off', spellcheck: 'false', 'aria-label': tp('cp.effort_session'),
  });
  const note = h('div', { class: 'fp-note', role: 'note' });
  const addOther = h('button', {
    type: 'button', class: 'fp-batch-btn', text: tp('cp.batch'), title: tp('cp.batch_tip'),
  });
  Object.assign(ctx, {
    toolsGrid, zoneEffortPills, roleIn, quickRoles, brief, briefWarning, bModelSel, qEffort, note, addOther,
  });

  const aApproveDraft = () => {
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
    if (m && m !== draft.machine) {
      draft.machine = m;
    }
    ensureToolValid();
    if (!created && name) ctx.choosePlaceOpen = false;
    ctx.paintAll();
  }

  function chooseMachine(m) {
    if (m === draft.machine) return;
    draft.machine = m;
    draft.touche = true;
    if (draft.depot && !machineRepos(ctx.offers, m).some((d) => d.nom === draft.depot)) {
      draft.depot = '';
    }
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

  function levelCardOf(slug) {
    if (!slug || !ctx.arbitrationView) return null;
    return modelSelectionRoleCards(ctx.arbitrationView, ctx.offers, draft.machine)
      .find((c) => c.slug === slug) || null;
  }

  /** Applies an arbitration level card onto the draft: machine, tool, model and effort. */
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

  function updatePlaceUi() {
    const aPlace = !!(draft.depot || draft.dossier);
    const isInherited = !!(ctx.inheritedPlace && ctx.inheritedPlace.depot && !draft.dossier
      && draft.depot === ctx.inheritedPlace.depot && draft.machine === ctx.inheritedPlace.machine);
    clear(barPlace);
    if (aPlace && !ctx.choosePlaceOpen) {
      barPlace.hidden = false;
      barPlace.classList.toggle('inherited', isInherited);
      const placeLib = draft.dossier ? draft.dossier.chemin : draft.depot;
      appendAll(barPlace, [
        h('span', { class: isInherited ? 'fp-place-inherited' : 'fp-place-k', text: isInherited ? tp('cp.thread_project') : tp('cp.chosen_project') }),
        h('span', { class: 'fp-place-badge', text: placeLib }),
        draft.machine ? h('span', { class: 'muted', text: tp('cp.on_machine') }) : null,
        draft.machine ? h('span', { class: 'fp-place-badge', text: draft.machine }) : null,
        h('button', {
          type: 'button', class: 'fp-place-change', text: tp('cp.change_project'),
          onclick: () => { ctx.choosePlaceOpen = true; updatePlaceUi(); },
        }),
      ]);
      projectsBlock.hidden = true;
      return;
    }

    barPlace.hidden = true;
    projectsBlock.hidden = false;
    clear(reposPills);
    const recentOnes = ctx.knownRecentsRepos();
    const all = orderedRepos(ctx.offers, recentOnes);
    const q = fold(ctx.repoQ).trim();
    const filters = all.filter((d) => !q || fold(d.nom).includes(q) || fold(d.chemin).includes(q));
    reposQ.hidden = all.length <= 8 && !q;

    if (!all.length) {
      reposPills.appendChild(h('span', { class: 'fp-empty', text: tp('cp.no_repo') }));
    } else {
      for (const d of filters) {
        const on = !draft.dossier && draft.depot === d.nom;
        reposPills.appendChild(h('button', {
          type: 'button', role: 'option', 'aria-selected': on ? 'true' : 'false',
          class: 'fp-pill' + (on ? ' on' : ''),
          disabled: !!d.manquant,
          title: d.manquant ? tp('cp.missing_on_disk', { chemin: d.chemin || d.nom }) : [d.chemin,
            tp('cp.machines_of', { liste: d.machines.join(', ') }), d.a_approuver ? tp('cp.approve_at_launch') : null].filter(Boolean).join('\n'),
          onclick: () => chooseProject(on && created ? '' : d.nom),
        }, h('span', { text: d.nom + (on ? ' ✓' : '') })));
      }
      reposPills.appendChild(h('button', {
        type: 'button', role: 'option', 'aria-selected': draft.dossier ? 'true' : 'false',
        class: 'fp-pill autre' + (draft.dossier ? ' on' : ''),
        disabled: !draft.machine && !connectedMachines(ctx.offers).length,
        title: draft.dossier ? draft.dossier.chemin : tp('cp.browse'),
        onclick: () => openNav(),
      }, h('span', { text: draft.dossier ? tp('cp.folder_path', { chemin: draft.dossier.chemin }) : tp('cp.other_folder') })));
    }

    clear(machZone);
    const chosen = draft.depot ? ctx.byName.depots.find((x) => x.nom === draft.depot) : null;
    const machines = chosen ? chosen.machines : connectedMachines(ctx.offers);
    if (machines.length === 1) {
      machZone.append(h('span', { text: tp('cp.machine') }), h('span', { class: 'fp-place-badge', text: machines[0] }));
    } else if (machines.length > 1) {
      machZone.append(
        h('span', { text: tp('cp.machine') }),
        ...machines.map((m) => h('button', {
          type: 'button', class: 'fp-mach' + (m === draft.machine ? ' on' : ''),
          text: m, onclick: () => chooseMachine(m),
        })),
      );
    }
    if (aPlace && !created) {
      machZone.appendChild(h('button', {
        type: 'button', class: 'fp-place-change', text: tp('cp.fold'),
        onclick: () => { ctx.choosePlaceOpen = false; updatePlaceUi(); },
      }));
    }
  }

  function updateToolsGrid() {
    clear(toolsGrid);
    const noPlace = !draft.machine;
    const prop = offeredTools({ outils: ctx.byName.outils, indispos: ctx.unavailableOnes, machine: draft.machine, sansLieu: noPlace });
    const refs = noPlace ? ctx.toolsRefs : ctx.toolsRefs.filter((o) => o.machine === draft.machine);
    const aActives = prop.lancables.length > 0;
    const toolsCards = aActives
      ? toolOrder(prop.lancables, refs)
      : toolOrder([...prop.lancables, ...prop.indispos.map((x) => x.tool)], refs);
    if (!toolsCards.length) {
      toolsGrid.appendChild(h('div', { class: 'fp-empty', text: tp('cp.no_tool') }));
      return;
    }
    const defautPrefix = tp('machines.tool_default_named', { nom: '' });
    const stripDefault = (txt) => (txt && txt.startsWith(defautPrefix) ? txt.slice(defautPrefix.length) : txt);
    for (const o of toolsCards) {
      const off = prop.indispos.find((x) => x.tool === o);
      const on = o === draft.outil && !off;
      const offer = ctx.offers.find((x) => x.tool === o && (!draft.machine || x.machine === draft.machine)) || {};
      const cat = modelCatalog(offer.models || []);
      const effModel = on && draft.modele ? draft.modele : initialModel(offer);
      // The honest label: the resolved model, never the obsolete "tool default" wording.
      const baseModTxt = stripDefault(chosenModelLabel(cat, on && draft.modele ? draft.modele : initialModel(offer), offer.agora_model));
      const subTxt = (offer.accounts || []).length > 1 ? offerModelSubscription(offer, effModel) : '';
      const modTxt = subTxt ? `${subTxt} · ${baseModTxt}` : baseModTxt;
      const q = toolQuota(ctx.quotasAccounts, o, draft.machine);
      toolsGrid.appendChild(h('button', {
        type: 'button', role: 'option', 'aria-selected': on ? 'true' : 'false',
        class: 'fp-tool-card' + (on ? ' on' : ''),
        disabled: !!off,
        title: off ? off.reason : o,
        onclick: () => chooseTool(o),
      },
      h('span', { class: 'fp-tool-top' },
        h('span', { text: ctx.toolLib(o) }),
        on ? h('span', { class: 'fp-tool-pt', 'aria-hidden': 'true', text: '●' }) : null),
      h('span', { class: 'fp-tool-mod', text: off ? tp('cp.does_not_launch') : modTxt }),
      q ? h('span', { class: `fp-tool-quota ${q.niveau}`, text: q.texte })
        : off ? h('span', { class: 'fp-tool-quota unavailable', text: off.reason }) : null));
    }
    if (aActives && prop.indispos.length) {
      const names = toolOrder(prop.indispos.map((x) => x.tool), refs).map(ctx.toolLib).join(' · ');
      const causes = prop.indispos.map((x) => `${ctx.toolLib(x.tool)} : ${x.reason}`).join('\n');
      toolsGrid.appendChild(h('div', {
        class: 'fp-tools-excluded', title: causes,
        text: tp('cp.excluded', { noms: names }),
      }));
    }
    if (ctx.manualValue) {
      // The folded summary says the active manual choice — nothing when a level drives it.
      ctx.manualValue.textContent = !draft.niveau && draft.outil
        ? `${ctx.toolLib(draft.outil)}${draft.modele ? ` · ${draft.modele}` : ''}` : '';
    }
  }

  function updateEffortUi() {
    clear(zoneEffortPills);
    const o = ctx.offerOf(draft);
    const key = `${draft.machine}|${draft.outil}`;
    const c = effortField(o);
    if (draft.effortCle !== key) {
      draft.effortCle = key;
      draft.effort = c ? c.defaut : '';
    }

    // 1. Case of models with a built-in effort suffix (e.g. Gemini 4 Carbon Low/Medium/High)
    const cat = modelCatalog((o && o.models) || []);
    const effectiveId = draft.modele || ((cat.find((m) => m.default) || {}).id) || '';
    const dec = extractModelEffort(effectiveId);
    if (dec) {
      const grp = regroupModelsByBase(cat, o && o.agora_model).find((g) => g.base === dec.base);
      if (grp && grp.efforts.length >= 2) {
        qEffort.hidden = true;
        draft.effort = '';
        zoneEffortPills.hidden = false;
        zoneEffortPills.append(
          h('span', { class: 'fp-mini-lbl', text: tp('cp.effort') }),
          h('div', { class: 'fp-effort-seg', role: 'group', 'aria-label': tp('cp.effort_level') },
            grp.efforts.map((ef) => h('button', {
              type: 'button',
              class: 'fp-effort-btn' + (ef.id === effectiveId ? ' on' : ''),
              'aria-pressed': ef.id === effectiveId ? 'true' : 'false',
              text: ef.niveau,
              onclick: () => {
                draft.modele = ef.id; draft.niveau = ''; draft.touche = true; bModelSel.maj();
                updateEffortUi(); updatePlaceholderRole(); updateToolsGrid(); updateArbitrationUi();
              },
            }))),
        );
        return;
      }
    }

    // 2. Case of a separate list of efforts (e.g. claude-code: low, medium, high, xhigh,
    //    max)
    if (!c) {
      draft.effort = '';
      qEffort.hidden = true;
      zoneEffortPills.hidden = true;
      return;
    }
    zoneEffortPills.hidden = false;
    if (c.genre === 'liste') {
      qEffort.hidden = true;
      if (draft.effort && !c.options.includes(draft.effort)) draft.effort = '';
      zoneEffortPills.append(
        h('span', { class: 'fp-mini-lbl', text: tp('cp.effort') }),
        h('div', { class: 'fp-effort-seg', role: 'group', 'aria-label': tp('cp.effort_level') },
          [{ id: '', txt: tp('cp.default') }, ...c.options.map((n) => ({ id: n, txt: n }))].map((opt) => h('button', {
            type: 'button',
            class: 'fp-effort-btn' + (draft.effort === opt.id ? ' on' : ''),
            'aria-pressed': draft.effort === opt.id ? 'true' : 'false',
            text: opt.txt,
            onclick: () => { draft.effort = opt.id; draft.niveau = ''; draft.touche = true; updateEffortUi(); updateArbitrationUi(); },
          }))),
      );
    } else {
      qEffort.hidden = false;
      qEffort.value = draft.effort;
      zoneEffortPills.append(h('span', { class: 'fp-mini-lbl', text: tp('cp.effort') }), qEffort);
    }
  }

  const modelDescEl = h('div', { class: 'fp-model-desc', hidden: true });
  ctx.modelDescEl = modelDescEl;

  function updateDescriptionModel() {
    clear(modelDescEl);
    const o = ctx.offerOf(draft);
    const r = o ? modelDescriptionSummary(draft.modele, o.models, o.agora_model, o.model_descriptions) : null;
    if (!r) { modelDescEl.hidden = true; return; }
    modelDescEl.hidden = false;
    modelDescEl.append(...r.badges.map((b) => h('span', { class: 'fp-mod-tag', text: b })),
      h('span', { class: 'fp-mod-txt', text: r.description }));
  }

  function updatePlaceholderRole() {
    const auto = ctx.draftAutoRole(draft);
    roleIn.placeholder = tp('cp.auto_role', { auto });
  }

  function updateNote() {
    clear(note);
    const blocked = !draft.outil && (ctx.unavailableOnes || [])
      .find((x) => x.noModel && (!draft.machine || x.machine === draft.machine));
    if (blocked) { note.textContent = blocked.reason; return; }
    if (!draft.depot && !draft.dossier) {
      note.textContent = created
        ? tp('cp.click_project')
        : tp('cp.pick_project');
      return;
    }
    const o = ctx.offerOf(draft);
    if (!o) { note.textContent = tp('cp.machine_no_tool'); return; }
    const d = draft.dossier || detailOf(o).find((x) => x.name === draft.depot);
    const placePath = d && (draft.dossier ? d.chemin : d.path);
    const or = placePath ? ` (${placePath})` : '';
    const quad = formatLaunchAddress(o, draft.modele || initialModel(o), { includeMachine: false });
    note.textContent = [tp('cp.will_run', { machine: o.machine, ou: or, role: ctx.draftAutoRole(draft) }), quad].filter(Boolean).join(' — ');
    if (d && aApproveDraft()) note.appendChild(h('div', { class: 'cp-note-repo', text: toApproveNote() }));
  }

  const arbitrationBlock = h('div', { class: 'fp-arb-block', hidden: true });
  ctx.arbitrationBlock = arbitrationBlock;

  function updateArbitrationUi() {
    clear(arbitrationBlock);
    const hasLevels = ctx.arbitrationView && ctx.arbitrationView.levels && Object.keys(ctx.arbitrationView.levels).length > 0;
    // Progressive disclosure: with levels, the manual tool/model picker folds under its
    // summary (closed once, then left to the user); without levels it stands wide open.
    if (ctx.manualOverride) {
      ctx.manualOverride.classList.toggle('no-levels', !hasLevels);
      if (!hasLevels) ctx.manualOverride.open = true;
      else if (!ctx.manualFolded) { ctx.manualOverride.open = false; ctx.manualFolded = true; }
    }
    const arbAccounts = compactLaunchAccountSummary(ctx.arbitrationView);
    if (!hasLevels && !arbAccounts.length) {
      arbitrationBlock.hidden = true;
      return;
    }
    arbitrationBlock.hidden = false;
    const cards = modelSelectionRoleCards(ctx.arbitrationView, ctx.offers, draft.machine);
    const rolesGrid = h('div', { class: 'fp-arb-roles', role: 'group', 'aria-label': tp('cp.recommended_level') });
    for (const c of cards) {
      if (!c.entree) continue;
      const isActive = c.disponible && (draft.niveau
        ? draft.niveau === c.slug
        : (c.outil === draft.outil
          && (!c.modeleId || draft.modele === c.modeleId)
          && (!c.effort || draft.effort === c.effort)));
      const under = !c.cible.model
        ? tp('cp.level_unavailable')
        : c.sature && c.entree.fallback
          ? tp('cp.saturated_fallback', { role: modelSelectionRoleName(c.entree.fallback) })
          : `${c.modeleId || c.cible.model}${c.cible.filling == null ? '' : ` · ${Math.round(c.cible.filling)}\u00a0%`}${c.sature ? tp('cp.saturated_suffix') : ''}`;
      rolesGrid.appendChild(h('button', {
        type: 'button',
        class: 'fp-arb-role' + (isActive ? ' on' : '') + (c.sature ? ' sature' : ''),
        disabled: !c.disponible,
        title: [`${c.libelle} (${c.aide})`, c.explication].filter(Boolean).join('\n'),
        onclick: () => {
          if (!c.disponible) return;
          applyLevelCard(c);
          ctx.paintAll();
        },
      },
      h('span', { class: 'fp-arb-role-t' },
        h('span', { text: c.libelle }),
        c.defaut ? h('span', { class: 'fp-arb-def', text: tp('cp.default') }) : null),
      h('span', { class: 'fp-arb-role-m', text: under })));
    }
    const accountsLine = arbAccounts.length ? h('div', { class: 'fp-arb-accounts' },
      ...arbAccounts.map((cp) => {
        const chip = launchAccountChip(cp);
        return h('span', {
          class: 'fp-arb-cp' + (cp.sature ? ' sature' : '') + (cp.manuel_seulement ? ' fallback' : ''),
          title: chip.titre,
        },
        `${chip.nom} ${chip.detail ? '· ' : ''}`,
        h('b', { text: chip.valeur }),
        chip.remise ? ` ↻\u00a0${chip.remise}` : null);
      })) : null;
    appendAll(arbitrationBlock, [
      h('div', { class: 'fp-field-head' },
        h('b', { text: tp('cp.arbitrage') }),
        h('span', { class: 'fp-field-opt', text: tp('cp.arbitrage_hint') })),
      rolesGrid,
      accountsLine,
    ]);
  }

  function updateFirstFold() {
    // First thread (#1039): only project + question stand out; levels, manual
    // tool/model and role fold behind the toggle. Any other creation: full form.
    const first = created && isFirstThread(ctx.hasThread);
    const folded = first && ctx.firstFolded !== false;
    if (ctx.launchPanel) ctx.launchPanel.classList.toggle('fp-first-thread', folded);
    if (ctx.firstFoldBtn) {
      ctx.firstFoldBtn.hidden = !first;
      ctx.firstFoldBtn.textContent = tp(folded ? 'cp.more_options' : 'cp.fewer_options');
      ctx.firstFoldBtn.setAttribute('aria-expanded', String(!folded));
    }
  }

  function updateSteps() {
    updateFirstFold();
    ensureToolValid();
    updatePlaceUi();
    updateArbitrationUi();
    updateToolsGrid();
    bModelSel.maj();
    updateEffortUi();
    updateDescriptionModel();
    updatePlaceholderRole();
    updateNote();
    addOther.disabled = !completeDraft(draft, ctx.offers);
  }

  addOther.addEventListener('click', () => {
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
  });

  // -- folder browser ("other folder…")
  // ------------------------------------------------------

  const pathNav = h('span', { class: 'lc-nav-path' });
  const listNav = h('div', { class: 'lc-nav-list', role: 'list' });
  const statusNav = h('span', { class: 'ppl-err', role: 'status' });
  const topNav = h('button', { class: 'btn small', type: 'button', text: tp('cp.up') });
  const rereadNav = h('button', {
    class: 'link', type: 'button', text: tp('cp.reread'), title: tp('cp.reread_tip'),
  });
  const chooseNav = h('button', { class: 'btn primary small', type: 'button', text: tp('cp.pick_folder'), disabled: true });
  const closeNav = h('button', { class: 'btn small', type: 'button', text: tp('cp.close') });
  const nav = h('div', { class: 'lc-nav fp-nav', hidden: true },
    h('div', { class: 'lc-nav-head' }, topNav, pathNav),
    listNav,
    h('div', { class: 'ppl-add-act' }, rereadNav, h('span', { class: 'pt-fill' }), closeNav, chooseNav),
    statusNav);
  ctx.nav = nav;
  let navView = null;

  function openNav() {
    if (!draft.machine) draft.machine = machineForRepo(ctx.offers, '');
    ensureToolValid();
    nav.hidden = false;
    navigateFolder(navView && navView.path && draft.dossier ? navView.path : null);
  }

  async function navigateFolder(filePath, reread) {
    const o = ctx.offerOf(draft);
    if (!o) return;
    if (!filePath && (o.roots || []).length === 1) filePath = o.roots[0];
    statusNav.textContent = '';
    clear(listNav).appendChild(h('div', { class: 'lc-nav-empty', text: tp('cp.reading_machine') }));
    chooseNav.disabled = true;
    try {
      navView = await api('POST', '/api/v3/ui/machines/browse', {
        machine: o.machine, tool: o.tool, path: filePath || null, reread: !!reread,
      });
    } catch (e) {
      clear(listNav);
      if (e.status !== 401) statusNav.textContent = (e.body && e.body.why) || tp('cp.no_answer');
      return;
    }
    if (reread) await ctx.rereadOffers(true);
    pathNav.textContent = navView.path || tp('cp.roots_list', { racines: (navView.roots || []).join(', ') });
    pathNav.title = pathNav.textContent;
    topNav.disabled = !navView.path || (!navView.parent && (o.roots || []).length < 2);
    chooseNav.disabled = !navView.path;
    clear(listNav);
    if (!navView.entries.length) listNav.appendChild(h('div', { class: 'lc-nav-empty', text: tp('cp.no_subfolder') }));
    for (const e of navView.entries) {
      listNav.appendChild(h('button', {
        class: 'lc-nav-entry', type: 'button', role: 'listitem', title: e.path,
        onclick: () => navigateFolder(e.path),
      },
      h('span', { class: 'lc-nav-name', text: e.name }),
      e.repository ? h('span', { class: 'lc-nav-badge', text: tp('cp.repo') }) : null,
      e.repository && e.to_approve ? h('span', { class: 'lc-nav-badge warn', text: tp('cp.to_approve') }) : null));
    }
    if (navView.truncated) listNav.appendChild(h('div', { class: 'lc-nav-empty', text: tp('cp.truncated') }));
  }

  topNav.addEventListener('click', () => navView && navigateFolder(navView.parent || null));
  rereadNav.addEventListener('click', () => navigateFolder(navView ? navView.path : null, true));
  closeNav.addEventListener('click', () => { nav.hidden = true; updateSteps(); });
  chooseNav.addEventListener('click', () => {
    if (!navView || !navView.path) return;
    draft.dossier = { chemin: navView.path, to_approve: !!navView.to_approve, repository: !!navView.repository };
    draft.depot = ''; draft.touche = true; nav.hidden = true;
    if (!created) ctx.choosePlaceOpen = false;
    ctx.paintAll();
  });

  return {
    chooseProject, chooseMachine, ensureToolValid, chooseTool, updatePlaceUi,
    updateToolsGrid, updateEffortUi, updateDescriptionModel, updatePlaceholderRole,
    updateNote, updateArbitrationUi, updateSteps, openNav, navigateFolder,
  };
}
