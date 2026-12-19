// @ts-check
/*
 * Odea v2 — the user's interface, screens-pure.js:
 * Single source of truth for the application's screens: route, former aliases, module path,
 * title/aria keys, navigation placement, space-filter and poll policies.
 *
 * Pure logic (zero DOM, zero imports, no import cycles), tested by
 * `tests/front/screens.test.mjs`.
 */

/**
 * @typedef {object} ScreenDefinition
 * @property {string} id
 * @property {string} route
 * @property {readonly string[]} formerRoutes
 * @property {string} module
 * @property {string|null} titleKey
 * @property {string|null} [shortTitleKey]
 * @property {string|null} [helpKey]
 * @property {string|null} ariaKey
 * @property {boolean} nav
 * @property {boolean} more
 * @property {boolean} menu
 * @property {boolean} [adminOnly]
 * @property {'for_you'|'documents'|'enrollments'|null} [badge]
 * @property {string|null} [insertAfter]
 * @property {boolean} filtered
 * @property {boolean} fastBeat
 * @property {string|null} pollZone
 */

export const DEFAULT_SCREEN = 'pourtoi';

/** @type {readonly ScreenDefinition[]} */
export const SCREENS = [
  {
    id: 'pourtoi',
    route: '',
    formerRoutes: ['pourtoi', 'pour-toi', 'for-you'],
    module: './for-you.js',
    titleKey: 'nav.pourtoi',
    ariaKey: 'nav.pourtoi',
    nav: true,
    more: false,
    menu: false,
    badge: 'for_you',
    filtered: true,
    fastBeat: false,
    pollZone: null,
  },
  {
    id: 'threads',
    route: 'threads',
    formerRoutes: ['fils'],
    module: './thread-list.js',
    titleKey: 'nav.threads',
    ariaKey: 'nav.threads',
    nav: true,
    more: false,
    menu: false,
    badge: null,
    filtered: true,
    fastBeat: false,
    pollZone: '.thread-side',
  },
  {
    id: 'depots',
    route: 'projects',
    formerRoutes: ['depots', 'repositories'],
    module: './repositories.js',
    titleKey: 'nav.depots',
    ariaKey: 'nav.depots',
    nav: true,
    more: true,
    menu: false,
    badge: null,
    filtered: true,
    fastBeat: false,
    pollZone: null,
  },
  {
    id: 'documents',
    route: 'documents',
    formerRoutes: [],
    module: './all-documents.js',
    titleKey: 'nav.documents',
    ariaKey: 'nav.documents',
    nav: true,
    more: false,
    menu: false,
    badge: 'documents',
    filtered: true,
    fastBeat: false,
    pollZone: null,
  },
  {
    id: 'reseau',
    route: 'network',
    formerRoutes: ['reseau'],
    module: './network.js',
    titleKey: 'nav.reseau',
    ariaKey: 'shell.overview',
    nav: true,
    more: true,
    menu: false,
    badge: null,
    filtered: true,
    fastBeat: false,
    pollZone: null,
  },
  {
    id: 'personnes',
    route: 'people',
    formerRoutes: ['personnes', 'teams', 'equipes'],
    module: './people.js',
    titleKey: 'nav.personnes',
    ariaKey: 'nav.personnes',
    nav: true,
    more: true,
    menu: false,
    badge: null,
    insertAfter: 'reseau',
    filtered: true,
    fastBeat: false,
    pollZone: null,
  },
  {
    id: 'consommation',
    route: 'usage',
    formerRoutes: ['consommation'],
    module: './usage.js',
    titleKey: 'nav.consommation',
    shortTitleKey: 'nav.consommation_short',
    ariaKey: 'nav.consommation',
    nav: true,
    more: true,
    menu: false,
    badge: null,
    filtered: true,
    fastBeat: false,
    pollZone: null,
  },
  {
    id: 'sessions',
    route: 'sessions',
    formerRoutes: [],
    module: './sessions.js',
    titleKey: 'nav.sessions',
    ariaKey: 'nav.sessions',
    nav: true,
    more: false,
    menu: false,
    badge: null,
    filtered: true,
    fastBeat: false,
    pollZone: null,
  },
  {
    id: 'abonnements',
    route: 'subscriptions',
    formerRoutes: [],
    module: './subscriptions.js',
    titleKey: 'nav.abonnements',
    ariaKey: 'nav.abonnements',
    nav: true,
    more: true,
    menu: false,
    badge: null,
    filtered: false,
    fastBeat: false,
    pollZone: null,
  },
  {
    id: 'postes',
    route: 'machines',
    formerRoutes: ['postes', 'enrolements', 'enrollments', 'machine-tokens'],
    module: './machines.js',
    titleKey: 'nav.postes',
    ariaKey: 'nav.postes',
    nav: true,
    more: true,
    menu: false,
    badge: 'enrollments',
    filtered: true,
    fastBeat: true,
    pollZone: null,
  },
  {
    id: 'admin',
    route: 'admin',
    formerRoutes: [],
    module: './admin-console.js',
    titleKey: null,
    ariaKey: null,
    nav: true,
    more: false,
    menu: true,
    adminOnly: true,
    badge: null,
    filtered: false,
    fastBeat: false,
    pollZone: null,
  },
  {
    id: 'connexions',
    route: 'logins',
    formerRoutes: ['connexions'],
    module: './admin.js',
    titleKey: 'menu.connexions',
    helpKey: 'menu.connexions_aide',
    ariaKey: 'menu.connexions',
    nav: false,
    more: false,
    menu: true,
    badge: null,
    filtered: false,
    fastBeat: false,
    pollZone: null,
  },
];

/** @type {Map<string, ScreenDefinition>} */
const BY_ID = new Map(SCREENS.map((s) => [s.id, s]));

/** @type {Map<string, ScreenDefinition>} */
const BY_ROUTE = new Map(SCREENS.map((s) => [s.route, s]));

/**
 * Looks up a screen definition by its internal view identifier.
 * @param {string|null|undefined} id
 * @returns {ScreenDefinition|null}
 */
export function screenById(id) {
  return (id && BY_ID.get(id)) || null;
}

/**
 * Looks up a screen definition by its canonical first URL segment (`''` for home `/`).
 * @param {string|null|undefined} head
 * @returns {ScreenDefinition|null}
 */
export function screenByRoute(head) {
  return BY_ROUTE.get(String(head || '')) || null;
}

/**
 * Resolves the view identifier for a canonical first URL segment, falling back to home.
 * @param {string|null|undefined} head
 * @returns {string}
 */
export function viewForPathHead(head) {
  const found = screenByRoute(head);
  return found ? found.id : DEFAULT_SCREEN;
}

/**
 * Returns the canonical URL head segment for a view identifier (`''` for home `/`).
 * @param {string|null|undefined} id
 * @returns {string}
 */
export function routeOfScreen(id) {
  const found = screenById(id);
  return found ? found.route : '';
}

/**
 * Map of legacy/localized first URL segments to canonical route heads for `paths-pure.js`.
 * @returns {Record<string, string>}
 */
export function formerScreenHeads() {
  /** @type {Record<string, string>} */
  const out = {};
  for (const s of SCREENS) {
    for (const former of s.formerRoutes) {
      out[former] = s.route;
    }
  }
  return out;
}

/**
 * View identifiers whose data responds to the space context filter.
 * @returns {string[]}
 */
export function filteredViewIds() {
  return SCREENS.filter((s) => s.filtered).map((s) => s.id);
}

/**
 * View identifiers that keep the fast polling cadence when SSE is connected.
 * @returns {string[]}
 */
export function fastBeatViewIds() {
  return SCREENS.filter((s) => s.fastBeat).map((s) => s.id);
}

/**
 * View identifiers shown inside the mobile "More" overflow menu (`#plus-pop`).
 * @returns {string[]}
 */
export function moreViewIds() {
  return SCREENS.filter((s) => s.more).map((s) => s.id);
}

/**
 * Selector of the DOM zone protected while the user acts inside `view`, or null for the
 * whole view container.
 * @param {string|null|undefined} view
 * @returns {string|null}
 */
export function pollZoneOf(view) {
  const s = screenById(view);
  return s ? s.pollZone : null;
}
