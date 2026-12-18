/*
 * Odea v2 — participant-picker-models.js: the launch lines and the grouped
 * model selector of the participant picker modal (see participant-picker.js).
 *
 * Owns the quota and arbitration reads (cached at module level), the chosen
 * lines of the modal ("Selected" chips data), the embedded spawn draft, the
 * request value built from the lines, and the model/effort picker widget.
 *
 * Native ES module, no build tool; wired by participant-picker.js through a
 * shared context object.
 */

import { tp } from './i18n-pure.js';
import { api, clear, h, toolName } from './core.js';
import { offerModelSubscription } from './agent-address-pure.js';
import { launchRefusalText } from './spawn-refusal-pure.js';
import {
  autoLaunchRole, chosenModelLabel, creationModel, currentIndex, includeAutoDraft,
  initialModel, launchSelectionFields, listText, modelCatalog, pickerKey,
  regroupModelsByBase, toolLabel,
} from './machines-pure.js';

let lineNumero = 0;
let cacheQuotas = { lu: 0, comptes: [] };
let arbitrationCache = { lu: 0, vue: null };

/** The last quotas read, reused as the first paint of a new window. */
export function cachedQuotas() {
  return cacheQuotas.comptes;
}

/**
 * The spawn or handoff refused because the targeted subscription is exhausted or
 * paused for quota (409 `account_exhausted`): `{why}` to offer launching anyway
 * with `confirm_exhausted: true`; null for any other refusal. `err`: the error
 * of `api()` (`status`, `body`).
 */
export function exhaustedRefusal(err) {
  const b = err && err.body;
  if (!err || err.status !== 409 || !b || b.error !== 'account_exhausted') return null;
  return { why: launchRefusalText(err) || (typeof b.why === 'string' ? b.why : '') };
}

/** The last arbitration view read, reused as the first paint of a new window. */
export function cachedArbitration() {
  return arbitrationCache.vue;
}

export async function readQuotas() {
  if (cacheQuotas.comptes.length && Date.now() - cacheQuotas.lu < 45000) return cacheQuotas.comptes;
  try {
    const r = await api('GET', '/api/v3/ui/quotas');
    cacheQuotas = { lu: Date.now(), comptes: (r && r.tool_accounts) || [] };
  } catch (e) { /* optional: the tool cards live without a gauge */ }
  return cacheQuotas.comptes;
}

export async function readArbitration() {
  if (arbitrationCache.vue && Date.now() - arbitrationCache.lu < 45000) return arbitrationCache.vue;
  try {
    const r = await api('GET', '/api/v3/ui/model-selection');
    arbitrationCache = { lu: Date.now(), vue: r || null };
  } catch (e) { /* optional: spawn lives without arbitration */ }
  return arbitrationCache.vue;
}

/** Accent-insensitive, case-insensitive fold used by the picker searches. */
export const fold = (v) => String(v || '').normalize('NFD').replace(/\p{M}/gu, '').toLowerCase();

export function createModels(ctx) {
  const { lines, draft, opts, created, subject } = ctx;

  const offerOf = (l) => ctx.offers.find((o) => o.machine === l.machine && o.tool === l.outil) || null;
  const deprecatedTool = (tool) => ctx.toolsRefs.some((o) => o.tool === tool && o.deprecated);
  const toolLib = (o) => toolLabel(toolName(o), deprecatedTool(o));

  function knownRecentsRepos() {
    const out = [];
    const push = (r) => {
      const n = typeof r === 'string' && r.trim() && r !== 'aucun' ? r.trim() : '';
      if (n && !out.includes(n)) out.push(n);
    };
    if (opts.depotInitial) push(opts.depotInitial);
    if (ctx.inheritedPlace && ctx.inheritedPlace.depot) push(ctx.inheritedPlace.depot);
    for (const p of opts.participantsFil || []) push(p && p.repo);
    for (const s of (ctx.latest && ctx.latest.sessions) || []) push(s && s.repo);
    return out;
  }

  function referenceRepo() {
    return draft.depot || (ctx.inheritedPlace && ctx.inheritedPlace.depot) || opts.depotInitial || '';
  }

  function draftAutoRole(b = draft) {
    const o = offerOf(b) || {};
    const cat = modelCatalog(o.models || []);
    const modLib = chosenModelLabel(cat, b.modele, o.agora_model);
    return autoLaunchRole({
      role: b.role,
      outilLibelle: toolName(b.outil),
      modeleLibelle: modLib,
      depot: b.depot,
      dossier: b.dossier && b.dossier.chemin,
      sujet: created && subject ? subject.value : opts.sujet,
    });
  }

  function setLine(l) {
    l.id = ++lineNumero;
    l.erreur = l.erreur || null;
    l.approbation = l.approbation || null;
    l.epuise = l.epuise || null;
    l.modele = l.modele || '';
    l.niveau = l.niveau || '';
    l.effort = l.effort || '';
    l.effortCle = l.effortCle || null;
    l.ouvert = !!(l.erreur || l.approbation || l.epuise);
    lines.push(l);
  }

  function withdraw(id) {
    const i = lines.findIndex((l) => l.id === id);
    if (i < 0) return;
    lines.splice(i, 1);
    ctx.paintAll();
  }

  function mark(id, error, approval) {
    const l = lines.find((x) => x.id === id);
    if (!l) return;
    l.erreur = error;
    l.approbation = (l.etat === 'nouvelle' && approval) || null;
    l.ouvert = !!(l.erreur || l.approbation);
    ctx.paintAll();
  }

  // A launch refused with 409 account_exhausted: the line keeps the server's
  // `why` and offers to launch anyway with confirm_exhausted: true.
  function markExhausted(id, why) {
    const l = lines.find((x) => x.id === id);
    if (!l) return;
    l.erreur = why;
    l.epuise = why;
    l.approbation = null;
    l.ouvert = true;
    ctx.paintAll();
  }

  function setLines(xs) {
    for (const x of xs) {
      setLine({
        ...x, role: x.role || '', brief: x.brief || '',
        depot: x.depot || '', dossier: x.dossier || null, modele: x.modele || '',
        modeleCle: x.modeleCle || null, niveau: x.niveau || '', effort: x.effort || '', effortCle: x.effortCle || null,
      });
    }
  }

  const launchBody = (l) => {
    const o = offerOf(l) || {};
    const roleFinal = draftAutoRole(l);
    return {
      machine: l.machine,
      tool: l.outil,
      ...(l.dossier ? { folder: l.dossier.chemin } : { repository: l.depot }),
      role: roleFinal,
      brief: (l.brief || '').trim() || null,
      ...launchSelectionFields({
        level: l.niveau,
        model: l.modele,
        catalogue: o.models,
        agora: o.agora_model,
        effort: l.effort,
      }),
    };
  };

  function embeddedDraft() {
    if (ctx.teamZone()) return false;
    return includeAutoDraft({ porte: ctx.door, lignesCount: lines.length, brouillon: draft, offres: ctx.offers });
  }

  function linesAll() {
    if (!embeddedDraft()) return lines.slice();
    return [...lines, {
      id: -1,
      etat: 'nouvelle',
      machine: draft.machine,
      outil: draft.outil,
      depot: draft.depot,
      dossier: draft.dossier,
      role: draftAutoRole(draft),
      brief: draft.brief,
      modele: draft.modele,
      modeleCle: draft.modeleCle,
      niveau: draft.niveau,
      effort: draft.effort,
      effortCle: draft.effortCle,
    }];
  }

  function why(list = linesAll()) {
    for (const l of list) {
      if (l.etat !== 'nouvelle') continue;
      const who = tp('cp.new_session', { outil: toolLib(l.outil), machine: l.machine });
      if (!offerOf(l)) return tp('cp.who_no_launch', { qui: who });
      if (!l.dossier && !l.depot) return tp('cp.who_pick', { qui: who });
    }
    return '';
  }

  function value() {
    const participants = [];
    const roles = {};
    const models = {};
    const entryList = [];
    const launches = [];
    const effective = linesAll();
    for (const l of effective) {
      if (l.etat === 'nouvelle') {
        const effectiveRole = draftAutoRole(l);
        launches.push({
          ligne: l.id,
          corps: launchBody(l),
          reprise: {
            etat: 'nouvelle', machine: l.machine, outil: l.outil, depot: l.depot,
            dossier: l.dossier, role: effectiveRole, brief: l.brief, modele: l.modele,
            modeleCle: l.modeleCle, niveau: l.niveau, effort: l.effort, effortCle: l.effortCle,
            epuise: l.epuise || null,
          },
        });
        continue;
      }
      participants.push(l.ref);
      const r = l.etat === 'poste' && l.role.trim() ? l.role.trim() : null;
      if (r) roles[l.ref] = r;
      if (l.etat === 'poste' && l.modeleCle) {
        const o = offerOf(l) || {};
        const m = creationModel(l.modele, o.models, o.agora_model);
        if (m !== null) models[l.ref] = m;
      }
      entryList.push({ ligne: l.id, ref: l.ref, role: r });
    }
    return { participants, roles, modeles: models, entrees: entryList, lancers: launches };
  }

  // -- grouped model selector + keyboard
  // -----------------------------------------------------

  function modelPicker(l, aria, onChoice) {
    const button = h('button', {
      type: 'button', class: 'ppl-add-sel cp-model-button',
      'aria-haspopup': 'listbox', 'aria-expanded': 'false',
    });
    const q = h('input', {
      type: 'search', class: 'ppl-add-sel cp-modele-q',
      placeholder: tp('cp.search_model_ph'), 'aria-label': tp('cp.search_model'),
      autocomplete: 'off', spellcheck: 'false', role: 'combobox', 'aria-autocomplete': 'list',
      'aria-expanded': 'false',
    });
    const list = h('div', { class: 'cp-model-list', role: 'listbox', id: `cp-modeles-${l.id}` });
    const remainder = h('div', { class: 'cp-model-rest', role: 'status' });
    const panel = h('div', { class: 'cp-model-panel', hidden: true }, q, list, remainder);
    const el = h('div', { class: 'cp-model', hidden: true }, button, panel);
    button.setAttribute('aria-controls', list.id);
    q.setAttribute('aria-controls', list.id);
    let opened = false;
    let index = 0;
    let viewLines = [];
    let cat = [];
    let agora = null;

    const close = () => {
      opened = false;
      panel.hidden = true;
      button.setAttribute('aria-expanded', 'false');
      q.setAttribute('aria-expanded', 'false');
      q.value = '';
    };

    const regroupedLines = (query) => {
      const o = offerOf(l) || {};
      const descriptionMap = o.model_descriptions || null;
      const req = fold(query || '').trim();
      const multiAcc = (o.accounts || []).length > 1;
      const groups = regroupModelsByBase(cat, agora, descriptionMap);
      const filters = req
        ? groups.filter((g) => [g.libelle, g.base, g.idDefaut, multiAcc ? offerModelSubscription(o, g.idDefaut) : '',
          g.fiche && g.fiche.benchmark, g.fiche && g.fiche.description, g.fiche && g.fiche.cost]
          .some((v) => v && fold(v).includes(req)))
        : groups;
      const libDef = chosenModelLabel(cat, '');
      const out = req ? [] : [{
        id: '', libelle: libDef, sous: null, defaut: true,
        titre: tp('cp.tool_default_model'),
      }];
      for (const g of filters.slice(0, 14)) {
        const f = g.fiche;
        const sub = multiAcc ? offerModelSubscription(o, g.idDefaut) : '';
        const subPart = sub ? ` · ${sub}` : '';
        const rep = f && f.benchmark ? ` · ${f.benchmark}` : '';
        const cost = f && f.cost ? ` · ${f.cost}` : '';
        const suffix = g.estAgora ? tp('cp.default_agora') : g.defaut ? tp('cp.default_tool') : '';
        const nbEff = g.efforts.length ? ` (${g.efforts.map((e) => e.niveau).join('/')})` : '';
        out.push({
          id: g.idDefaut,
          defaut: g.defaut || g.estAgora,
          titre: f && f.description ? `${g.idDefaut} — ${f.description}` : g.idDefaut,
          libelle: `${g.libelle}${subPart}${rep}${cost}${nbEff}${suffix}`,
          sous: f && f.description ? f.description : null,
        });
      }
      return { lignes: out, reste: Math.max(0, filters.length - 14), total: filters.length };
    };

    const paint = () => {
      const o = offerOf(l) || {};
      cat = modelCatalog(o.models || []);
      agora = o.agora_model || null;
      if (!cat.length) { el.hidden = true; l.modele = ''; close(); return; }
      el.hidden = false;
      const key = `${l.machine}|${l.outil}`;
      // A chosen level drives the model: never overwrite its model with the
      // catalogue initial, or the form proposes one model and launches another (#1039).
      if (l.modeleCle !== key) { l.modeleCle = key; l.modele = l.niveau ? l.modele : initialModel(o); }
      if (l.modele && !cat.some((m) => m.id === l.modele)) l.modele = '';
      const fCur = (o.model_descriptions || {})[l.modele || agora || ''];
      const repCur = fCur && fCur.benchmark ? ` (${fCur.benchmark})` : '';
      button.textContent = chosenModelLabel(cat, l.modele, agora) + repCur;
      button.title = l.modele ? `${button.textContent} — ${l.modele}` : tp('cp.tool_default_model');
      button.setAttribute('aria-label', `${aria} : ${button.textContent}`);
      if (!opened) return;
      const r = regroupedLines(q.value);
      viewLines = r.lignes;
      if (index >= viewLines.length) index = viewLines.length ? 0 : -1;
      clear(list);
      viewLines.forEach((line, i) => {
        const id = `${list.id}-${i}`;
        list.appendChild(h('button', {
          type: 'button', role: 'option', id, tabindex: '-1',
          class: 'cp-model-opt' + (line.defaut ? ' defaut' : '') + (i === index ? ' actif' : ''),
          'aria-selected': line.id === (l.modele || '') ? 'true' : 'false',
          title: line.titre, onclick: () => choose(i),
        },
        h('span', { class: 'fp-opt-top', text: line.libelle }),
        line.sous ? h('span', { class: 'fp-opt-under', text: line.sous }) : null));
      });
      remainder.textContent = listText(r);
      remainder.hidden = !remainder.textContent;
      const isActive = list.querySelector('.actif');
      if (isActive) {
        q.setAttribute('aria-activedescendant', isActive.id);
        isActive.scrollIntoView({ block: 'nearest' });
      } else q.removeAttribute('aria-activedescendant');
    };

    const open = () => {
      if (el.hidden) return;
      opened = true;
      panel.hidden = false;
      button.setAttribute('aria-expanded', 'true');
      q.setAttribute('aria-expanded', 'true');
      q.value = '';
      index = currentIndex(regroupedLines('').lignes, l.modele);
      paint();
      q.focus();
    };

    const choose = (i) => {
      const line = viewLines[i];
      if (!line) return;
      l.modele = line.id;
      close();
      paint();
      if (onChoice) onChoice();
      ctx.updateFooter();
      button.focus();
    };

    button.addEventListener('click', () => (opened ? (close(), paint()) : open()));
    button.addEventListener('keydown', (ev) => {
      if (ev.key === 'ArrowDown' && !opened) { ev.preventDefault(); open(); }
      if (ev.key === 'Escape' && opened) { ev.preventDefault(); ev.stopPropagation(); close(); paint(); }
    });
    q.addEventListener('input', () => { index = 0; paint(); });
    q.addEventListener('keydown', (ev) => {
      const keys = ['ArrowDown', 'ArrowUp', 'Home', 'End', 'Enter', 'Escape'];
      if (!keys.includes(ev.key)) return;
      ev.preventDefault();
      ev.stopPropagation();
      const next = pickerKey({ index, n: viewLines.length, requete: q.value }, ev.key);
      index = next.index;
      if (next.action === 'effacer') { q.value = ''; index = 0; paint(); return; }
      if (next.action === 'fermer') { close(); paint(); button.focus(); return; }
      if (next.action === 'choisir') { choose(index); return; }
      paint();
    });
    const outside = (ev) => {
      if (!el.isConnected) { document.removeEventListener('pointerdown', outside); return; }
      if (opened && !el.contains(ev.target)) { close(); paint(); }
    };
    document.addEventListener('pointerdown', outside);
    return { el, maj: paint };
  }

  return {
    offerOf, deprecatedTool, toolLib, knownRecentsRepos, referenceRepo, draftAutoRole,
    setLine, withdraw, mark, markExhausted, setLines, launchBody, embeddedDraft, linesAll, why, value,
    modelPicker,
  };
}
