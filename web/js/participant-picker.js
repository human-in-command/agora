/*
 * Odea v2 — the user's interface, participant-picker.js:
 * the unified "New thread / Add to this thread" modal.
 *
 * This file is the facade: the window shell, the shared context and the
 * entry points. The picker is split into sibling modules —
 * participant-picker-dom.js (modal and panel DOM builders),
 * participant-picker-offers.js (offers, candidates, quotas, teams loading),
 * participant-picker-models.js (lines, model selector, quotas),
 * participant-picker-catalog.js (candidate cards, chips, footer),
 * participant-picker-launch.js (spawn selection and wiring),
 * participant-picker-launch-ui.js (spawn configurator renderers),
 * participant-picker-folder.js (folder browser) and
 * participant-picker-submit.js (creation and append) — all wired through the
 * shared context object built here.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tp } from './i18n-pure.js';
import { api, h, navigate } from './core.js';
import { cachedArbitration, cachedQuotas, createModels } from './participant-picker-models.js';
import { createCatalog } from './participant-picker-catalog.js';
import { buildLaunchPanel, buildModalShell, buildPlaceDom, buildThreadHeader } from './participant-picker-dom.js';
import { createFolderBrowser } from './participant-picker-folder.js';
import { createLaunch } from './participant-picker-launch.js';
import { applyOffersUpdate, loadPickerData, loadPickerTeams } from './participant-picker-offers.js';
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
