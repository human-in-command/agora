/*
 * Odea v2 — participant-picker-launch-ui.js: DOM renderers for the launch
 * configurator tab (place bar, machines, tools grid, effort pills, model
 * description, launch note, arbitration roles and accounts).
 * Native ES module, no build tool; wired through the shared context object.
 */

/** @typedef {ReturnType<typeof modelSelectionRoleCards>[number] & { effort?: string, explication?: string }} LevelCard */
import { tp } from './i18n-pure.js';
import { appendAll, clear, h } from './core.js';
import {
  chosenModelLabel, connectedMachines, effortField, extractModelEffort, initialModel, modelCatalog,
  modelDescriptionSummary, offeredTools, orderedRepos, regroupModelsByBase, toApproveNote, toolOrder, toolQuota,
} from './machines-pure.js';
import { formatLaunchAddress, offerModelSubscription } from './agent-address-pure.js';
import {
  compactLaunchAccountSummary, launchAccountChip, modelSelectionRoleCards, modelSelectionRoleName,
} from './model-selection-pure.js';
import { fold } from './participant-picker-models.js';

export const detailOf = (o) => (o.repository_details && o.repository_details.length ? o.repository_details
  : (o.repositories || []).map((item) => (item && typeof item === 'object'
    ? { path: null, source: null, to_approve: false, ...item } : { name: item, path: null, source: null, to_approve: false })));

export function renderChosenPlaceBar(ctx, isInherited) {
  const { draft, barPlace, projectsBlock } = ctx;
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
      onclick: () => { ctx.choosePlaceOpen = true; renderPlaceUi(ctx, ctx.chooseProject); },
    }),
  ]);
  projectsBlock.hidden = true;
}

export function renderMachineChoices(ctx, hasPlace) {
  const { draft, created, machZone } = ctx;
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
        text: m, onclick: () => ctx.chooseMachine(m),
      })),
    );
  }
  if (hasPlace && !created) {
    machZone.appendChild(h('button', {
      type: 'button', class: 'fp-place-change', text: tp('cp.fold'),
      onclick: () => { ctx.choosePlaceOpen = false; renderPlaceUi(ctx, ctx.chooseProject); },
    }));
  }
}

export function renderPlaceUi(ctx, onChooseProject) {
  const { draft, created, barPlace, reposQ, reposPills, projectsBlock } = ctx;
  const hasPlace = !!(draft.depot || draft.dossier);
  const isInherited = !!(ctx.inheritedPlace && ctx.inheritedPlace.depot && !draft.dossier
    && draft.depot === ctx.inheritedPlace.depot && draft.machine === ctx.inheritedPlace.machine);
  clear(barPlace);
  if (hasPlace && !ctx.choosePlaceOpen) {
    renderChosenPlaceBar(ctx, isInherited);
    return;
  }
  barPlace.hidden = true;
  projectsBlock.hidden = false;
  clear(reposPills);
  const all = orderedRepos(ctx.offers, ctx.knownRecentsRepos());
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
        onclick: () => onChooseProject(on && created ? '' : d.nom),
      }, h('span', { text: d.nom + (on ? ' ✓' : '') })));
    }
    reposPills.appendChild(h('button', {
      type: 'button', role: 'option', 'aria-selected': draft.dossier ? 'true' : 'false',
      class: 'fp-pill autre' + (draft.dossier ? ' on' : ''),
      disabled: !draft.machine && !connectedMachines(ctx.offers).length,
      title: draft.dossier ? draft.dossier.chemin : tp('cp.browse'),
      onclick: () => ctx.openNav(),
    }, h('span', { text: draft.dossier ? tp('cp.folder_path', { chemin: draft.dossier.chemin }) : tp('cp.other_folder') })));
  }
  renderMachineChoices(ctx, hasPlace);
}

export function renderToolsGrid(ctx) {
  const { draft, toolsGrid } = ctx;
  clear(toolsGrid);
  const noPlace = !draft.machine;
  const prop = offeredTools({ outils: ctx.byName.outils, indispos: ctx.unavailableOnes, machine: draft.machine, sansLieu: noPlace });
  const refs = noPlace ? ctx.toolsRefs : ctx.toolsRefs.filter((o) => o.machine === draft.machine);
  const hasActive = prop.lancables.length > 0;
  const toolsCards = hasActive
    ? toolOrder(prop.lancables, refs)
    : toolOrder([...prop.lancables, ...prop.indispos.map((x) => x.tool)], refs);
  if (!toolsCards.length) {
    toolsGrid.appendChild(h('div', { class: 'fp-empty', text: tp('cp.no_tool') }));
    return;
  }
  const defaultPrefix = tp('machines.tool_default_named', { nom: '' });
  const stripDefault = (txt) => (txt && txt.startsWith(defaultPrefix) ? txt.slice(defaultPrefix.length) : txt);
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
      onclick: () => ctx.chooseTool(o),
    },
    h('span', { class: 'fp-tool-top' },
      h('span', { text: ctx.toolLib(o) }),
      on ? h('span', { class: 'fp-tool-pt', 'aria-hidden': 'true', text: '●' }) : null),
    h('span', { class: 'fp-tool-mod', text: off ? tp('cp.does_not_launch') : modTxt }),
    q ? h('span', { class: `fp-tool-quota ${q.niveau}`, text: q.texte })
      : off ? h('span', { class: 'fp-tool-quota unavailable', text: off.reason }) : null));
  }
  if (hasActive && prop.indispos.length) {
    const names = toolOrder(prop.indispos.map((x) => x.tool), refs).map(ctx.toolLib).join(' · ');
    const causes = prop.indispos.map((x) => `${ctx.toolLib(x.tool)} : ${x.reason}`).join('\n');
    toolsGrid.appendChild(h('div', { class: 'fp-tools-excluded', title: causes, text: tp('cp.excluded', { noms: names }) }));
  }
  if (ctx.manualValue) {
    // The folded summary says the active manual choice — nothing when a level drives it.
    ctx.manualValue.textContent = !draft.niveau && draft.outil
      ? `${ctx.toolLib(draft.outil)}${draft.modele ? ` · ${draft.modele}` : ''}` : '';
  }
}

export function renderBuiltinEffort(ctx, offer, onChange) {
  const { draft, zoneEffortPills, qEffort, bModelSel } = ctx;
  const cat = modelCatalog((offer && offer.models) || []);
  const effectiveId = draft.modele || ((cat.find((m) => m.default) || {}).id) || '';
  const dec = extractModelEffort(effectiveId);
  if (!dec) return false;
  const grp = regroupModelsByBase(cat, offer && offer.agora_model).find((g) => g.base === dec.base);
  if (!grp || grp.efforts.length < 2) return false;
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
          onChange();
        },
      }))),
  );
  return true;
}

export function renderEffortUi(ctx, onModelEffortChange) {
  const { draft, zoneEffortPills, qEffort } = ctx;
  clear(zoneEffortPills);
  const o = ctx.offerOf(draft);
  const key = `${draft.machine}|${draft.outil}`;
  const c = effortField(o);
  if (draft.effortCle !== key) {
    draft.effortCle = key;
    draft.effort = c ? c.defaut : '';
  }
  if (renderBuiltinEffort(ctx, o, onModelEffortChange)) return;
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
          onclick: () => {
            draft.effort = opt.id; draft.niveau = ''; draft.touche = true;
            renderEffortUi(ctx, onModelEffortChange); ctx.updateArbitrationUi();
          },
        }))),
    );
  } else {
    qEffort.hidden = false;
    qEffort.value = draft.effort;
    zoneEffortPills.append(h('span', { class: 'fp-mini-lbl', text: tp('cp.effort') }), qEffort);
  }
}

export function renderDescriptionModel(ctx) {
  const { draft, modelDescEl } = ctx;
  clear(modelDescEl);
  const o = ctx.offerOf(draft);
  const r = o ? modelDescriptionSummary(draft.modele, o.models, o.agora_model, o.model_descriptions) : null;
  if (!r) { modelDescEl.hidden = true; return; }
  modelDescEl.hidden = false;
  modelDescEl.append(...r.badges.map((b) => h('span', { class: 'fp-mod-tag', text: b })),
    h('span', { class: 'fp-mod-txt', text: r.description }));
}

export function renderNote(ctx, draftNeedsApproval) {
  const { draft, created, note } = ctx;
  clear(note);
  const blocked = !draft.outil && (ctx.unavailableOnes || [])
    .find((x) => x.noModel && (!draft.machine || x.machine === draft.machine));
  if (blocked) { note.textContent = blocked.reason; return; }
  if (!draft.depot && !draft.dossier) {
    note.textContent = created ? tp('cp.click_project') : tp('cp.pick_project');
    return;
  }
  const o = ctx.offerOf(draft);
  if (!o) { note.textContent = tp('cp.machine_no_tool'); return; }
  const d = draft.dossier || detailOf(o).find((x) => x.name === draft.depot);
  const placePath = d && (draft.dossier ? d.chemin : d.path);
  const where = placePath ? ` (${placePath})` : '';
  const quad = formatLaunchAddress(o, draft.modele || initialModel(o), { includeMachine: false });
  note.textContent = [tp('cp.will_run', { machine: o.machine, ou: where, role: ctx.draftAutoRole(draft) }), quad].filter(Boolean).join(' — ');
  if (d && draftNeedsApproval()) note.appendChild(h('div', { class: 'cp-note-repo', text: toApproveNote() }));
}

export function renderArbitrationRoles(ctx, cards, applyLevelCard) {
  const { draft } = ctx;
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
  return rolesGrid;
}

export function renderArbitrationUi(ctx, applyLevelCard) {
  const { draft, arbitrationBlock } = ctx;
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
  const cards = /** @type {LevelCard[]} */ (modelSelectionRoleCards(ctx.arbitrationView, ctx.offers, draft.machine));
  const rolesGrid = renderArbitrationRoles(ctx, cards, applyLevelCard);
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
