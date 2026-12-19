// Pure unit tests for the cloisonned /admin console (admin-console-pure.js —
// no import of the DOM screen): the system health cards, the filtering and
// sorting of users and machines, the admin-mode versus standard-user-view
// toggle (localStorage, non-admin hiding, re-entry), the EN/FR labels and the
// strict overview allowlist (zero private thread or message content).
//
// COMMAND (from the repository root):
//   node tests/front/admin-console.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { setAppLanguage, tp } from '../../web/js/i18n-pure.js';

const chemin = fileURLToPath(new URL('../../web/js/admin-console-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

// A storage double: accepts or refuses everything.
function stockage() {
  const m = new Map();
  return {
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => m.set(k, String(v)),
    removeItem: (k) => m.delete(k),
  };
}
const refus = { getItem() { throw new Error('SecurityError'); },
  setItem() { throw new Error('QuotaExceeded'); }, removeItem() { throw new Error('x'); } };

// -- the view-mode toggle --------------------------------------------------------------------

cas('view mode: defaults to admin, reads and writes, never throws', () => {
  const st = stockage();
  assert.equal(P.readViewMode(st), 'admin', 'default shows the admin chrome');
  assert.equal(P.readViewMode(null), 'admin');
  assert.equal(P.readViewMode(refus), 'admin', 'a refusing storage keeps the default');
  assert.equal(P.writeViewMode(st, 'standard'), true);
  assert.equal(P.readViewMode(st), 'standard');
  assert.equal(st.getItem(P.VIEW_MODE_KEY), 'standard');
  assert.equal(P.writeViewMode(st, 'admin'), true);
  assert.equal(st.getItem(P.VIEW_MODE_KEY), null, 'back to admin clears the key');
  assert.equal(P.readViewMode(st), 'admin');
  assert.equal(P.writeViewMode(refus, 'standard'), false, 'a refused write says so');
  assert.equal(P.writeViewMode(null, 'standard'), false);
});

cas('chrome state: the Admin tab follows the session flag and the mode', () => {
  const st = stockage();
  const admin = { platform_admin: true };
  const member = { platform_admin: false };
  // Platform admin, default mode: the tab shows, no re-entry needed.
  let s = P.adminViewState(admin, st);
  assert.equal(s.adminTab, true);
  assert.equal(s.reentry, false);
  assert.equal(s.consoleAllowed, true);
  // Platform admin in standard-user view: the tab hides, the Options re-entry shows.
  P.writeViewMode(st, 'standard');
  s = P.adminViewState(admin, st);
  assert.equal(s.adminTab, false, 'standard-user view hides the admin chrome');
  assert.equal(s.reentry, true, 'the Options menu keeps the way back');
  assert.equal(s.consoleAllowed, true);
  // A non-admin never sees either, whatever the stored mode.
  s = P.adminViewState(member, st);
  assert.equal(s.adminTab, false);
  assert.equal(s.reentry, false);
  assert.equal(s.consoleAllowed, false);
  P.writeViewMode(st, 'admin');
  s = P.adminViewState(member, st);
  assert.equal(s.adminTab, false, 'even in admin mode, a non-admin sees no admin tab');
  assert.equal(s.reentry, false);
  // No session yet: nothing shows.
  s = P.adminViewState(null, st);
  assert.equal(s.adminTab, false);
  assert.equal(s.reentry, false);
});

// -- the health cards ------------------------------------------------------------------------

cas('health cards: one tile per fact, the tone follows the state', () => {
  const cards = P.healthCards({
    version: '0.1.240', commit: 'ab12cd3', db_ok: true,
    active_sessions: 4, active_machines: 2, pending_enrollments: 0,
  });
  assert.deepEqual(cards.map((c) => c.key), ['version', 'db', 'sessions', 'machines', 'pending']);
  const byKey = Object.fromEntries(cards.map((c) => [c.key, c]));
  assert.equal(byKey.version.tone, '');
  assert.ok(byKey.version.value.includes('0.1.240'));
  assert.ok(byKey.version.value.includes('ab12cd3'));
  assert.equal(byKey.db.tone, 'ok');
  assert.equal(byKey.sessions.tone, 'ok');
  assert.equal(byKey.pending.tone, '', 'no pending enrollment stays neutral');
  assert.equal(byKey.sessions.value, '4');

  const degraded = P.healthCards({ version: '0.1.240', db_ok: false, pending_enrollments: 3 });
  const d = Object.fromEntries(degraded.map((c) => [c.key, c]));
  assert.equal(d.db.tone, 'bad', 'an unreachable database is the bad tone');
  assert.equal(d.pending.tone, 'warn', 'waiting enrollments draw the eye');
  assert.equal(d.machines.value, '0', 'a missing counter reads zero');

  const vide = P.healthCards(null);
  assert.equal(vide.length, 5, 'even without a system object the board keeps its shape');
  assert.equal(Object.fromEntries(vide.map((c) => [c.key, c])).db.tone, '');
});

// -- users and machines: filter, sort --------------------------------------------------------

const USERS = [
  { id: 3, login: 'zoe', display_name: 'Zoe Late', machine_count: 0, session_count: 0 },
  { id: 1, login: 'root', display_name: 'Root Admin', machine_count: 4, session_count: 9 },
  { id: 2, login: 'marc', display_name: 'Marc Maker', machine_count: 2, session_count: 1 },
];

cas('users: query on login and display name, every word must match', () => {
  assert.deepEqual(P.filterUsers(USERS, { query: '' }).map((u) => u.login), ['root', 'marc', 'zoe']);
  assert.deepEqual(P.filterUsers(USERS, { query: 'marc' }).map((u) => u.login), ['marc']);
  assert.deepEqual(P.filterUsers(USERS, { query: 'ZOE' }).map((u) => u.login), ['zoe'], 'the query is case-insensitive');
  assert.deepEqual(P.filterUsers(USERS, { query: 'maker marc' }).map((u) => u.login), ['marc'], 'multi-word');
  assert.deepEqual(P.filterUsers(USERS, { query: 'marc zoe' }), [], 'all words must match');
  assert.deepEqual(P.filterUsers(null, {}), []);
});

cas('users: sorts oldest-first by default, then login, machines, sessions', () => {
  assert.deepEqual(P.filterUsers(USERS).map((u) => u.id), [1, 2, 3]);
  assert.deepEqual(P.filterUsers(USERS, { sort: 'login' }).map((u) => u.login), ['marc', 'root', 'zoe']);
  assert.deepEqual(P.filterUsers(USERS, { sort: 'machines' }).map((u) => u.login), ['root', 'marc', 'zoe']);
  assert.deepEqual(P.filterUsers(USERS, { sort: 'sessions' }).map((u) => u.login), ['root', 'marc', 'zoe']);
  assert.deepEqual(P.filterUsers(USERS, { sort: 'nonsense' }).map((u) => u.id), [1, 2, 3], 'unknown sort falls back');
});

const MACHINES = [
  { name: 'alpha', owner_login: 'root', owner_name: 'Root Admin', online: true, retired: false },
  { name: 'beta', owner_login: 'marc', owner_name: 'Marc Maker', online: false, retired: false },
  { name: 'oldbox', owner_login: 'root', owner_name: 'Root Admin', online: false, retired: true },
];

cas('machines: state filter and query on name or owner', () => {
  assert.deepEqual(P.filterMachines(MACHINES, { filter: 'all' }).map((m) => m.name), ['alpha', 'beta', 'oldbox']);
  assert.deepEqual(P.filterMachines(MACHINES, { filter: 'online' }).map((m) => m.name), ['alpha']);
  assert.deepEqual(P.filterMachines(MACHINES, { filter: 'retired' }).map((m) => m.name), ['oldbox']);
  assert.deepEqual(P.filterMachines(MACHINES, { query: 'root' }).map((m) => m.name), ['alpha', 'oldbox']);
  assert.deepEqual(P.filterMachines(MACHINES, { query: 'beta marc' }).map((m) => m.name), ['beta']);
  assert.deepEqual(P.filterMachines(null, {}), []);
});

// -- the strict allowlist: zero private content ----------------------------------------------

cas('allowlist: unknown fields never survive the sanitize step', () => {
  const out = P.sanitizeOverview({
    system: { version: '0.1.240', commit: 'c1', db_ok: true, active_sessions: 1,
      active_machines: 1, pending_enrollments: 0, root_password: 'hunter2' },
    users: [{ id: 1, login: 'root', display_name: 'Root', platform_admin: true, state: 'active',
      machine_count: 1, session_count: 0, created_at: '2026-12-08T00:00:00Z',
      email: 'root@example.test', private_thread_subject: 'secret subject' }],
    organizations: [{ id: 1, name: 'Org', member_count: 2, team_count: 1, invite_code: 'abc123' }],
    machines: [{ name: 'alpha', owner_login: 'root', owner_name: 'Root', online: true,
      retired: false, last_seen_at: null, is_operator: false, token_hash: 'deadbeef',
      identities: [{ name: 'agent@alpha' }] }],
    messages: [{ content: 'private message body' }],
    threads: [{ subject: 'private thread subject' }],
  });
  assert.deepEqual(Object.keys(out.system).sort(),
    ['active_machines', 'active_sessions', 'commit', 'db_ok', 'pending_enrollments', 'version']);
  assert.deepEqual(Object.keys(out.users[0]).sort(),
    ['created_at', 'display_name', 'id', 'login', 'machine_count', 'platform_admin', 'session_count', 'state']);
  assert.deepEqual(Object.keys(out.organizations[0]).sort(),
    ['id', 'member_count', 'name', 'team_count']);
  assert.deepEqual(Object.keys(out.machines[0]).sort(),
    ['last_seen_at', 'name', 'online', 'owner_login', 'owner_name', 'retired']);
  const flat = JSON.stringify(out);
  for (const leaked of ['hunter2', 'secret subject', 'private message body', 'private thread subject',
    'deadbeef', 'root@example.test', 'invite_code', 'identities']) {
    assert.ok(!flat.includes(leaked), `the console must never carry ${leaked}`);
  }
  assert.equal(out.users[0].login, 'root', 'the known fields stay');
});

cas('allowlist: a missing or malformed overview becomes an empty, renderable one', () => {
  const out = P.sanitizeOverview(null);
  assert.deepEqual(out, { system: {}, users: [], organizations: [], machines: [] });
  const weird = P.sanitizeOverview({ system: 3, users: 'nope', machines: [null, 7] });
  assert.deepEqual(weird.users, []);
  assert.deepEqual(weird.machines, []);
});

// -- the labels --------------------------------------------------------------------------------

cas('labels: EN and FR both carry every key of the console', () => {
  const en = {}; const fr = {};
  const before = P.admT('adm.title');
  setAppLanguage('en');
  const enTitle = P.admT('adm.title');
  const enSwitch = P.admT('adm.switch_standard');
  const enSeen = P.admT('adm.machine_seen', { quand: '2 min' });
  setAppLanguage('fr');
  const frTitle = P.admT('adm.title');
  const frSwitch = P.admT('adm.switch_standard');
  const frSeen = P.admT('adm.machine_seen', { quand: '2 min' });
  assert.equal(enTitle, 'Administration');
  assert.equal(enSwitch, 'Standard user view');
  assert.match(enSeen, /seen 2 min/);
  assert.equal(frTitle, 'Administration');
  assert.notEqual(frSwitch, enSwitch, 'the two languages say it each their way');
  assert.match(frSeen, /vue 2 min/);
  // The interpolated count labels behave in both languages.
  setAppLanguage('en');
  assert.equal(P.admT('adm.user_machines', { n: 3 }), '3 machine(s)');
  setAppLanguage('fr');
  assert.equal(P.admT('adm.user_machines', { n: 3 }), '3 machine(s)');
  assert.equal(before, frTitle);
});

cas('labels: an unknown key is returned as is, the language falls back to fr', () => {
  setAppLanguage('en');
  assert.equal(P.admT('adm.not_a_key'), 'adm.not_a_key');
  setAppLanguage('fr');
});

cas('labels: the update stamp carries its own label, the console adds none (#1028)', () => {
  for (const lang of ['en', 'fr']) {
    setAppLanguage(lang);
    assert.equal(P.admT('adm.updated', { quand: 'x' }), 'adm.updated', `${lang}: no second label in the console catalog`);
    const stamp = tp('network.updated', { heure: '21:12' });
    assert.equal(stamp, lang === 'en' ? 'updated 21:12' : 'mis à jour 21:12', `${lang}: the label appears once`);
  }
  setAppLanguage('fr');
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
