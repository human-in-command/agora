/*
 * Odea v2 — the user's interface, paths-pure.js:
 * screens as real paths (`/`, `/threads/118`, `/sessions/machine/x`), plus the `#` fragment.
 * Pure logic, tested by tests/front/chemins.test.mjs: neither DOM nor network. The server
 * returns the page for any path outside the reserved prefixes (chemins.py, RESERVES); this
 * module copies them so as to never intercept a link to the API, `/v2` or a static file.
 */

// @ts-check

const RESERVED = ['/api', '/v2', '/static', '/docs', '/redoc', '/openapi.json', '/sw.js',
  '/favicon.ico', '/guest', '/passerelle', '/gateway', '/healthz', '/readyz', '/metrics'];

/** @param {string} filePath @param {string} p @returns {boolean} */
const under = (filePath, p) => filePath === p || filePath.startsWith(p + '/');

/**
 * The segments of a screen path: `/threads/118` → ['fils', '118']; `/` → [''].
 * @param {string|null|undefined} filePath
 * @returns {string[]}
 */
export function pathParts(filePath) {
  return String(filePath || '/').replace(/^\/+/, '').split('/');
}

/**
 * An old `#fils/118` link → `/threads/118`. The invitation link keeps its fragment
 * (`#invitation=<code>`: the code never goes to the server nor into its logs) → null, like
 * an empty fragment; same for a message anchor `#m<id>`: a fragment, not an old path.
 * @param {string|null|undefined} hash
 * @returns {string|null}
 */
export function pathFromHash(hash) {
  const raw = String(hash || '').replace(/^#/, '');
  if (!raw || /^invitation(?:=|$)/.test(raw) || /^m\d+$/.test(raw)) return null;
  return '/' + raw;
}

// Former screen addresses, first segment -> current one ('' is the home): the French ones,
// and the addresses a screen had before it was renamed or merged into another. The server
// redirects the same list (static_files.py); this copy covers what never reaches it: a
// navigation answered by the service worker, a link written in an old message.
/** @type {Record<string, string>} */
const FORMER_HEADS = { pourtoi: '', 'pour-toi': '', 'for-you': '', reseau: 'network',
  consommation: 'usage', fils: 'threads', postes: 'machines', enrolements: 'machines',
  enrollments: 'machines', 'machine-tokens': 'machines',
  depots: 'projects', repositories: 'projects', personnes: 'people', teams: 'people',
  equipes: 'people', connexions: 'logins' };

/**
 * The current form of a former screen path, or null if there is nothing to rewrite.
 * @param {string|null|undefined} filePath
 * @returns {string|null}
 */
export function canonicalPath(filePath) {
  const shares = pathParts(filePath);
  const [head] = shares;
  if (Object.hasOwn(FORMER_HEADS, head)) shares[0] = FORMER_HEADS[head];
  if (shares[0] === 'threads' && shares.length === 3 && shares[2] === 'fichiers') shares[2] = 'files';
  const next = '/' + shares.join('/');
  return next === filePath || !filePath ? null : next;
}

/**
 * The screen path of a clicked link (absolute `href`), to follow without reloading the page;
 * null for another origin or a reserved prefix.
 * @param {string} href
 * @param {string} origin
 * @returns {string|null}
 */
export function innerPath(href, origin) {
  let u;
  try { u = new URL(href); } catch (e) { return null; }
  if (u.origin !== origin) return null;
  if (RESERVED.some((p) => under(u.pathname, p))) return null;
  return u.pathname + u.search + u.hash;
}
