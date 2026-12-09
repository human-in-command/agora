// Pure unit tests for repositories-pure.js (filtering, badges, line/ref parsing).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const R = await import(STATIC + 'js/repositories-pure.js');
const M = await import(STATIC + 'js/machines-pure.js');
const I = await import(STATIC + 'js/i18n-pure.js');

const SAMPLE = [
  {
    id: 1,
    display_name: 'personal/alpha',
    status: 'active',
    current_version: 2,
    stale: false,
    mark: null,
    active_agents: [{ handle: 'alpha-claude@box1' }],
    sheet: { title: 'Alpha', mission: 'Messaging server', project_key: 'ALPHA' },
  },
  {
    id: 2,
    display_name: 'pro/acme/horizon',
    status: 'active',
    current_version: 1,
    stale: true,
    mark: 'to_review',
    sheet: { title: '', mission: 'Analytics platform' },
  },
  {
    id: 3,
    display_name: 'pro/acme/legacy',
    status: 'archived',
    current_version: 1,
    stale: true,
    mark: null,
    sheet: { title: 'Legacy', mission: 'Retired deployment' },
  },
];

test('filterCounts and filterRepositories cover all chips and search text', () => {
  const counts = R.filterCounts(SAMPLE);
  assert.deepEqual(counts, { all: 3, active: 2, to_review: 1, stale: 1, archived: 1 });
  assert.equal(R.filterRepositories(SAMPLE, 'all', 'analytics').length, 1);
  assert.equal(R.filterRepositories(SAMPLE, 'all', 'alpha-claude').map((x) => x.id).join(','), '1');
  assert.equal(R.filterRepositories(SAMPLE, 'stale', '').map((x) => x.id).join(','), '2');
  assert.equal(R.filterRepositories(SAMPLE, 'archived', '').map((x) => x.id).join(','), '3');
});

test('repoBadges flags review, stale and archived', () => {
  assert.deepEqual(R.repoBadges(SAMPLE[0]), []);
  assert.deepEqual(
    R.repoBadges(SAMPLE[1]).map((b) => b.kind),
    ['to_review', 'stale'],
  );
  assert.deepEqual(R.repoBadges(SAMPLE[2]).map((b) => b.kind), ['archived']);
});

test('cardHeading prefers sheet title and falls back to display_name', () => {
  assert.equal(R.cardHeading(SAMPLE[0]), 'Alpha');
  assert.equal(R.cardHeading(SAMPLE[1]), 'pro/acme/horizon');
});

test('line and reference parsing round-trips cleanly', () => {
  const refs = R.parseReferenceLines('reverse proxy | infra/net\n\nfinances | personal/bank');
  assert.deepEqual(refs, [
    { topic: 'reverse proxy', target_display_name: 'infra/net', note: '' },
    { topic: 'finances', target_display_name: 'personal/bank', note: '' },
  ]);
  assert.equal(R.formatReferenceLines(refs), 'reverse proxy | infra/net\nfinances | personal/bank');
  assert.deepEqual(R.parseLines('  a \n\n b  '), ['a', 'b']);
  assert.equal(R.joinLines(['a', 'b']), 'a\nb');
});

test('formatMarkReason localizes server pre-flight banners in FR and EN', () => {
  const tFr = (k, v) => I.translate('fr', k, v);
  const tEn = (k, v) => I.translate('en', k, v);
  const tnFr = (base, n) => tFr(`${base}_${n <= 1 ? 'one' : 'many'}`, { n });
  const tnEn = (base, n) => tEn(`${base}_${n === 1 ? 'one' : 'many'}`, { n });

  assert.equal(
    R.formatMarkReason('3 pre-flight issue(s) to reformulate', tFr, tnFr),
    '3 points à reformuler (contrôle avant écriture)',
  );
  assert.equal(
    R.formatMarkReason('1 pre-flight issue(s) to reformulate', tFr, tnFr),
    '1 point à reformuler (contrôle avant écriture)',
  );
  assert.equal(
    R.formatMarkReason('3 pre-flight issue(s) to reformulate', tEn, tnEn),
    '3 pre-flight issues to reformulate',
  );
  assert.equal(
    R.formatMarkReason(
      // The reason is stored by the server, in its own words.
      'title must be written manually for a pro repository before external sharing; 2 pre-flight issue(s) to reformulate',
      tFr,
      tnFr,
    ),
    'titre à saisir à la main pour un projet pro avant tout partage · 2 points à reformuler (contrôle avant écriture)',
  );
  assert.equal(
    R.formatMarkReason('Restored from v2 with 1 pre-flight issue(s) or empty title', tFr, tnFr),
    'restaurée depuis v2 avec 1 point(s) à revoir ou titre vide',
  );
  assert.equal(
    R.formatMarkReason('mission trop longue', tFr, tnFr),
    'mission trop longue',
  );
});

test('formatPreflightIssue localizes all pre-flight kinds and field labels in FR and EN', () => {
  const tFr = (k, v) => I.translate('fr', k, v);
  const tEn = (k, v) => I.translate('en', k, v);

  const cases = [
    { field: 'mission', kind: 'machine_name', matched: 'Box1' },
    { field: 'purpose', kind: 'domain', matched: 'https://plan.example.org' },
    { field: 'purpose', kind: 'domain', matched: 'plan.example.org' },
    { field: 'responsibilities', kind: 'other_repository', matched: 'infra/net' },
    { field: 'what_to_ask[0]', kind: 'port', matched: 'port 8141' },
    { field: 'out_of_scope[1]', kind: 'agent_handle', matched: 'bank-claude@box1' },
    { field: 'purpose', kind: 'ip_address', matched: '192.0.2.10' },
    { field: 'purpose', kind: 'ip_address', matched: 'localhost' },
    { field: 'purpose', kind: 'path', matched: '/etc/hosts' },
    { field: 'purpose', kind: 'forge_host', matched: 'forge.example.org' },
    { field: 'purpose', kind: 'repository_key', matched: 'forge.example.org/org/alpha' },
  ];

  for (const c of cases) {
    const fr = R.formatPreflightIssue(c, tFr);
    const en = R.formatPreflightIssue(c, tEn);
    assert.ok(fr.message.includes(c.matched), `FR missing matched for ${c.kind}`);
    assert.ok(en.message.includes(c.matched), `EN missing matched for ${c.kind}`);
    assert.notEqual(fr.message, en.message, `FR stayed in English for ${c.kind}`);
    assert.notEqual(fr.suggestion, en.suggestion, `FR suggestion stayed in English for ${c.kind}`);
  }

  assert.equal(R.formatPreflightField('out_of_scope[1]', tFr), 'hors périmètre [2]');
  assert.equal(R.formatPreflightField('out_of_scope[1]', tEn), 'out of scope [2]');

  const unknown = R.formatPreflightIssue(
    { field: 'custom', kind: 'future_kind', matched: 'x', message: 'raw msg', suggestion: 'raw sug' },
    tFr,
  );
  assert.deepEqual(unknown, { field: 'custom', message: 'raw msg', suggestion: 'raw sug' });
});

test('mergeCandidates and mergeSummary handle machine merges in FR and EN', () => {
  const active = [
    { id: 1, name: 'workstation', kind: 'machine', is_operator: false, retired_at: null },
    { id: 2, name: 'laptop', kind: 'machine', is_operator: false, retired_at: null },
    { id: 3, name: 'bot-app', kind: 'application', is_operator: false, retired_at: null },
    { id: 4, name: 'op', kind: 'machine', is_operator: true, retired_at: null },
  ];
  const dup = { id: 5, name: 'old-laptop', kind: 'machine', is_operator: false, retired_at: '2026-11-28T00:00:00Z' };
  assert.deepEqual(M.mergeCandidates(dup, active).map((x) => x.name), ['laptop', 'workstation']);
  assert.deepEqual(M.mergeCandidates({ ...dup, merged_into: 'laptop' }, active), []);
  assert.deepEqual(M.mergeCandidates({ id: 4, name: 'op', is_operator: true }, active), []);

  I.setAppLanguage('fr');
  const fr = M.mergeSummary('old-laptop', 'laptop', {
    presences_transferred: 1,
    presences_archived: 2,
    sessions_ended: 0,
  });
  assert.equal(fr, 'old-laptop fusionnée dans laptop · 1 présence transférée · 2 présences archivées');

  I.setAppLanguage('en');
  const en = M.mergeSummary('old-laptop', 'laptop', {
    presences_transferred: 1,
    presences_archived: 2,
    sessions_ended: 1,
  });
  assert.equal(en, 'old-laptop merged into laptop · 1 presence transferred · 2 presences archived · 1 session ended');
  I.setAppLanguage('fr');
});

test('formatDiffValue and formatProjectAlertSummary format all alert kinds in FR and EN', () => {
  const tFr = (k, v) => I.translate('fr', k, v);
  const tEn = (k, v) => I.translate('en', k, v);

  assert.equal(R.formatDiffValue('', '(empty)'), '(empty)');
  assert.equal(R.formatDiffValue(['a', 'b']), 'a · b');
  assert.equal(
    R.formatDiffValue([{ topic: 'proxy', target_display_name: 'infra/net' }]),
    'proxy → infra/net',
  );

  const humanAlert = {
    kind: 'human_version_modified',
    actor_label: 'alpha-claude@box1',
    base_version: 2,
    new_version: 3,
  };
  assert.match(R.formatProjectAlertSummary(humanAlert, tEn), /alpha-claude@box1 modified your version.*v2 → v3/);
  assert.match(R.formatProjectAlertSummary(humanAlert, tFr), /alpha-claude@box1 a modifié ta version.*v2 → v3/);

  const conflictAlert = {
    kind: 'conflicting_edits',
    base_version: 3,
    base_author: 'alpha-claude@box1',
    new_version: 4,
    new_author: 'alpha-gemini@box2',
  };
  assert.match(R.formatProjectAlertSummary(conflictAlert, tEn), /Two conflicting edits within 48 h/);
  assert.match(R.formatProjectAlertSummary(conflictAlert, tFr), /Deux corrections contraires en 48 h/);

  const disputeAlert = {
    kind: 'dispute_unanswered',
    actor_label: 'other-claude@box1',
    reason: 'Does not manage DNS',
  };
  assert.match(R.formatProjectAlertSummary(disputeAlert, tEn), /Dispute unanswered for over 7 days.*Does not manage DNS/);
  assert.match(R.formatProjectAlertSummary(disputeAlert, tFr), /Contestation sans suite depuis plus de 7 jours.*Does not manage DNS/);
});

test('measuredPresenceRows and projectMachines expose collector-measured data', () => {
  assert.deepEqual(R.measuredPresenceRows(null), []);
  assert.deepEqual(R.measuredPresenceRows({ systemd_units: [], timers: [] }), []);

  const measured = {
    systemd_units: ['alpha.service'],
    timers: ['alpha-sync.timer'],
    k3s_namespaces: [],
    ports: ['8141'],
    domains: ['alpha.example.org'],
    measured_at: '2026-11-30T10:00:00Z',
    measured_by: 'box1',
  };
  assert.deepEqual(R.measuredPresenceRows(measured), [
    { kind: 'systemd_units', values: ['alpha.service'] },
    { kind: 'timers', values: ['alpha-sync.timer'] },
    { kind: 'ports', values: ['8141'] },
    { kind: 'domains', values: ['alpha.example.org'] },
  ]);

  const proj = {
    id: 1,
    presences: [
      { machine: 'box1', path: '/srv/alpha', role: 'prod', archived_at: null, measured },
      { machine: 'box2', path: '/work/alpha', role: 'dev', archived_at: null, measured: null },
    ],
  };
  const entries = R.projectMachines(proj, []);
  assert.equal(entries.length, 2);
  assert.deepEqual(entries[0].measured, measured);
  assert.equal(entries[1].measured, null);
});

test('sortRepositoriesByActivity prioritizes active high-activity projects', () => {
  const items = [
    { id: 1, display_name: 'a/dormant', status: 'active', activity_score: 0 },
    { id: 2, display_name: 'z/hot', status: 'active', activity_score: 48 },
    { id: 3, display_name: 'm/archived-hot', status: 'archived', activity_score: 100 },
    { id: 4, display_name: 'b/warm', status: 'active', activity_score: 12 },
  ];
  assert.deepEqual(
    R.sortRepositoriesByActivity(items).map((x) => x.id),
    [2, 4, 1, 3],
  );
});

test('cardMachines reports online and offline presences with online first', () => {
  const repo = {
    id: 1,
    presences: [
      { machine: 'laptop', path: '/home/u/app', archived_at: null, machine_online: false },
      { machine: 'server1', path: '/srv/app', archived_at: null, machine_online: true },
      { machine: 'oldbox', path: '/old/app', archived_at: '2026-11-01T00:00:00Z', machine_online: false },
      { machine: 'fallback-host', path: '/opt/app', archived_at: null },
    ],
  };
  const hosts = [{ machine: 'fallback-host', connector: { alive: true } }];
  assert.deepEqual(
    R.cardMachines(repo, hosts).map((m) => [m.machine, m.online]),
    [['fallback-host', true], ['server1', true], ['laptop', false]],
  );
});

test('formatActivitySummary and machine search work in FR and EN', () => {
  const tnFr = (base, n) => I.translate('fr', `${base}_${n <= 1 ? 'one' : 'many'}`, { n });
  const tnEn = (base, n) => I.translate('en', `${base}_${n === 1 ? 'one' : 'many'}`, { n });
  const repo = {
    activity: { live_sessions: 2, recent_sessions: 5, open_threads: 1, recent_threads: 3 },
  };
  assert.equal(R.formatActivitySummary(repo, tnFr), '2 sessions en cours · 1 fil ouvert');
  assert.equal(R.formatActivitySummary(repo, tnEn), '2 live sessions · 1 open thread');
  assert.equal(R.formatActivitySummary({ activity: {} }, tnEn), '');

  const withHosts = [
    { id: 1, display_name: 'u/a', status: 'active', activity_score: 5, presences: [{ machine: 'laptop', archived_at: null }] },
    { id: 2, display_name: 'u/b', status: 'active', activity_score: 20, presences: [{ machine: 'server1', archived_at: null }] },
  ];
  assert.deepEqual(R.filterRepositories(withHosts, 'all', 'laptop').map((x) => x.id), [1]);
  assert.deepEqual(R.filterRepositories(withHosts, 'all', '').map((x) => x.id), [2, 1]);
});

test('mergeWhoHandlesResults ranks who-handles hits first with match metadata', () => {
  const items = [
    { id: 1, display_name: 'u/proxy', status: 'active', activity_score: 5, sheet: { mission: 'HTTPS proxy' } },
    { id: 2, display_name: 'u/app', status: 'active', activity_score: 50, sheet: { mission: 'App' } },
    { id: 3, display_name: 'u/other', status: 'active', activity_score: 10, presences: [{ machine: 'proxy-box', archived_at: null }] },
  ];
  const wh = {
    topic: 'proxy',
    results: [
      { repository_id: 1, match_kind: 'handles', score: 25, referred_by: [] },
      { repository_id: 2, match_kind: 'referred', score: 12, referred_by: ['u/proxy'] },
    ],
  };
  const merged = R.mergeWhoHandlesResults(items, wh, 'all', 'proxy');
  assert.deepEqual(merged.map((x) => x.id), [1, 2, 3]);
  assert.equal(merged[0]._match.kind, 'handles');
  assert.deepEqual(merged[1]._match.referred_by, ['u/proxy']);
  assert.equal(merged[2]._match, undefined);
});

test('projectLaunchPrefill selects online machine and repository basename', () => {
  const repo = {
    id: 1,
    display_name: 'personal/alpha',
    presences: [
      { machine: 'laptop', path: '/home/u/alpha', archived_at: null, machine_online: false },
      { machine: 'server1', path: '/srv/alpha', archived_at: null, machine_online: true },
    ],
  };
  const hosts = [
    {
      machine: 'server1',
      connector: { alive: true },
      repositories: [{ key: '/srv/alpha', path: '/srv/alpha', name: 'alpha-repo' }],
    },
  ];
  assert.deepEqual(R.projectLaunchPrefill(repo, hosts), {
    depotInitial: 'alpha-repo',
    machineInitiale: 'server1',
  });
  assert.deepEqual(R.projectLaunchPrefill({ display_name: 'personal/beta', presences: [] }, []), {
    depotInitial: 'beta',
    machineInitiale: '',
  });
});

test('serviceStateTone and serviceExposureSummary classify states and dangerous gaps', () => {
  assert.equal(R.serviceStateTone('published'), 'live');
  assert.equal(R.serviceStateTone('withdrawn'), 'warn');
  assert.equal(R.serviceStateTone('draft'), 'muted');

  const unmeasured = R.serviceExposureSummary({ id: 1, exposure: null });
  assert.equal(unmeasured.measured, false);
  assert.equal(unmeasured.dangerous, false);

  const dangerous = R.serviceExposureSummary({
    id: 2,
    exposure: { public: true, auth_required: false, bind_scope: 'public' },
    exposure_audit: { dangerous_gap: true, summary: 'Public without auth' },
  });
  assert.equal(dangerous.measured, true);
  assert.equal(dangerous.dangerous, true);
  assert.equal(dangerous.scope, 'public');
  assert.equal(dangerous.summary, 'Public without auth');

  const safe = R.serviceExposureSummary({
    id: 3,
    exposure: { public: false, auth_required: true, bind_scope: 'lan' },
    exposure_audit: { dangerous_gap: false, summary: 'Consistent' },
  });
  assert.equal(safe.measured, true);
  assert.equal(safe.dangerous, false);
  assert.equal(safe.scope, 'lan');
});

test('activeMandate and revokedMandates classify active and historical repository mandates', () => {
  assert.equal(R.activeMandate(null), null);
  assert.equal(R.activeMandate({ id: 1, mandate: null }), null);
  assert.equal(R.activeMandate({ id: 1, mandate: { scope: 'Ops', active: false } }), null);

  const active = {
    id: 10,
    scope: 'Routine maintenance and deployments.',
    exceptions: 'Check before irreversible actions.',
    granted_at: '2026-12-01T10:00:00Z',
    granted_by: 'owner',
    active: true,
  };
  const revoked = {
    id: 9,
    scope: 'Old scope.',
    exceptions: '',
    granted_at: '2026-11-01T10:00:00Z',
    granted_by: 'owner',
    revoked_at: '2026-12-01T10:00:00Z',
    revoked_by: 'owner',
    active: false,
  };
  const repo = { id: 1, mandate: active, mandate_history: [active, revoked] };
  assert.deepEqual(R.activeMandate(repo), active);
  assert.deepEqual(R.revokedMandates(repo), [revoked]);

  const tFr = (k, v) => I.translate('fr', k, v);
  const tEn = (k, v) => I.translate('en', k, v);
  assert.equal(tFr('repos.mandate_title'), 'Mandat de dépôt');
  assert.equal(tEn('repos.mandate_title'), 'Repository mandate');
});

test('cardShortHeading keeps the name before the tagline', () => {
  const card = (title) => ({ display_name: 'pro/acme/x', sheet: { title } });
  assert.equal(R.cardShortHeading(card('Source Matrix — Data analysis platform by AI agents')), 'Source Matrix');
  assert.equal(R.cardShortHeading(card('Nexus: personal orchestrator')), 'Nexus');
  assert.equal(R.cardShortHeading(card('Tactique')), 'Tactique');
  assert.equal(R.cardShortHeading(card('Half-Life tools')), 'Half-Life tools');
  assert.equal(R.cardShortHeading({ display_name: 'perso/agora' }), 'perso/agora');
  assert.equal(R.cardShortHeading(null), '');
});
