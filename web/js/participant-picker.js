/*
 * Agora v2 — the user's interface, participant-picker.js:
 * the unified "New thread / Add to this thread" modal.
 *
 * A single modal shared by "+ Nouveau fil" and "ajouter… / + Lancer…" of an existing thread,
 * designed for the human in 2–3 clicks:
 * - Context inherited from the thread (`participantsFil` → repository and machine prefilled,
 *   project selector folded behind "Changer…" in an already situated thread);
 * - PROJECT chosen first (recent/active repositories at the top), the work machine follows
 *   by itself (`machinePourDepot`), changeable only if several connected machines carry the
 *   project;
 * - Three tabs, clear by intent:
 *     1. "Spawn an agent": tool cards with live plan gauges, model grouped by base + effort
 *        pills, OPTIONAL role (named automatically if left empty) + quick suggestions,
 *        brief;
 *     2. "Open sessions": those of the same repository first, then the others, then the
 *        agents without an open session (folded);
 *     3. "People": humans apart (never drowned under the sessions).
 * - The tricky double button "Ajouter au fil" is gone: the main button of the footer ("Créer
 *   et lancer" / "Lancer dans ce fil" / "Ajouter") directly takes the complete draft; "+ En
 *   préparer un autre…" only serves the grouped spawn of several agents.
 * - When creating with existing sessions or invited people, an optional first message is
 *   sent right away in the created thread.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { localizeServerText, tp } from './i18n-pure.js';
import { formatApiError } from './core-pure.js';
import { api, appendAll, clear, errorBox, h, hasRepo, HUMAN_TYPE, navigate, doSessionName, toolName } from './core.js';
import { lengthWarning } from './composer.js';
import { working } from './activity.js';
import {
  approvalRequested, folderApproval, completeDraft, inviteCards as cardsGuest, modelCatalog,
  effortField, launchSelectionFields, defaultToolChoice, threadContext, approvalBody,
  machineRepos, orderedRepos, extractModelEffort, filterCards,
  includeAutoDraft, currentIndex, repoIndex, sessionInitials, chosenModelLabel, toolLabel,
  initialMachine, machineForRepo, machineForTool, connectedMachines, creationModel, initialModel,
  agentName, toApproveNote, toolOrder, offeredTools, launchSentence, toolQuota,
  missingRefusal, regroupModelsByBase, noSessionFold, modelDescriptionSummary,
  autoLaunchRole, splitSessionsByRepo, listText, footerText, pickerKey,
} from './machines-pure.js';
import { modelSelectionRoleCards, modelSelectionAccountSummary, modelSelectionRoleName } from './model-selection-pure.js';

let lineNumero = 0;
let open = null;
let cacheQuotas = { lu: 0, comptes: [] };
// The candidates name a human `human`; the routes not moved yet, `humain`.
const isHumanType = (t) => t === 'human' || t === HUMAN_TYPE;
let arbitrationCache = { lu: 0, vue: null };

const quickRolesNames = () => [tp('cp.role_reviewer'), tp('cp.role_coder'), 'Architecture', 'UX / UI'];

/** The heartbeat of a thread feeds the open window, if it is still alive. */
export function updateOffersOpen(data) {
  if (open) open.majOffres(data);
}

const detailOf = (o) => (o.repository_details && o.repository_details.length ? o.repository_details
  : (o.repositories || []).map((item) => (item && typeof item === 'object'
    ? { path: null, source: null, to_approve: false, ...item }
    : { name: item, path: null, source: null, to_approve: false })));

async function readQuotas() {
  if (cacheQuotas.comptes.length && Date.now() - cacheQuotas.lu < 45000) return cacheQuotas.comptes;
  try {
    const r = await api('GET', '/api/v3/ui/quotas');
    cacheQuotas = { lu: Date.now(), comptes: (r && r.tool_accounts) || [] };
  } catch (e) { /* optional: the tool cards live without a gauge */ }
  return cacheQuotas.comptes;
}

async function readArbitration() {
  if (arbitrationCache.vue && Date.now() - arbitrationCache.lu < 45000) return arbitrationCache.vue;
  try {
    const r = await api('GET', '/api/v3/ui/model-selection');
    arbitrationCache = { lu: Date.now(), vue: r || null };
  } catch (e) { /* optional: spawn lives without arbitration */ }
  return arbitrationCache.vue;
}

export function participantsWindow(opts) {
  const created = !opts.ajout && opts.mode !== 'ajout';
  if (open) open.fermer();
  const lines = [];
  let latest = null;         // {sessions, agents, equipe}
  // A team thread: the people and lent agents of its team, next to one's own sessions.
  const inTeam = !created && !!opts.equipe;
  let lastOffersData = null; // raw payload from /ui/launch or /ui/threads/{id}/launch
  let offers = [];
  let unavailableOnes = [];
  let toolsRefs = [];
  let quotasAccounts = cacheQuotas.comptes;
  let arbitrationView = arbitrationCache.vue;
  let pendingWait = tp('cp.loading_lc');
  let door = opts.porteInitiale || 'lancer';   // 'lancer' | 'sessions' | 'personnes'
  let chosenDoor = !!opts.porteInitiale;
  let filter = '';
  let repoQ = '';
  let withoutOpen = false;
  let appliqueContext = false;
  let inheritedPlace = null;      // {depot, machine} inherited from the current thread
  let choosePlaceOpen = created;
  let openThreadOptions = false;

  const draft = {
    id: 0,
    machine: opts.machineInitiale || '',
    outil: '',
    depot: opts.depotInitial || '',
    dossier: null,
    role: '',
    brief: '',
    modele: '',
    modeleCle: null,
    niveau: '',
    effort: '',
    effortCle: null,
    touche: false,
  };
  let byName = { depots: [], outils: new Map() };

  const offerOf = (l) => offers.find((o) => o.machine === l.machine && o.tool === l.outil) || null;
  const deprecatedTool = (tool) => toolsRefs.some((o) => o.tool === tool && o.deprecated);
  const toolLib = (o) => toolLabel(toolName(o), deprecatedTool(o));
  const inThread = opts.dansFil || (created ? tp('cp.the_thread') : tp('cp.this_thread'));

  // -- header
  // --------------------------------------------------------------------------------

  const title = h('h2', { class: 'fp-h2', text: created ? tp('cp.new_thread') : tp('cp.add_here') });
  const underTitle = h('div', { class: 'fp-under', hidden: !opts.sujet, text: opts.sujet || '' });
  const closeBtnX = h('button', { type: 'button', class: 'fp-close-x', 'aria-label': tp('cp.close'), title: tp('cp.close_esc'), text: '✕' });

  const subject = created ? h('input', {
    type: 'text', maxlength: '200', class: 'nf-in fp-subject-in',
    value: opts.sujetInitial || '',
    placeholder: tp('cp.subject_ph'),
    'aria-label': tp('cp.subject'),
  }) : null;
  const goal = created ? h('input', {
    type: 'text', maxlength: '300', class: 'nf-in',
    placeholder: tp('cp.goal_ph'),
    'aria-label': tp('cp.goal'),
  }) : null;
  const scope = created ? h('select', { class: 'nf-in', 'aria-label': tp('cp.scope') },
    h('option', { value: '', text: tp('cp.personal') })) : null;
  const scopeBlock = created ? h('label', { class: 'nf-l', hidden: true },
    h('span', { text: tp('cp.for') }), scope) : null;
  const teamVisibilityBadge = created ? h('div', { class: 'fp-team-badge', hidden: true }) : null;
  const teamNames = new Map();
  const threadOptionsZone = created ? h('div', { class: 'fp-options-thread alone', hidden: true },
    h('label', { class: 'nf-l' }, h('span', { text: tp('cp.goal_opt') }), goal)) : null;
  const threadOptionsBtn = created ? h('button', {
    type: 'button', class: 'fp-subject-more',
    text: tp('cp.more'),
    onclick: () => {
      openThreadOptions = !openThreadOptions;
      threadOptionsZone.hidden = !openThreadOptions;
      threadOptionsBtn.textContent = openThreadOptions ? tp('cp.less') : tp('cp.more');
      if (openThreadOptions) goal.focus();
    },
  }) : null;
  const teamZone = () => created && scope.value !== '';

  // -- place (project first → machine deduced)
  // ----------------------------------------------

  const barPlace = h('div', { class: 'fp-place-bar', hidden: true });
  const reposQ = h('input', {
    type: 'search', class: 'ppl-add-sel fp-projects-filter',
    placeholder: tp('cp.filter_repos_ph'), 'aria-label': tp('cp.filter_repos'),
  });
  const reposPills = h('div', { class: 'fp-pills', role: 'listbox', 'aria-label': tp('cp.projects') });
  const machZone = h('div', { class: 'fp-mach-deduced' });
  const projectsBlock = h('div', { class: 'fp-projects' },
    h('div', { class: 'fp-projects-head' },
      h('span', { class: 'fp-projects-title', text: created ? tp('cp.which_project') : tp('cp.which_launch') }),
      machZone),
    reposPills,
    reposQ);

  // -- 3 tabs by intent
  // ----------------------------------------------------------------------

  const doorL = h('button', { type: 'button', class: 'fp-door', 'aria-pressed': 'true' });
  const doorS = h('button', { type: 'button', class: 'fp-door', 'aria-pressed': 'false' });
  const doorP = h('button', { type: 'button', class: 'fp-door', 'aria-pressed': 'false' });
  const carries = h('div', { class: 'fp-doors three' }, doorL, doorS, doorP);
  const body = h('div', { class: 'fp-body', role: 'region', 'aria-live': 'polite' });

  // -- multiple selection ("In the thread") + opening message
  // -------------------------------

  const chips = h('div', { class: 'fp-chips' });
  const detailed = h('div', { class: 'fp-detailed' });
  const inside = h('div', { class: 'fp-in', hidden: true },
    h('span', { class: 'fp-tag', text: tp('cp.selected') }), chips, detailed);

  const msgInitial = created ? h('textarea', {
    class: 'ppl-add-sel lc-brief', rows: 2,
    placeholder: tp('cp.first_msg_ph'),
    'aria-label': tp('cp.first_msg'),
  }) : null;
  const initialMsgWarning = created ? lengthWarning(msgInitial) : null;
  const initialMsgBlock = created ? h('div', { class: 'fp-msg-initial', hidden: true },
    h('div', { class: 'fp-field-head' },
      h('b', { text: tp('cp.first_msg') }),
      h('span', { class: 'fp-field-opt', text: tp('cp.first_msg_hint') })),
    msgInitial, initialMsgWarning) : null;

  const status = h('div', { class: 'fp-status', role: 'status' });
  const histo = h('input', { type: 'checkbox', checked: true });
  const go = h('button', { class: 'btn primary', type: 'button', text: created ? tp('cp.create') : tp('cp.add_btn'), disabled: true });
  const cancel = h('button', { type: 'button', class: 'btn', text: tp('cp.cancel') });
  const summary = h('span', { class: 'fp-summary' });

  const partsHead = h('div', { class: 'fp-parts-head' }, carries);
  const parts = h('div', { class: 'fp-parts' }, body);
  const footer = h('div', { class: 'fp-footer' }, summary,
    h('span', { class: 'fp-footer-act' },
      created ? null : h('label', { class: 'ppl-histo' }, histo, h('span', { text: tp('cp.with_history') })),
      cancel, go));

  const win = h('form', { class: 'fp-fen', role: 'dialog', 'aria-modal': 'true', novalidate: true },
    h('div', { class: 'fp-head' },
      h('div', { class: 'fp-head-top' }, h('div', null, title, underTitle), closeBtnX),
      created ? h('div', { class: 'fp-subject-block' },
        h('div', { class: 'fp-subject-head' },
          h('span', { class: 'nf-l', text: tp('cp.subject') }),
          threadOptionsBtn),
        subject,
        scopeBlock,
        teamVisibilityBadge,
        threadOptionsZone) : null),
    partsHead, parts, inside, initialMsgBlock, status, footer);
  const veil = h('div', { class: 'fp-veil' }, win);

  // -- management of the chosen rows
  // ---------------------------------------------------------

  function knownRecentsRepos() {
    const out = [];
    const push = (r) => {
      const n = typeof r === 'string' && r.trim() && r !== 'aucun' ? r.trim() : '';
      if (n && !out.includes(n)) out.push(n);
    };
    if (opts.depotInitial) push(opts.depotInitial);
    if (inheritedPlace && inheritedPlace.depot) push(inheritedPlace.depot);
    for (const p of opts.participantsFil || []) push(p && p.repo);
    for (const s of (latest && latest.sessions) || []) push(s && s.repo);
    return out;
  }

  function referenceRepo() {
    return draft.depot || (inheritedPlace && inheritedPlace.depot) || opts.depotInitial || '';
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
    l.modele = l.modele || '';
    l.niveau = l.niveau || '';
    l.effort = l.effort || '';
    l.effortCle = l.effortCle || null;
    l.ouvert = !!(l.erreur || l.approbation);
    lines.push(l);
  }

  function withdraw(id) {
    const i = lines.findIndex((l) => l.id === id);
    if (i < 0) return;
    lines.splice(i, 1);
    paintAll();
  }

  function mark(id, error, approval) {
    const l = lines.find((x) => x.id === id);
    if (!l) return;
    l.erreur = error;
    l.approbation = (l.etat === 'nouvelle' && approval) || null;
    l.ouvert = !!(l.erreur || l.approbation);
    paintAll();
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
    if (teamZone()) return false;
    return includeAutoDraft({ porte: door, lignesCount: lines.length, brouillon: draft, offres: offers });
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
      const groups = regroupModelsByBase(cat, agora, descriptionMap);
      const filters = req
        ? groups.filter((g) => [g.libelle, g.base, g.idDefaut,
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
        const rep = f && f.benchmark ? ` · ${f.benchmark}` : '';
        const cost = f && f.cost ? ` · ${f.cost}` : '';
        const suffix = g.estAgora ? tp('cp.default_agora') : g.defaut ? tp('cp.default_tool') : '';
        const nbEff = g.efforts.length ? ` (${g.efforts.map((e) => e.niveau).join('/')})` : '';
        out.push({
          id: g.idDefaut,
          defaut: g.defaut || g.estAgora,
          titre: f && f.description ? `${g.idDefaut} — ${f.description}` : g.idDefaut,
          libelle: `${g.libelle}${rep}${cost}${nbEff}${suffix}`,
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
      if (l.modeleCle !== key) { l.modeleCle = key; l.modele = initialModel(o); }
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
      updateFooter();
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

  // -- "Open sessions" and "People" tabs
  // -----------------------------------------------------

  const cardsQ = h('input', {
    type: 'search', class: 'ppl-add-sel fp-filter',
    placeholder: tp('cp.filter_sessions_ph'),
    'aria-label': tp('cp.filter_sessions'),
  });
  const zoneSessions = h('div', { class: 'fp-zone' });
  const peopleZone = h('div', { class: 'fp-zone' });
  cardsQ.addEventListener('input', () => { filter = cardsQ.value; updateCards(); });

  const underOf = (c) => [hasRepo(c.repo) ? c.repo : null,
    isHumanType(c.agent_type) ? tp('cp.human') : toolName(c.agent_type)].filter(Boolean).join(' · ')
    || c.machine;

  function rawCards() {
    const scoped = latest;
    const out = [];
    for (const c of (scoped && scoped.sessions) || []) {
      out.push({
        c, ref: c.ref, titre: doSessionName(c), sous: underOf(c),
        depot: hasRepo(c.repo) ? c.repo : null, outil: toolName(c.agent_type),
        machine: c.machine, humain: false, session_id: c.session_id,
        indisponible: null, avertissement: localizeServerText(c.warning),
      });
    }
    for (const c of (scoped && scoped.agents) || []) {
      out.push({
        c, ref: c.ref, titre: isHumanType(c.agent_type) ? doSessionName(c) : agentName(c),
        sous: underOf(c), depot: hasRepo(c.repo) ? c.repo : null,
        outil: isHumanType(c.agent_type) ? null : toolName(c.agent_type),
        machine: c.machine, humain: isHumanType(c.agent_type), session_id: null,
        indisponible: localizeServerText(c.unavailable) || null, avertissement: localizeServerText(c.warning),
      });
    }
    for (const o of (scoped && scoped.equipe) || []) {
      out.push({
        c: { agent_type: o.humain ? 'human' : null }, ref: o.ref, titre: o.libelle,
        sous: o.humain ? tp('cp.human') : tp('cp.lent_agent'),
        machine: '', humain: !!o.humain, prete: !o.humain, session_id: null,
        indisponible: o.actif ? null : tp('cp.lent_silent'), avertissement: null,
      });
    }
    return out;
  }

  function avatar(x, lg) {
    return h('span', {
      class: 'fp-av' + (lg ? ' lg' : '') + (x.init === undefined && x.session_id != null && working(x.session_id) ? ' on' : ''),
      'aria-hidden': 'true',
      text: x.init !== undefined ? x.init : x.humain ? '⊙' : sessionInitials(x.titre),
    });
  }

  function card(x) {
    const taken = lines.some((l) => l.ref === x.ref);
    const off = !!x.indisponible;
    return h('button', {
      type: 'button', class: 'fp-card' + (taken ? ' taken' : '') + (off ? ' off' : ''),
      'aria-pressed': taken ? 'true' : 'false', disabled: off,
      title: off ? x.prete ? x.indisponible : `${x.ref} — ${x.indisponible}` : [x.ref, x.avertissement].filter(Boolean).join('\n'),
      onclick: () => toggleCard(x),
    },
    avatar(x, true),
    h('span', { class: 'fp-card-t' },
      h('span', { class: 'fp-card-r', text: (x.avertissement ? '⚠ ' : '') + x.titre }),
      h('span', { class: 'fp-card-s', text: x.sous })),
    h('span', { class: 'fp-ck', 'aria-hidden': 'true', text: taken ? '✓' : '' }));
  }

  function cardsGroup(label, note, xs, cls = '') {
    if (!xs.length) return null;
    return h('div', { class: 'fp-grp' + (cls ? ` ${cls}` : '') },
      h('div', { class: 'fp-grp-t' },
        h('span', { class: 'fp-grp-n', text: label }),
        h('span', { class: 'fp-grp-m', text: String(xs.length) })),
      note ? h('div', { class: 'fp-caption', text: note }) : null,
      h('div', { class: 'fp-cards' }, xs.map(card)));
  }

  function groupWithoutSession(xs) {
    if (!xs.length) return null;
    const folded = noSessionFold(withoutOpen, filter);
    const head = h('button', {
      type: 'button', class: 'fp-grp-t fp-grp-toggle',
      'aria-expanded': folded ? 'false' : 'true',
      onclick: () => { withoutOpen = !withoutOpen; updateCards(); },
    },
    h('span', { class: 'fp-grp-n', text: tp('cp.idle_agents') }),
    h('span', { class: 'fp-grp-m', text: String(xs.length) }),
    h('span', { class: 'fp-grp-chevron', 'aria-hidden': 'true', text: folded ? '▸' : '▾' }));
    if (folded) return h('div', { class: 'fp-grp sans' }, head);
    return h('div', { class: 'fp-grp sans' }, head,
      h('div', { class: 'fp-caption', text: tp('cp.idle_agents_hint') }),
      h('div', { class: 'fp-cards' }, xs.map(card)));
  }

  function toggleCard(x) {
    const i = lines.findIndex((l) => l.ref === x.ref);
    if (i >= 0) { lines.splice(i, 1); paintAll(); return; }
    setLine({
      etat: x.session_id == null && !x.humain && !x.prete ? 'poste' : 'existante',
      titre: x.prete || (inTeam && x.humain) ? x.titre : '',
      ref: x.ref, c: x.c, machine: x.machine,
      outil: x.c ? x.c.agent_type : '', role: '',
    });
    paintAll();
  }

  function updateCards() {
    clear(zoneSessions);
    clear(peopleZone);
    if (pendingWait) {
      zoneSessions.appendChild(h('div', { class: 'fp-empty', text: pendingWait }));
      peopleZone.appendChild(h('div', { class: 'fp-empty', text: pendingWait }));
      return;
    }
    const allOnes = cardsGuest(rawCards());
    const g = filterCards(allOnes, filter);
    const refStart = referenceRepo();
    const { duDepot: ofRepo, autres: others } = splitSessionsByRepo(g.vivantes, refStart);
    if (!g.vivantes.length && !g.sans.length) {
      zoneSessions.appendChild(h('div', {
        class: 'fp-empty',
        text: filter ? tp('cp.no_match') : tp('cp.no_other'),
      }));
    } else {
      zoneSessions.append(...[
        ofRepo.length ? cardsGroup(tp('cp.sessions_on', { depot: refStart }), tp('cp.same_project'), ofRepo, 'contexte') : null,
        cardsGroup(ofRepo.length ? tp('cp.other_open_sessions') : tp('cp.open_sessions'), tp('cp.green_ring'), others),
        groupWithoutSession(g.sans),
      ].filter(Boolean));
    }

    if (!allOnes.humains.length && !allOnes.pretes.length) {
      peopleZone.appendChild(h('div', {
        class: 'fp-empty',
        text: created
          ? tp('cp.no_human')
          : inTeam ? tp('cp.all_team') : tp('cp.all_humans'),
      }));
    } else {
      peopleZone.append(...[
        cardsGroup(inTeam ? tp('ppl.team_people') : tp('cp.people'), tp('cp.humans_hint'), allOnes.humains),
        cardsGroup(tp('ppl.agents_available'), null, allOnes.pretes),
      ].filter(Boolean));
    }
  }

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
        draft.role = r;
        draft.touche = true;
        roleIn.value = r;
        updateSentenceAndFooter();
        roleIn.focus();
      },
    })));
  const brief = h('textarea', {
    class: 'ppl-add-sel lc-brief', rows: 2,
    placeholder: created
      ? tp('cp.brief_aria')
      : tp('cp.brief_ph'),
    'aria-label': tp('cp.brief'),
  });
  const briefWarning = lengthWarning(brief);
  const bModelSel = modelPicker(draft, tp('cp.session_model'), () => {
    draft.niveau = '';
    draft.touche = true;
    updateEffortUi();
    updatePlaceholderRole();
    updateToolsGrid();
    updateArbitrationUi();
  });
  const qEffort = h('input', {
    type: 'text', class: 'ppl-add-sel cp-effort', maxlength: 40,
    placeholder: tp('cp.effort_ph'), hidden: true, autocomplete: 'off', spellcheck: 'false',
    'aria-label': tp('cp.effort_session'),
  });
  const note = h('div', { class: 'fp-note', role: 'note' });
  const addOther = h('button', {
    type: 'button', class: 'fp-batch-btn',
    text: tp('cp.batch'),
    title: tp('cp.batch_tip'),
  });

  const fold = (v) => String(v || '').normalize('NFD').replace(/\p{M}/gu, '').toLowerCase();

  const aApproveDraft = () => {
    const o = offerOf(draft);
    if (!o) return false;
    return draft.dossier
      ? folderApproval(draft.dossier.chemin, detailOf(o), draft.dossier)
      : !!(detailOf(o).find((x) => x.name === draft.depot) || {}).to_approve;
  };

  function chooseProject(name) {
    draft.depot = name;
    draft.dossier = null;
    draft.touche = true;
    const prefMach = (inheritedPlace && inheritedPlace.machine) || opts.machineInitiale || '';
    const m = machineForRepo(offers, name, draft.machine, prefMach);
    if (m && m !== draft.machine) {
      draft.machine = m;
    }
    ensureToolValid();
    if (!created && name) choosePlaceOpen = false;
    paintAll();
  }

  function chooseMachine(m) {
    if (m === draft.machine) return;
    draft.machine = m;
    draft.touche = true;
    if (draft.depot && !machineRepos(offers, m).some((d) => d.nom === draft.depot)) {
      draft.depot = '';
    }
    ensureToolValid();
    paintAll();
  }

  function ensureToolValid() {
    const prop = offeredTools({
      outils: byName.outils, indispos: unavailableOnes,
      machine: draft.machine, sansLieu: !draft.machine,
    });
    const ord = toolOrder(prop.lancables,
      draft.machine ? toolsRefs.filter((o) => o.machine === draft.machine) : toolsRefs);
    const chosen = defaultToolChoice(ord, {
      deprecies: new Set(ord.filter((o) => deprecatedTool(o))),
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

  function chooseTool(o) {
    if (o === draft.outil) return;
    const repoMachines = draft.depot
      ? ((byName.depots.find((d) => d.nom === draft.depot) || {}).machines || [])
      : connectedMachines(offers);
    const m = machineForTool(repoMachines, byName.outils, o, draft.machine);
    if (m && m !== draft.machine) draft.machine = m;
    draft.outil = o;
    draft.touche = true;
    draft.modele = '';
    draft.modeleCle = null;
    draft.niveau = '';
    draft.effort = '';
    draft.effortCle = null;
    paintAll();
  }

  function updatePlaceUi() {
    const aPlace = !!(draft.depot || draft.dossier);
    const isInherited = !!(inheritedPlace && inheritedPlace.depot && !draft.dossier
      && draft.depot === inheritedPlace.depot && draft.machine === inheritedPlace.machine);
    clear(barPlace);
    if (aPlace && !choosePlaceOpen) {
      barPlace.hidden = false;
      barPlace.classList.toggle('inherited', isInherited);
      const placeLib = draft.dossier ? draft.dossier.chemin : draft.depot;
      appendAll(barPlace, [
        h('span', { class: isInherited ? 'fp-place-inherited' : 'fp-place-k', text: isInherited ? tp('cp.thread_project') : tp('cp.chosen_project') }),
        h('span', { class: 'fp-place-badge', text: placeLib }),
        draft.machine ? h('span', { class: 'muted', text: tp('cp.on_machine') }) : null,
        draft.machine ? h('span', { class: 'fp-place-badge', text: draft.machine }) : null,
        h('button', {
          type: 'button', class: 'fp-place-change',
          text: tp('cp.change_project'),
          onclick: () => { choosePlaceOpen = true; updatePlaceUi(); },
        }),
      ]);
      projectsBlock.hidden = true;
      return;
    }

    barPlace.hidden = true;
    projectsBlock.hidden = false;
    clear(reposPills);
    const recentOnes = knownRecentsRepos();
    const all = orderedRepos(offers, recentOnes);
    const q = fold(repoQ).trim();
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
          title: d.manquant ? tp('cp.missing_on_disk', { chemin: d.chemin || d.nom })
            : [d.chemin, tp('cp.machines_of', { liste: d.machines.join(', ') }), d.a_approuver ? tp('cp.approve_at_launch') : null].filter(Boolean).join('\n'),
          onclick: () => chooseProject(on && created ? '' : d.nom),
        }, h('span', { text: d.nom + (on ? ' ✓' : '') })));
      }
      reposPills.appendChild(h('button', {
        type: 'button', role: 'option', 'aria-selected': draft.dossier ? 'true' : 'false',
        class: 'fp-pill autre' + (draft.dossier ? ' on' : ''),
        disabled: !draft.machine && !connectedMachines(offers).length,
        title: draft.dossier ? draft.dossier.chemin : tp('cp.browse'),
        onclick: () => openNav(),
      }, h('span', { text: draft.dossier ? tp('cp.folder_path', { chemin: draft.dossier.chemin }) : tp('cp.other_folder') })));
    }

    clear(machZone);
    const chosen = draft.depot ? byName.depots.find((x) => x.nom === draft.depot) : null;
    const machines = chosen ? chosen.machines : connectedMachines(offers);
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
        onclick: () => { choosePlaceOpen = false; updatePlaceUi(); },
      }));
    }
  }

  function updateToolsGrid() {
    clear(toolsGrid);
    const noPlace = !draft.machine;
    const prop = offeredTools({ outils: byName.outils, indispos: unavailableOnes, machine: draft.machine, sansLieu: noPlace });
    const refs = noPlace ? toolsRefs : toolsRefs.filter((o) => o.machine === draft.machine);
    const aActives = prop.lancables.length > 0;
    const toolsCards = aActives
      ? toolOrder(prop.lancables, refs)
      : toolOrder([...prop.lancables, ...prop.indispos.map((x) => x.tool)], refs);
    if (!toolsCards.length) {
      toolsGrid.appendChild(h('div', { class: 'fp-empty', text: tp('cp.no_tool') }));
      return;
    }
    for (const o of toolsCards) {
      const off = prop.indispos.find((x) => x.tool === o);
      const on = o === draft.outil && !off;
      const offer = offers.find((x) => x.tool === o && (!draft.machine || x.machine === draft.machine)) || {};
      const cat = modelCatalog(offer.models || []);
      const modTxt = on && draft.modele
        ? chosenModelLabel(cat, draft.modele, offer.agora_model)
        : chosenModelLabel(cat, initialModel(offer), offer.agora_model).replace(/^Défaut de l’outil\s*·\s*/, '');
      const q = toolQuota(quotasAccounts, o, draft.machine);
      toolsGrid.appendChild(h('button', {
        type: 'button', role: 'option', 'aria-selected': on ? 'true' : 'false',
        class: 'fp-tool-card' + (on ? ' on' : ''),
        disabled: !!off,
        title: off ? off.reason : o,
        onclick: () => chooseTool(o),
      },
      h('span', { class: 'fp-tool-top' },
        h('span', { text: toolLib(o) }),
        on ? h('span', { class: 'fp-tool-pt', 'aria-hidden': 'true', text: '●' }) : null),
      h('span', { class: 'fp-tool-mod', text: off ? tp('cp.does_not_launch') : modTxt }),
      q ? h('span', { class: `fp-tool-quota ${q.niveau}`, text: q.texte })
        : off ? h('span', { class: 'fp-tool-quota unavailable', text: off.reason }) : null));
    }
    if (aActives && prop.indispos.length) {
      const names = toolOrder(prop.indispos.map((x) => x.tool), refs).map(toolLib).join(' · ');
      const causes = prop.indispos.map((x) => `${toolLib(x.tool)} : ${x.reason}`).join('\n');
      toolsGrid.appendChild(h('div', {
        class: 'fp-tools-excluded', title: causes,
        text: tp('cp.excluded', { noms: names }),
      }));
    }
  }

  function updateEffortUi() {
    clear(zoneEffortPills);
    const o = offerOf(draft);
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
                draft.modele = ef.id;
                draft.niveau = '';
                draft.touche = true;
                bModelSel.maj();
                updateEffortUi();
                updatePlaceholderRole();
                updateToolsGrid();
                updateArbitrationUi();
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

  function updateDescriptionModel() {
    clear(modelDescEl);
    const o = offerOf(draft);
    const r = o ? modelDescriptionSummary(draft.modele, o.models, o.agora_model, o.model_descriptions) : null;
    if (!r) { modelDescEl.hidden = true; return; }
    modelDescEl.hidden = false;
    modelDescEl.append(
      ...r.badges.map((b) => h('span', { class: 'fp-mod-tag', text: b })),
      h('span', { class: 'fp-mod-txt', text: r.description }),
    );
  }

  function updatePlaceholderRole() {
    const auto = draftAutoRole(draft);
    roleIn.placeholder = tp('cp.auto_role', { auto });
  }

  function updateNote() {
    clear(note);
    if (!draft.depot && !draft.dossier) {
      note.textContent = created
        ? tp('cp.click_project')
        : tp('cp.pick_project');
      return;
    }
    const o = offerOf(draft);
    if (!o) { note.textContent = tp('cp.machine_no_tool'); return; }
    const d = draft.dossier || detailOf(o).find((x) => x.name === draft.depot);
    const placePath = d && (draft.dossier ? d.chemin : d.path);
    const or = placePath ? ` (${placePath})` : '';
    note.textContent = tp('cp.will_run', { machine: o.machine, ou: or, role: draftAutoRole(draft) });
    if (d && aApproveDraft()) note.appendChild(h('div', { class: 'cp-note-repo', text: toApproveNote() }));
  }

  const arbitrationBlock = h('div', { class: 'fp-arb-block', hidden: true });

  function updateArbitrationUi() {
    clear(arbitrationBlock);
    const hasLevels = arbitrationView && arbitrationView.levels && Object.keys(arbitrationView.levels).length > 0;
    const arbAccounts = modelSelectionAccountSummary(arbitrationView);
    if (!hasLevels && !arbAccounts.length) {
      arbitrationBlock.hidden = true;
      return;
    }
    arbitrationBlock.hidden = false;
    const cards = modelSelectionRoleCards(arbitrationView, offers, draft.machine);
    const rolesGrid = h('div', { class: 'fp-arb-roles', role: 'group', 'aria-label': tp('cp.recommended_level') });
    for (const c of cards) {
      if (!c.entree) continue;
      const isActive = c.disponible && (draft.niveau
        ? draft.niveau === c.slug
        : (c.outil === draft.outil
          && (!c.modeleId || draft.modele === c.modeleId)
          && (!c.effort || draft.effort === c.effort)));
      const under = c.sature && c.entree.fallback
        ? tp('cp.saturated_fallback', { role: modelSelectionRoleName(c.entree.fallback) })
        : `${c.cible.model}${c.cible.filling == null ? '' : ` · ${Math.round(c.cible.filling)}\u00a0%`}${c.sature ? tp('cp.saturated_suffix') : ''}`;
      rolesGrid.appendChild(h('button', {
        type: 'button',
        class: 'fp-arb-role' + (isActive ? ' on' : '') + (c.sature ? ' sature' : ''),
        disabled: !c.disponible,
        title: `${c.libelle} (${c.aide})\n${c.explication}`,
        onclick: () => {
          if (!c.disponible) return;
          if (c.outil !== draft.outil) chooseTool(c.outil);
          draft.niveau = c.slug || '';
          draft.modele = c.modeleId || '';
          draft.touche = true;
          bModelSel.maj();
          updateEffortUi();
          // The effort this model serves the level with (after the tool's default).
          if (c.effort) {
            draft.effort = c.effort;
            updateEffortUi();
          }
          updateDescriptionModel();
          updatePlaceholderRole();
          updateToolsGrid();
          updateArbitrationUi();
        },
      },
      h('span', { class: 'fp-arb-role-t' },
        h('span', { text: c.libelle }),
        c.defaut ? h('span', { class: 'fp-arb-def', text: tp('cp.default') }) : null),
      h('span', { class: 'fp-arb-role-m', text: under })));
    }
    const accountShortName = (cp) => {
      return String(cp.libelle || cp.provider).trim().split(/\s+/)[0];
    };
    const accountsLine = arbAccounts.length ? h('div', { class: 'fp-arb-accounts' },
      ...arbAccounts.map((cp) => {
        const hasScopeDetail = !cp.manuel_seulement && cp.partiellement_sature && cp.detail_scopes;
        const resetSuffix = cp.remise ? tp('cp.reset_in', { fenetre: cp.remise.window === 'week' ? tp('machines.week') : cp.remise.window, dans: cp.remise.dans }) : '';
        const title = cp.manuel_seulement ? tp('cp.manual_only_plan', { compte: cp.libelle })
          : (hasScopeDetail ? tp('cp.filling_scopes', { compte: cp.libelle, detail: cp.detail_scopes })
            : cp.remplissage == null ? tp('cp.no_reading', { compte: cp.libelle })
              : tp('cp.filling', { compte: cp.libelle, n: Math.round(cp.remplissage) })) + resetSuffix;
        const valueText = cp.manuel_seulement ? tp('cp.manual_only')
          : hasScopeDetail ? cp.detail_scopes
            : cp.sature ? tp('cp.saturated')
              : cp.remplissage == null ? '—' : `${Math.round(cp.remplissage)}\u00a0%`;
        return h('span', {
          class: 'fp-arb-cp' + (cp.sature ? ' sature' : '') + (cp.manuel_seulement ? ' fallback' : ''),
          title,
        },
        hasScopeDetail ? `${accountShortName(cp)} · ` : `${accountShortName(cp)} `,
        h('b', { text: valueText }),
        cp.remise ? ` ↻\u00a0${cp.remise.dans}` : null);
      })) : null;
    appendAll(arbitrationBlock, [
      h('div', { class: 'fp-field-head' },
        h('b', { text: tp('cp.arbitrage') }),
        h('span', { class: 'fp-field-opt', text: tp('cp.arbitrage_hint') })),
      rolesGrid,
      accountsLine,
    ]);
  }

  function updateSteps() {
    ensureToolValid();
    updatePlaceUi();
    updateArbitrationUi();
    updateToolsGrid();
    bModelSel.maj();
    updateEffortUi();
    updateDescriptionModel();
    updatePlaceholderRole();
    updateNote();
    addOther.disabled = !completeDraft(draft, offers);
  }

  addOther.addEventListener('click', () => {
    if (!completeDraft(draft, offers)) return;
    setLine({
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
    });
    draft.role = '';
    draft.brief = '';
    draft.touche = false;
    roleIn.value = '';
    brief.value = '';
    if (briefWarning.maj) briefWarning.maj();
    paintAll();
  });

  // -- folder browser ("other folder…")
  // ------------------------------------------------------

  const pathNav = h('span', { class: 'lc-nav-path' });
  const listNav = h('div', { class: 'lc-nav-list', role: 'list' });
  const statusNav = h('span', { class: 'ppl-err', role: 'status' });
  const topNav = h('button', { class: 'btn small', type: 'button', text: tp('cp.up') });
  const rereadNav = h('button', {
    class: 'link', type: 'button', text: tp('cp.reread'),
    title: tp('cp.reread_tip'),
  });
  const chooseNav = h('button', { class: 'btn primary small', type: 'button', text: tp('cp.pick_folder'), disabled: true });
  const closeNav = h('button', { class: 'btn small', type: 'button', text: tp('cp.close') });
  const nav = h('div', { class: 'lc-nav fp-nav', hidden: true },
    h('div', { class: 'lc-nav-head' }, topNav, pathNav),
    listNav,
    h('div', { class: 'ppl-add-act' }, rereadNav, h('span', { class: 'pt-fill' }), closeNav, chooseNav),
    statusNav);
  let navView = null;

  function openNav() {
    if (!draft.machine) draft.machine = machineForRepo(offers, '');
    ensureToolValid();
    nav.hidden = false;
    navigateFolder(navView && navView.path && draft.dossier ? navView.path : null);
  }

  async function navigateFolder(filePath, reread) {
    const o = offerOf(draft);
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
    if (reread) await rereadOffers(true);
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
    draft.depot = '';
    draft.touche = true;
    nav.hidden = true;
    if (!created) choosePlaceOpen = false;
    paintAll();
  });

  // -- chips ("Selected") and 409 approval
  // ---------------------------------------------------

  function chip(l) {
    const c = l.c || {};
    const name = l.titre ? l.titre : l.etat === 'existante' ? (doSessionName(c) || l.ref)
      : l.etat === 'poste' ? (agentName(c) || l.ref) : (l.role.trim() || draftAutoRole(l));
    const chipTitle = {
      existante: tp('cp.chip_in'),
      poste: tp('cp.chip_idle'),
      nouvelle: tp('cp.chip_new'),
    }[l.etat];
    const attrs = { class: 'fp-chip-b', title: [l.ref, chipTitle, l.erreur].filter(Boolean).join('\n') };
    if (l.etat !== 'existante') {
      attrs.type = 'button';
      attrs.onclick = () => { l.ouvert = !l.ouvert; paintAll(); };
    }
    return h('span', { class: 'fp-chip' + (l.etat === 'existante' ? '' : ' neuf') },
      h(l.etat === 'existante' ? 'span' : 'button', attrs,
        avatar(l.etat === 'nouvelle' ? { init: '+' }
          : { titre: name, humain: isHumanType(c.agent_type), session_id: null }, false),
        h('span', { class: 'fp-chip-n', text: name }),
        l.etat === 'existante' ? null : h('span', { class: 'fp-chip-m', text: tp('cp.to_launch') })),
      h('button', {
        class: 'ppl-x fp-x', type: 'button', text: '×',
        title: tp('cp.remove'), 'aria-label': tp('cp.remove_name', { nom: name }), onclick: () => withdraw(l.id),
      }));
  }

  function approvalRequest(l) {
    const filePath = h('div', { class: 'mono cp-dem-path' });
    const yes = h('button', { class: 'btn primary small', type: 'button', text: tp('cp.trust_launch') });
    const no = h('button', { class: 'btn small', type: 'button', text: tp('cp.cancel') });
    const state = h('span', { class: 'ppl-err', role: 'status' });
    const who = h('div', { class: 'faint cp-dem-help' });
    const el = h('div', { class: 'cp-request', role: 'group', 'aria-label': tp('cp.trust_ask') },
      h('div', { class: 'cp-dem-q', text: tp('cp.trust_ask') }), filePath, who,
      h('div', { class: 'ppl-add-act' }, no, yes), state);
    const update = () => {
      const a = l.approbation;
      el.hidden = !a;
      if (!a) return;
      filePath.textContent = a.path;
      who.textContent = tp('cp.not_approved', { machine: a.machine, outil: toolName(a.tool || l.outil) });
      yes.disabled = no.disabled = false;
      yes.hidden = !opts.lancer;
      state.textContent = '';
    };
    no.addEventListener('click', () => {
      l.approbation = null;
      l.erreur = tp('cp.cancelled_untrusted');
      paintAll();
    });
    yes.addEventListener('click', async () => {
      const a = l.approbation;
      if (!a || !opts.lancer) return;
      yes.disabled = no.disabled = true;
      state.textContent = tp('cp.approving');
      try {
        await api('POST', '/api/v3/ui/machines/choices', approvalBody(a));
      } catch (e) {
        if (e.status === 401) return;
        yes.disabled = no.disabled = false;
        state.textContent = (e.body && e.body.why) || tp('cp.approval_refused');
        return;
      }
      state.textContent = tp('cp.launching');
      const reqBody = launchBody(l);
      try {
        await opts.lancer(reqBody);
      } catch (e) {
        if (e.status === 401) return;
        l.approbation = approvalRequested(e);
        l.erreur = missingRefusal(e, reqBody) || (e.body && e.body.why) || tp('cp.launch_refused');
        paintAll();
        return;
      }
      withdraw(l.id);
      if (opts.surLance) opts.surLance();
      if (!lines.length) close();
    });
    update();
    return el;
  }

  function paintChipsAndDetailed() {
    inside.hidden = !lines.length;
    clear(chips);
    lines.forEach((l) => chips.appendChild(chip(l)));
    clear(detailed);
    for (const l of lines) {
      if (l.etat === 'poste') {
        const roleName = h('input', {
          type: 'text', class: 'ppl-add-sel cp-role', maxlength: 60,
          value: l.role || '', placeholder: tp('cp.launched_role_ph'),
          'aria-label': tp('cp.launched_role_aria', { ref: l.ref || '' }),
        });
        roleName.addEventListener('input', () => { l.role = roleName.value; updateSentenceAndFooter(); });
        const box = h('div', { class: 'fp-line poste' },
          h('div', { class: 'fp-line-t', text: agentName(l.c || {}) || l.ref }), roleName);
        if (opts.modelesPostes) {
          const selM = modelPicker(l, tp('cp.launched_model_aria', { ref: l.ref || '' }));
          l.majOffre = () => { selM.maj(); };
          box.appendChild(selM.el);
          selM.maj();
        }
        if (l.erreur) box.appendChild(h('div', { class: 'ppl-err cp-error', role: 'alert', text: l.erreur }));
        detailed.appendChild(box);
        continue;
      }
      if (l.etat !== 'nouvelle' || !l.ouvert) continue;
      const error = h('div', { class: 'ppl-err cp-error', role: 'alert', hidden: !l.erreur, text: l.erreur || '' });
      detailed.appendChild(h('div', { class: 'fp-line nouvelle' },
        h('div', { class: 'fp-sentence' },
          h('span', {
            text: launchSentence({
              outil: toolLib(l.outil), machine: l.machine,
              depot: l.depot, dossier: l.dossier && l.dossier.chemin, role: l.role, dansFil: inThread,
            }) || '',
          })),
        error,
        approvalRequest(l)));
    }
  }

  // -- tabs, footer and overall painting
  // -----------------------------------------------------

  function updateCarries() {
    const g = cardsGuest(rawCards());
    const inLoading = !!pendingWait && !offers.length;
    const launched = offers.length > 0;
    const refStart = referenceRepo();
    const { duDepot: ofRepo } = splitSessionsByRepo(g.vivantes, refStart);

    clear(doorL).append(
      h('span', { class: 'fp-door-t' }, h('span', { text: tp('cp.launch_agent') })),
      h('span', {
        class: 'fp-door-d',
        text: inLoading ? tp('cp.reading_machines')
          : !launched ? tp('cp.no_machine')
            : draft.depot ? tp('cp.ready_on', { depot: draft.depot }) : tp('cp.pick_project_model'),
      }),
    );
    clear(doorS).append(
      h('span', { class: 'fp-door-t' },
        h('span', { text: tp('cp.open_sessions') }),
        h('span', { class: 'fp-door-n', text: String(g.vivantes.length) })),
      h('span', {
        class: 'fp-door-d',
        text: ofRepo.length ? tp('cp.count_on', { n: ofRepo.length, depot: refStart, total: g.vivantes.length })
          : g.vivantes.length ? tp('cp.listening', { n: g.vivantes.length }) : tp('cp.none_open'),
      }),
    );
    clear(doorP).append(
      h('span', { class: 'fp-door-t' },
        h('span', { text: tp('cp.people') }),
        h('span', { class: 'fp-door-n', text: String(g.humains.length + g.pretes.length) })),
      h('span', { class: 'fp-door-d', text: inTeam ? tp('cp.team_and_lent') : g.humains.length ? tp('cp.human_accounts') : tp('cp.team_guest') }),
    );

    doorL.disabled = !inLoading && !launched;
    doorL.title = (inLoading || launched) ? '' : (unavailableOnes[0] && unavailableOnes[0].reason)
      || tp('cp.launch_off');
    if (door === 'lancer' && !inLoading && !launched) door = 'sessions';

    for (const [el, name] of [[doorL, 'lancer'], [doorS, 'sessions'], [doorP, 'personnes']]) {
      const on = door === name;
      el.classList.toggle('on', on);
      el.setAttribute('aria-pressed', on ? 'true' : 'false');
    }
  }

  function updateSentenceAndFooter() {
    const team = teamZone();
    partsHead.hidden = team;
    parts.hidden = team;
    if (team) inside.hidden = true;

    const effective = team ? [] : linesAll();
    const nbLaunch = effective.filter((l) => l.etat !== 'existante').length;
    const nbInv = effective.length - nbLaunch;

    if (initialMsgBlock) {
      // Shown when creating a thread with invitees without a spawn (for spawns, the "First
      // instructions" field already serves as the 1st message).
      initialMsgBlock.hidden = team || !(nbInv > 0 && nbLaunch === 0);
    }

    if (team) {
      const selectedTeamName = teamNames.get(scope.value)
        || (scope.selectedOptions && scope.selectedOptions[0] && scope.selectedOptions[0].textContent) || '';
      const visibleText = selectedTeamName ? tp('cp.team_visible_to', { team: selectedTeamName }) : tp('cp.team_note');
      if (teamVisibilityBadge) {
        teamVisibilityBadge.textContent = visibleText;
        teamVisibilityBadge.hidden = false;
      }
      summary.textContent = visibleText;
      go.textContent = tp('cp.create_team');
      go.disabled = false;
      return;
    }
    if (teamVisibilityBadge) teamVisibilityBadge.hidden = true;

    summary.textContent = effective.length
      ? footerText({ participants: effective.length, lancees: nbLaunch, creation: created })
      : created ? tp('cp.nothing_selected') : tp('cp.pick_or_add');

    if (created) {
      go.textContent = nbLaunch > 0 ? (effective.length > 1 ? tp('cp.create_launch_n', { n: effective.length }) : tp('cp.create_launch'))
        : nbInv > 0 ? tp('cp.create_n', { n: nbInv }) : tp('cp.create');
      go.disabled = !!why(effective);
    } else {
      go.textContent = nbLaunch > 0 && nbInv === 0
        ? (nbLaunch > 1 ? tp('cp.launch_n', { n: nbLaunch }) : tp('cp.launch_here'))
        : effective.length > 1 ? tp('cp.add_n_arrow', { n: effective.length }) : tp('cp.add_to_thread');
      go.disabled = effective.length === 0 || !!why(effective);
    }
  }

  function updateFooter() { updateSentenceAndFooter(); }

  function paintAll() {
    updateCarries();
    const wanted = door === 'lancer' ? launchPanel : door === 'sessions' ? panelSessions : panelPeople;
    if (body.firstChild !== wanted) body.replaceChildren(wanted);
    if (door === 'lancer') updateSteps();
    else updateCards();
    paintChipsAndDetailed();
    updateSentenceAndFooter();
  }

  function showDoor() {
    paintAll();
  }

  doorL.addEventListener('click', () => { if (!doorL.disabled) { door = 'lancer'; chosenDoor = true; showDoor(); } });
  doorS.addEventListener('click', () => { door = 'sessions'; chosenDoor = true; showDoor(); });
  doorP.addEventListener('click', () => { door = 'personnes'; chosenDoor = true; showDoor(); });

  // -- loading of offers, candidates and quotas
  // ----------------------------------------------

  async function rereadOffers(force) {
    const data = await opts.lancement(force);
    if (data) updateOffers(data);
  }

  function updateOffers(data) {
    lastOffersData = data;
    const allOnes = (data && data.offers) || [];
    const allInd = (data && data.unavailable) || [];
    const rawActive = data && data.active ? allOnes : [];
    unavailableOnes = data && data.active ? allInd : [];
    toolsRefs = [...allOnes, ...allInd];

    if (!appliqueContext && rawActive.length) {
      appliqueContext = true;
      const ctx = threadContext(opts.participantsFil, rawActive);
      if (ctx.depot || ctx.machine) inheritedPlace = ctx;
      if (!draft.depot && ctx.depot) draft.depot = ctx.depot;
      if (!draft.machine && ctx.machine) draft.machine = ctx.machine;
      if (!created && draft.depot) choosePlaceOpen = false;
      if (!chosenDoor && !rawActive.length) door = 'sessions';
    }

    // The Work / Personal filter applies on the server (`/ui/launch` keeps the prefilled
    // repository; a thread's own launch read is never filtered).
    offers = rawActive;
    byName = repoIndex(offers);

    const prefMach = (inheritedPlace && inheritedPlace.machine) || opts.machineInitiale || '';
    const m = draft.depot
      ? machineForRepo(offers, draft.depot, draft.machine, prefMach)
      : (machineForRepo(offers, '', draft.machine, prefMach) || initialMachine(connectedMachines(offers), draft.machine));
    if (m && m !== draft.machine) draft.machine = m;
    if (draft.depot && !machineRepos(offers, draft.machine).some((d) => d.nom === draft.depot)
      && !draft.dossier) {
      draft.depot = '';
      choosePlaceOpen = true;
    }
    ensureToolValid();
    for (const l of lines) if (l.majOffre) l.majOffre();
    paintAll();
  }

  async function load() {
    pendingWait = tp('cp.loading_lc');
    paintAll();
    status.textContent = '';
    const [cands, launch, quotas, arb] = await Promise.all([
      opts.candidats().catch((e) => {
        if (e.status !== 401) status.textContent = (e.body && e.body.why) || tp('cp.unreadable_list');
        return null;
      }),
      opts.lancement(true).catch(() => null),
      readQuotas(),
      readArbitration(),
    ]);
    latest = cands || { sessions: [], agents: [] };
    quotasAccounts = quotas || [];
    arbitrationView = arb || null;
    pendingWait = '';
    updateOffers(launch || { active: false, offers: [], unavailable: [] });
  }

  async function loadTeams() {
    if (!created) return;
    let p;
    try { p = await api('GET', '/api/v3/ui/people'); } catch (e) { return; }
    const me = p.me && p.me.login;
    const teams = [];
    teamNames.clear();
    for (const o of p.organizations || []) {
      for (const t of o.teams || []) {
        if ((t.members || []).includes(me)) {
          const displayName = t.is_default && t.name === 'Général' ? tp('people.team_general') : t.name;
          teams.push({ id: t.id, nom: `${o.name} › ${displayName}`, displayName, general: !!t.is_default });
          teamNames.set(String(t.id), displayName);
        }
      }
    }
    while (scope.options.length > 1) scope.remove(1);
    teams.forEach((c) => scope.appendChild(h('option', { value: String(c.id), text: c.nom })));
    const preselect = opts.teamId != null && teams.some((c) => String(c.id) === String(opts.teamId));
    scopeBlock.hidden = !preselect && teams.every((c) => c.general);
    if (preselect) {
      scope.value = String(opts.teamId);
      updateSentenceAndFooter();
    } else if (scopeBlock.hidden) {
      scope.value = '';
      updateSentenceAndFooter();
    }
  }

  // -- closing and sending
  // -------------------------------------------------------------------

  const onContextFilter = async () => {
    // The candidates come filtered by the server: reread them.
    try { latest = (await opts.candidats()) || latest; } catch (e) { /* keep the last read */ }
    if (lastOffersData) updateOffers(lastOffersData);
    else paintAll();
    if (created) loadTeams();
  };

  function close() {
    window.removeEventListener('agora:context-filter', onContextFilter);
    veil.remove();
    if (open === apiFen) open = null;
  }

  cancel.addEventListener('click', () => close());
  closeBtnX.addEventListener('click', () => close());
  veil.addEventListener('click', (ev) => { if (ev.target === veil) close(); });
  veil.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape' && !ev.defaultPrevented) {
      const f = document.activeElement;
      if (f && veil.contains(f) && (f.tagName === 'INPUT' || f.tagName === 'TEXTAREA')) f.blur();
      else close();
    }
    if (ev.key === 'Enter' && (ev.target === subject || ev.target === goal || ev.target === roleIn)) {
      ev.preventDefault();
      if (!go.disabled) go.click();
    }
  });
  win.addEventListener('submit', (ev) => ev.preventDefault());
  if (created) {
    scope.addEventListener('change', updateSentenceAndFooter);
    subject.addEventListener('input', () => { updatePlaceholderRole(); updateNote(); });
  }

  go.addEventListener('click', () => (created ? create() : append()));

  function materializeDraftIfNeed() {
    if (!embeddedDraft()) return;
    setLine({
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
    });
    draft.role = '';
    draft.brief = '';
    draft.touche = false;
    roleIn.value = '';
    brief.value = '';
  }

  async function create() {
    const s = subject.value.trim();
    if (s.length < 3 || s.length > 200) {
      clear(status).appendChild(h('div', {
        class: 'error-line', role: 'alert',
        text: s ? tp('cp.subject_long') : tp('cp.subject_short'),
      }));
      subject.focus();
      return;
    }
    const team = teamZone() ? Number(scope.value) : null;
    if (team === null) {
      const step = why();
      if (step) {
        status.textContent = step;
        for (const l of lines) if (l.etat === 'nouvelle') l.ouvert = true;
        paintAll();
        return;
      }
      materializeDraftIfNeed();
    }
    go.disabled = true;
    status.textContent = '';
    const reqBody = { subject: s, type: 'closed' };
    if (goal.value.trim()) reqBody.goal = goal.value.trim();
    const v = team === null
      ? (() => {
        // `materializeDraftIfNeed` has already put the draft in `lignes`: only
        // `lignes` is read, without doubling it.
        const participants = [];
        const roles = {};
        const models = {};
        const launches = [];
        for (const l of lines) {
          if (l.etat === 'nouvelle') {
            launches.push({
              ligne: l.id,
              corps: launchBody(l),
              reprise: {
                etat: 'nouvelle', machine: l.machine, outil: l.outil, depot: l.depot,
                dossier: l.dossier, role: draftAutoRole(l), brief: l.brief, modele: l.modele,
                modeleCle: l.modeleCle, niveau: l.niveau, effort: l.effort, effortCle: l.effortCle,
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
        }
        return { participants, roles, modeles: models, lancers: launches };
      })()
      : { participants: [], roles: {}, modeles: {}, lancers: [] };

    if (team !== null) reqBody.team_id = team;
    reqBody.participants = v.participants;
    if (Object.keys(v.roles).length) reqBody.roles = v.roles;
    if (Object.keys(v.modeles).length) reqBody.models = v.modeles;

    let view;
    try {
      view = await api('POST', '/api/v3/ui/threads', reqBody);
    } catch (e) {
      if (e.status !== 401) { clear(status).appendChild(errorBox(e)); go.disabled = false; }
      return;
    }

    const openingText = msgInitial && !initialMsgBlock.hidden ? msgInitial.value.trim() : '';
    if (openingText && !v.lancers.length) {
      try { await api('POST', '/api/v3/ui/message', { thread_id: view.id, content: openingText }); }
      catch (e) { /* the thread is created: we navigate to it even if the message fails */ }
    }

    const refused = [];
    for (const l of v.lancers) {
      try {
        await api('POST', `/api/v3/ui/threads/${view.id}/launch`, l.corps);
      } catch (e) {
        refused.push({
          ...l.reprise, approbation: approvalRequested(e),
          erreur: missingRefusal(e, l.corps) || (e.body && e.body.why)
            || (e.status === 401 ? tp('cp.session_expired') : tp('cp.launch_refused')),
        });
      }
    }
    close();
    if (opts.apresCreation) opts.apresCreation(view, refused);
  }

  async function append() {
    const step = why();
    if (step) { status.textContent = step; return; }
    materializeDraftIfNeed();
    // All targets now live in `lignes`.
    const entryList = [];
    const launches = [];
    for (const l of lines) {
      if (l.etat === 'nouvelle') launches.push({ ligne: l.id, corps: launchBody(l) });
      else entryList.push({ ligne: l.id, ref: l.ref, role: l.etat === 'poste' && l.role.trim() ? l.role.trim() : null });
    }
    go.disabled = true;
    status.textContent = '';
    let refusal = 0;
    let toApprove = 0;
    for (const e of entryList) {
      const reqBody = { participant: e.ref, history: histo.checked };
      if (e.role) reqBody.role = e.role;
      try {
        await api('POST', `/api/v3/ui/threads/${opts.tid}/participants`, reqBody);
        withdraw(e.ligne);
      } catch (err) {
        if (err.status === 401) return;
        refusal += 1;
        mark(e.ligne, formatApiError(err, tp('cp.add_refused')).why, null);
      }
    }
    for (const l of launches) {
      try {
        await api('POST', `/api/v3/ui/threads/${opts.tid}/launch`, l.corps);
        withdraw(l.ligne);
      } catch (err) {
        if (err.status === 401) return;
        const a = approvalRequested(err);
        if (a) toApprove += 1; else refusal += 1;
        mark(l.ligne, missingRefusal(err, l.corps) || (err.body && err.body.why)
          || tp('cp.launch_refused'), a);
      }
    }
    if (launches.length && opts.apresLancers) opts.apresLancers();
    if (!refusal && !toApprove) { close(); return; }
    if (!refusal) {
      status.textContent = toApprove > 1
        ? tp('cp.many_wait', { n: toApprove })
        : tp('cp.one_waits');
    } else {
      status.textContent = refusal > 1
        ? tp('cp.many_refusals', { n: refusal })
        : tp('cp.one_refusal');
    }
    updateSentenceAndFooter();
  }

  // -- assembly of the 3 panels
  // --------------------------------------------------------------

  const panelSessions = h('div', { class: 'fp-porte-corp' }, cardsQ, zoneSessions);
  const panelPeople = h('div', { class: 'fp-porte-corp' }, peopleZone);
  const launchPanel = h('div', { class: 'fp-porte-corp fp-launch-stream' },
    barPlace,
    projectsBlock,
    nav,
    arbitrationBlock,
    h('div', { class: 'fp-field-block' },
      h('div', { class: 'fp-field-head' }, h('b', { text: tp('cp.tool_to_launch') })),
      toolsGrid),
    h('div', { class: 'fp-model-strip' },
      h('div', { class: 'fp-model-col' },
        h('span', { class: 'fp-mini-lbl', text: tp('cp.model') }),
        bModelSel.el),
      zoneEffortPills,
      modelDescEl),
    h('div', { class: 'fp-input-grid' },
      h('div', { class: 'fp-field-block' },
        h('div', { class: 'fp-field-head' },
          h('b', { text: tp('cp.name_in_thread') }),
          h('span', { class: 'fp-field-opt', text: tp('cp.optional') })),
        roleIn,
        quickRoles),
      h('div', { class: 'fp-field-block' },
        h('div', { class: 'fp-field-head' },
          h('b', { text: created ? tp('cp.first_msg_brief') : tp('cp.brief') }),
          h('span', { class: 'fp-field-opt', text: inTeam ? tp('cp.brief_private') : tp('cp.optional') })),
        brief,
        briefWarning)),
    h('div', { class: 'fp-batch-bar' }, note, addOther));

  reposQ.addEventListener('input', () => { repoQ = reposQ.value; updatePlaceUi(); });
  roleIn.addEventListener('input', () => { draft.role = roleIn.value; draft.touche = true; updateNote(); updateSentenceAndFooter(); });
  brief.addEventListener('input', () => { draft.brief = brief.value; draft.touche = true; updateSentenceAndFooter(); });
  qEffort.addEventListener('input', () => { draft.effort = qEffort.value; draft.niveau = ''; draft.touche = true; updateArbitrationUi(); });

  const apiFen = {
    ouvrir(on = true) {
      if (!on) { close(); return; }
      if (!veil.isConnected) document.body.appendChild(veil);
      window.addEventListener('agora:context-filter', onContextFilter);
      open = apiFen;
      if (opts.lignes) { setLines(opts.lignes); opts.lignes = null; }
      if (opts.message) { status.textContent = opts.message; opts.message = null; }
      showDoor();
      load();
      loadTeams();
      (subject || (door === 'sessions' ? cardsQ : roleIn)).focus();
    },
    fermer: close,
    majOffres: updateOffers,
    valeur: value,
    vide: () => !linesAll().length,
    vider() {
      lines.splice(0);
      status.textContent = '';
      paintAll();
    },
  };
  return apiFen;
}

/**
 * New sessions refused when creating a thread ("Nouveau fil" creates the thread then spawns)
 * come back here: the window opens with these chips, their input and their error. The thread
 * exists, so one fixes and spawns again.
 */
export function resumeAdd(tid, lines, message, subject) {
  participantsWindow({
    ajout: true, tid, sujet: subject, lignes: lines, message, dansFil: tp('cp.this_thread'),
    candidats: () => api('GET', `/api/v3/ui/threads/${tid}/candidates`),
    lancement: () => api('GET', `/api/v3/ui/threads/${tid}/launch`),
    lancer: (body) => api('POST', `/api/v3/ui/threads/${tid}/launch`, body),
  }).ouvrir();
}

/**
 * Single entry point of "+ Nouveau fil" (from Threads, For You, Sessions and "Ouvrir un fil
 * avec elle…"), with optional prefill (`depotInitial`, `machineInitiale`, `sujetInitial`,
 * `porteInitiale`, `lignes`, `apres`).
 */
export function openNewThread(extra = {}) {
  participantsWindow({
    modelesPostes: true,
    depotInitial: extra.depotInitial || '',
    machineInitiale: extra.machineInitiale || '',
    sujetInitial: extra.sujetInitial || '',
    porteInitiale: extra.porteInitiale || 'lancer',
    teamId: extra.teamId ?? null,
    lignes: extra.lignes || null,
    candidats: () => api('GET', '/api/v3/ui/candidates'),
    lancement: () => api('GET', extra.depotInitial
      ? `/api/v3/ui/launch?keep_repo=${encodeURIComponent(extra.depotInitial)}` : '/api/v3/ui/launch').catch(() => null),
    apresCreation: (view, refused) => {
      if (refused.length) {
        resumeAdd(view.id, refused, refused.every((r) => r.approbation)
          ? (refused.length > 1 ? tp('cp.created_wait_many', { n: refused.length }) : tp('cp.created_wait_one'))
          : (refused.length > 1
            ? tp('cp.created_refused_many', { n: refused.length }) : tp('cp.created_refused_one')),
          view.subject);
      }
      if (extra.apres) extra.apres(view);
      navigate(`/threads/${view.id}`);
    },
  }).ouvrir();
}
