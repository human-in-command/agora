/*
 * Odea v2 — the user's interface, participant-picker.js:
 * the unified "New thread / Add to this thread" modal.
 *
 * This file is the facade: the window shell, the shared context and the
 * loading of offers. The picker is split into sibling modules —
 * participant-picker-models.js (lines, model selector, quotas),
 * participant-picker-catalog.js (candidate cards, chips, footer),
 * participant-picker-launch.js (spawn configurator),
 * participant-picker-folder.js (folder browser) and
 * participant-picker-submit.js (creation and append) — all wired through the
 * shared context object built here.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tp } from './i18n-pure.js';
import { api, h, navigate } from './core.js';
import { lengthWarning } from './composer.js';
import {
  connectedMachines, initialMachine, isFirstThread, machineForRepo, machineRepos, offersWithoutModel, repoIndex, threadContext,
  withoutBlockedTools,
} from './machines-pure.js';
import {
  cachedArbitration, cachedQuotas, createModels, readArbitration, readQuotas,
} from './participant-picker-models.js';
import { createCatalog } from './participant-picker-catalog.js';
import { createFolderBrowser } from './participant-picker-folder.js';
import { createLaunch } from './participant-picker-launch.js';
import { createSubmit } from './participant-picker-submit.js';

let open = null;

/** The heartbeat of a thread feeds the open window, if it is still alive. */
export function updateOffersOpen(data) {
  if (open) open.majOffres(data);
}

function createDraft(opts) {
  return {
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
}

function buildThreadHeader(created, opts) {
  const title = h('h2', { class: 'fp-h2', text: created ? tp('cp.new_thread') : tp('cp.add_here') });
  const underTitle = h('div', { class: 'fp-under', hidden: !opts.sujet, text: opts.sujet || '' });
  const closeBtnX = h('button', { type: 'button', class: 'fp-close-x', 'aria-label': tp('cp.close'), title: tp('cp.close_esc'), text: '✕' });
  let openThreadOptions = false;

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
  const headEl = h('div', { class: 'fp-head' },
    h('div', { class: 'fp-head-top' }, h('div', null, title, underTitle), closeBtnX),
    created ? h('div', { class: 'fp-subject-block' },
      h('div', { class: 'fp-subject-head' },
        h('span', { class: 'nf-l', text: tp('cp.subject') }),
        threadOptionsBtn),
      subject,
      scopeBlock,
      teamVisibilityBadge,
      threadOptionsZone) : null);

  return {
    title, underTitle, closeBtnX, subject, goal, scope, scopeBlock,
    teamVisibilityBadge, threadOptionsZone, threadOptionsBtn, headEl,
  };
}

function buildPlaceDom(created) {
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
  return { barPlace, reposQ, reposPills, machZone, projectsBlock };
}

function buildModalShell(created, headEl) {
  const doorL = h('button', { type: 'button', class: 'fp-door', 'aria-pressed': 'true' });
  const doorS = h('button', { type: 'button', class: 'fp-door', 'aria-pressed': 'false' });
  const doorP = h('button', { type: 'button', class: 'fp-door', 'aria-pressed': 'false' });
  const carries = h('div', { class: 'fp-doors three' }, doorL, doorS, doorP);
  const body = h('div', { class: 'fp-body', role: 'region', 'aria-live': 'polite' });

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
    headEl, partsHead, parts, inside, initialMsgBlock, status, footer);
  const veil = h('div', { class: 'fp-veil' }, win);

  return {
    doorL, doorS, doorP, carries, body, chips, detailed, inside,
    msgInitial, initialMsgWarning, initialMsgBlock, status, histo, go, cancel,
    summary, partsHead, parts, footer, win, veil,
  };
}

function buildLaunchPanel(ctx, created, inTeam) {
  const { barPlace, projectsBlock } = ctx;
  // Manual tool + model choice: folded behind its summary when arbitration levels lead the
  // flow (createLaunch opens/closes it as the view arrives); the summary carries the active
  // choice. Without levels, the `.no-levels` class hides the summary and it stands open.
  const manualValue = h('span', { class: 'fp-manual-val' });
  const manualOverride = h('details', { class: 'fp-manual-override', open: true },
    h('summary', null, h('span', { class: 'fp-manual-lbl', text: tp('cp.manual_override') }), manualValue),
    h('div', { class: 'fp-field-block' },
      h('div', { class: 'fp-field-head' }, h('b', { text: tp('cp.tool_to_launch') })),
      ctx.toolsGrid),
    h('div', { class: 'fp-model-strip' },
      h('div', { class: 'fp-model-col' },
        h('span', { class: 'fp-mini-lbl', text: tp('cp.model') }),
        ctx.bModelSel.el),
      ctx.zoneEffortPills,
      ctx.modelDescEl));
  const firstFoldBtn = h('button', {
    class: 'btn small', type: 'button', hidden: true,
    'aria-expanded': 'false', dataset: { key: 'first-fold-toggle' },
    onclick: () => { ctx.firstFolded = !ctx.firstFolded; ctx.updateSteps(); },
  });
  const launchPanel = h('div', { class: 'fp-porte-corp fp-launch-stream' },
    barPlace,
    projectsBlock,
    ctx.nav,
    ctx.arbitrationBlock,
    manualOverride,
    h('div', { class: 'fp-first-bar' }, firstFoldBtn),
    h('div', { class: 'fp-input-grid' },
      h('div', { class: 'fp-field-block fp-role-block' },
        h('div', { class: 'fp-field-head' },
          h('b', { text: tp('cp.name_in_thread') }),
          h('span', { class: 'fp-field-opt', text: tp('cp.optional') })),
        ctx.roleIn,
        ctx.quickRoles),
      h('div', { class: 'fp-field-block' },
        h('div', { class: 'fp-field-head' },
          h('b', { text: created ? tp('cp.first_msg_brief') : tp('cp.brief') }),
          h('span', { class: 'fp-field-opt', text: inTeam ? tp('cp.brief_private') : tp('cp.optional') })),
        ctx.brief,
        ctx.briefWarning)),
    h('div', { class: 'fp-batch-bar' }, ctx.note, ctx.addOther));

  ctx.manualValue = manualValue;
  ctx.manualOverride = manualOverride;
  ctx.firstFoldBtn = firstFoldBtn;
  ctx.launchPanel = launchPanel;
  // First thread (#1039): only project + question stand out; levels, manual
  // tool/model and role fold behind the toggle. Any other creation: full form.
  ctx.updateFirstFold = () => {
    const first = created && isFirstThread(ctx.hasThread);
    const folded = first && ctx.firstFolded !== false;
    launchPanel.classList.toggle('fp-first-thread', folded);
    firstFoldBtn.hidden = !first;
    firstFoldBtn.textContent = tp(folded ? 'cp.more_options' : 'cp.fewer_options');
    firstFoldBtn.setAttribute('aria-expanded', String(!folded));
  };
  return launchPanel;
}

function applyOffersUpdate(ctx, data) {
  const { draft, opts, created, lines } = ctx;
  ctx.lastOffersData = data;
  const allOnes = (data && data.offers) || [];
  const allInd = (data && data.unavailable) || [];
  const rawActive = data && data.active ? allOnes : [];
  ctx.unavailableOnes = data && data.active ? allInd : [];
  ctx.toolsRefs = [...allOnes, ...allInd];

  if (!ctx.appliqueContext && rawActive.length) {
    ctx.appliqueContext = true;
    const threadCtx = threadContext(opts.participantsFil, rawActive);
    if (threadCtx.depot || threadCtx.machine) ctx.inheritedPlace = threadCtx;
    if (!draft.depot && threadCtx.depot) draft.depot = threadCtx.depot;
    if (!draft.machine && threadCtx.machine) draft.machine = threadCtx.machine;
    if (!created && draft.depot) ctx.choosePlaceOpen = false;
    if (!ctx.chosenDoor && !rawActive.length) ctx.door = 'sessions';
  }

  // The Work / Personal filter applies on the server (`/ui/launch` keeps the prefilled
  // repository; a thread's own launch read is never filtered).
  ctx.offers = rawActive;
  ctx.machinesWithoutOffer = (data && data.machines_without_offer) || [];
  if (data && typeof data.has_thread === 'boolean') ctx.hasThread = data.has_thread;
  ctx.byName = repoIndex(ctx.offers);
  // A tool that knows no model it may run would be refused: said here, before sending.
  const blocked = offersWithoutModel(ctx.offers);
  ctx.byName.outils = withoutBlockedTools(ctx.byName.outils, blocked);
  ctx.unavailableOnes = [...ctx.unavailableOnes, ...blocked.map((o) => ({
    machine: o.machine, tool: o.tool, noModel: true,
    reason: tp('cp.no_usable_model', { outil: ctx.toolLib(o.tool), machine: o.machine }),
  }))];

  const prefMach = (ctx.inheritedPlace && ctx.inheritedPlace.machine) || opts.machineInitiale || '';
  const m = draft.depot
    ? machineForRepo(ctx.offers, draft.depot, draft.machine, prefMach)
    : (machineForRepo(ctx.offers, '', draft.machine, prefMach) || initialMachine(connectedMachines(ctx.offers), draft.machine));
  if (m && m !== draft.machine) draft.machine = m;
  if (draft.depot && !machineRepos(ctx.offers, draft.machine).some((d) => d.nom === draft.depot)
    && !draft.dossier) {
    draft.depot = '';
    ctx.choosePlaceOpen = true;
  }
  ctx.ensureToolValid();
  for (const l of lines) if (l.majOffre) l.majOffre();
  ctx.paintAll();
}

async function loadPickerData(ctx) {
  ctx.pendingWait = tp('cp.loading_lc');
  ctx.paintAll();
  ctx.status.textContent = '';
  const [cands, launch, quotas, arb] = await Promise.all([
    ctx.opts.candidats().catch((e) => {
      if (e.status !== 401) ctx.status.textContent = (e.body && e.body.why) || tp('cp.unreadable_list');
      return null;
    }),
    ctx.opts.lancement(true).catch(() => null),
    readQuotas(),
    readArbitration(),
  ]);
  ctx.latest = cands || { sessions: [], agents: [] };
  ctx.quotasAccounts = quotas || [];
  ctx.arbitrationView = arb || null;
  ctx.pendingWait = '';
  applyOffersUpdate(ctx, launch || { active: false, offers: [], unavailable: [] });
}

async function loadPickerTeams(ctx) {
  if (!ctx.created) return;
  let p;
  try { p = await api('GET', '/api/v3/ui/people'); } catch (e) { return; }
  const me = p.me && p.me.login;
  const teams = [];
  ctx.teamNames.clear();
  for (const o of p.organizations || []) {
    for (const t of o.teams || []) {
      if ((t.members || []).includes(me)) {
        const displayName = t.is_default && t.name === 'Général' ? tp('people.team_general') : t.name;
        teams.push({ id: t.id, nom: `${o.name} › ${displayName}`, displayName, general: !!t.is_default });
        ctx.teamNames.set(String(t.id), displayName);
      }
    }
  }
  while (ctx.scope.options.length > 1) ctx.scope.remove(1);
  teams.forEach((c) => ctx.scope.appendChild(h('option', { value: String(c.id), text: c.nom })));
  const preselect = ctx.opts.teamId != null && teams.some((c) => String(c.id) === String(ctx.opts.teamId));
  ctx.scopeBlock.hidden = !preselect && teams.every((c) => c.general);
  if (preselect) {
    ctx.scope.value = String(ctx.opts.teamId);
    ctx.updateSentenceAndFooter();
  } else if (ctx.scopeBlock.hidden) {
    ctx.scope.value = '';
    ctx.updateSentenceAndFooter();
  }
}

function bindPickerEvents(ctx, showDoor) {
  const {
    created, draft, doorL, doorS, doorP, cancel, closeBtnX, veil, win,
    scope, subject, goal, go, reposQ, roleIn, brief, qEffort,
  } = ctx;

  doorL.addEventListener('click', () => { if (!doorL.disabled) { ctx.door = 'lancer'; ctx.chosenDoor = true; showDoor(); } });
  doorS.addEventListener('click', () => { ctx.door = 'sessions'; ctx.chosenDoor = true; showDoor(); });
  doorP.addEventListener('click', () => { ctx.door = 'personnes'; ctx.chosenDoor = true; showDoor(); });
  cancel.addEventListener('click', () => ctx.close());
  closeBtnX.addEventListener('click', () => ctx.close());
  veil.addEventListener('click', (ev) => { if (ev.target === veil) ctx.close(); });
  veil.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape' && !ev.defaultPrevented) {
      const f = /** @type {HTMLElement|null} */ (document.activeElement);
      if (f && veil.contains(f) && (f.tagName === 'INPUT' || f.tagName === 'TEXTAREA')) f.blur();
      else ctx.close();
    }
    if (ev.key === 'Enter' && (ev.target === subject || ev.target === goal || ev.target === roleIn)) {
      ev.preventDefault();
      if (!go.disabled) go.click();
    }
  });
  win.addEventListener('submit', (ev) => ev.preventDefault());
  if (created) {
    scope.addEventListener('change', () => ctx.updateSentenceAndFooter());
    subject.addEventListener('input', () => { ctx.updatePlaceholderRole(); ctx.updateNote(); });
  }
  go.addEventListener('click', () => (created ? ctx.create() : ctx.append()));
  reposQ.addEventListener('input', () => { ctx.repoQ = reposQ.value; ctx.updatePlaceUi(); });
  roleIn.addEventListener('input', () => { draft.role = roleIn.value; draft.touche = true; ctx.updateNote(); ctx.updateSentenceAndFooter(); });
  brief.addEventListener('input', () => { draft.brief = brief.value; draft.touche = true; ctx.updateSentenceAndFooter(); });
  qEffort.addEventListener('input', () => { draft.effort = qEffort.value; draft.niveau = ''; draft.touche = true; ctx.updateArbitrationUi(); });
}

function createPickerContext(opts, created, inTeam, lines, draft, teamNames, inThread, header, place, shell) {
  const ctx = {
    opts, created, inTeam, lines, draft, teamNames, inThread,
    teamZone: () => created && header.scope.value !== '',
    latest: null,           // {sessions, agents, equipe}
    lastOffersData: null,   // raw payload from /ui/launch or /ui/threads/{id}/launch
    offers: [],
    machinesWithoutOffer: [],
    hasThread: undefined,
    firstFolded: true,
    unavailableOnes: [],
    toolsRefs: [],
    quotasAccounts: cachedQuotas(),
    arbitrationView: cachedArbitration(),
    pendingWait: tp('cp.loading_lc'),
    door: opts.porteInitiale || 'lancer',   // 'lancer' | 'sessions' | 'personnes'
    chosenDoor: !!opts.porteInitiale,
    filter: '',
    repoQ: '',
    withoutOpen: false,
    appliqueContext: false,
    inheritedPlace: null,      // {depot, machine} inherited from the current thread
    choosePlaceOpen: created,
    byName: { depots: [], outils: new Map() },
    title: header.title, underTitle: header.underTitle, closeBtnX: header.closeBtnX,
    subject: header.subject, goal: header.goal, scope: header.scope, scopeBlock: header.scopeBlock,
    teamVisibilityBadge: header.teamVisibilityBadge, threadOptionsZone: header.threadOptionsZone,
    threadOptionsBtn: header.threadOptionsBtn,
    barPlace: place.barPlace, reposQ: place.reposQ, reposPills: place.reposPills,
    machZone: place.machZone, projectsBlock: place.projectsBlock,
    doorL: shell.doorL, doorS: shell.doorS, doorP: shell.doorP, carries: shell.carries,
    body: shell.body, chips: shell.chips, detailed: shell.detailed, inside: shell.inside,
    msgInitial: shell.msgInitial, initialMsgWarning: shell.initialMsgWarning,
    initialMsgBlock: shell.initialMsgBlock, status: shell.status, histo: shell.histo,
    go: shell.go, cancel: shell.cancel, summary: shell.summary, partsHead: shell.partsHead,
    parts: shell.parts, footer: shell.footer, win: shell.win, veil: shell.veil,
    cardsQ: /** @type {HTMLInputElement} */ (null),
    zoneSessions: /** @type {HTMLElement} */ (null),
    peopleZone: /** @type {HTMLElement} */ (null),
    nav: /** @type {HTMLElement} */ (null),
    toolsGrid: /** @type {HTMLElement} */ (null),
    zoneEffortPills: /** @type {HTMLElement} */ (null),
    roleIn: /** @type {HTMLInputElement} */ (null),
    quickRoles: /** @type {HTMLElement} */ (null),
    brief: /** @type {HTMLTextAreaElement} */ (null),
    briefWarning: /** @type {HTMLElement & { maj?: () => void }} */ (null),
    bModelSel: /** @type {{ el: HTMLElement, maj: () => void }} */ (null),
    qEffort: /** @type {HTMLInputElement} */ (null),
    note: /** @type {HTMLElement} */ (null),
    addOther: /** @type {HTMLButtonElement} */ (null),
    modelDescEl: /** @type {HTMLElement} */ (null),
    arbitrationBlock: /** @type {HTMLElement} */ (null),
    manualValue: /** @type {HTMLElement} */ (null),
    manualOverride: /** @type {HTMLDetailsElement} */ (null),
    firstFoldBtn: /** @type {HTMLButtonElement} */ (null),
    launchPanel: /** @type {HTMLElement} */ (null),
    updateFirstFold: () => {},
    paintAll: () => {},
    rereadOffers: async (/** @type {boolean} */ _force) => {},
    close: () => {},
  };
  return Object.assign(
    ctx,
    createModels(ctx),
    createCatalog(ctx),
    createLaunch(ctx),
    createFolderBrowser(ctx),
    createSubmit(ctx),
  );
}

export function participantsWindow(opts) {
  const created = !opts.ajout && opts.mode !== 'ajout';
  if (open) open.fermer();
  const lines = [];
  // A team thread: the people and lent agents of its team, next to one's own sessions.
  const inTeam = !created && !!opts.equipe;
  const draft = createDraft(opts);
  const teamNames = new Map();
  const inThread = opts.dansFil || (created ? tp('cp.the_thread') : tp('cp.this_thread'));

  const header = buildThreadHeader(created, opts);
  const place = buildPlaceDom(created);
  const shell = buildModalShell(created, header.headEl);
  const ctx = createPickerContext(opts, created, inTeam, lines, draft, teamNames, inThread, header, place, shell);

  const launchPanel = buildLaunchPanel(ctx, created, inTeam);
  const panelSessions = h('div', { class: 'fp-porte-corp' }, ctx.cardsQ, ctx.zoneSessions);
  const panelPeople = h('div', { class: 'fp-porte-corp' }, ctx.peopleZone);

  function paintAll() {
    ctx.updateCarries();
    const wanted = ctx.door === 'lancer' ? launchPanel : ctx.door === 'sessions' ? panelSessions : panelPeople;
    if (shell.body.firstChild !== wanted) shell.body.replaceChildren(wanted);
    if (ctx.door === 'lancer') ctx.updateSteps();
    else ctx.updateCards();
    ctx.paintChipsAndDetailed();
    ctx.updateSentenceAndFooter();
  }
  ctx.paintAll = paintAll;
  ctx.rereadOffers = async (force) => {
    const data = await opts.lancement(force);
    if (data) applyOffersUpdate(ctx, data);
  };

  const onContextFilter = async () => {
    // The candidates come filtered by the server: reread them.
    try { ctx.latest = (await opts.candidats()) || ctx.latest; } catch (e) { /* keep the last read */ }
    if (ctx.lastOffersData) applyOffersUpdate(ctx, ctx.lastOffersData);
    else paintAll();
    if (created) loadPickerTeams(ctx);
  };
  const close = () => {
    window.removeEventListener('odea:context-filter', onContextFilter);
    shell.veil.remove();
    if (open === apiFen) open = null;
  };
  ctx.close = close;
  bindPickerEvents(ctx, paintAll);

  const apiFen = {
    ouvrir(on = true) {
      if (!on) { close(); return; }
      if (!shell.veil.isConnected) document.body.appendChild(shell.veil);
      window.addEventListener('odea:context-filter', onContextFilter);
      open = apiFen;
      if (opts.lignes) { ctx.setLines(opts.lignes); opts.lignes = null; }
      if (opts.message) { shell.status.textContent = opts.message; opts.message = null; }
      paintAll();
      loadPickerData(ctx);
      loadPickerTeams(ctx);
      (header.subject || (ctx.door === 'sessions' ? ctx.cardsQ : ctx.roleIn)).focus();
    },
    fermer: close,
    majOffres: (data) => applyOffersUpdate(ctx, data),
    valeur: () => ctx.value(),
    vide: () => !ctx.linesAll().length,
    vider() {
      lines.splice(0);
      shell.status.textContent = '';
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
