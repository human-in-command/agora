// Unit tests of "the model of each level" (web/js/subscription-models-pure.js).
//
// COMMAND (from the repository root): node --test tests/front/subscription-models.test.mjs

import assert from 'node:assert/strict';
import { beforeEach, test } from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { levelRows, levelMatrix, chooseModel, restoreLevel, subscriptionShortName, subscriptionCardId,
  subscriptionToolPair, accountToolOptions, localAccountStatus, mergeAccountDetails } from '../../web/js/subscription-models-pure.js';
import { setAppLanguage, tp } from '../../web/js/i18n-pure.js';

const m = (model, rank, default_rank, current = false, effort = '', serves_ranks = null) =>
  ({ provider: 'anthropic', tool: 'claude-code', model, effort, rank, default_rank, current,
    ...(serves_ranks ? { serves_ranks } : {}) });
const MODELS = [
  m('claude-haiku-5-5', 10, 10, true, '', [10]),
  m('claude-sonnet-5-5', 0, 20, false, '', []), // disabled: serves nothing
  m('claude-opus-5-5', 20, 30, true, 'medium', [20, 30]), // chosen for standard, keeps its default advanced
  m('claude-opus-5-5-high', 40, 40, true, 'high', [40]),
  m('claude-extra-1', 0, 0, false, '', []),
  { provider: 'google', tool: 'gemini', model: 'gemini-4-hydrogen', rank: 10, default_rank: 10, current: true, serves_ranks: [10] },
];

beforeEach(() => setAppLanguage('en'));

test('one line per level served, the others to add', () => {
  // opus chosen for standard (stored choice) keeps its default advanced level.
  const own20 = [{ tool: 'claude-code', provider: 'anthropic', rank: 20, model_id: 'claude-opus-5-5' }];
  const r = levelRows(MODELS, 'anthropic', '', own20);
  assert.deepEqual(r.rows.map((x) => [x.label, x.name, x.own]),
    [['Basic', 'Haiku 5.5', false], ['Standard', 'Opus 5.5 · medium', true], ['Advanced', 'Opus 5.5 · medium', false], ['Expert', 'Opus 5.5 · high', false]]);
  assert.deepEqual(r.missing.map((x) => [x.label, x.own]), [['Max', false]]);
  assert.deepEqual([r.options.length, r.more.length, r.others], [3, 2, 2]);
  assert.deepEqual(levelRows(null, 'anthropic').rows, []);
});

test('own is solely the stored choice, never a rank difference', () => {
  const moved = [m('claude-opus-5-5', 20, 30, true, 'medium', [20, 30])]; // rank != default_rank
  const plain = levelRows(moved, 'anthropic');
  assert.equal(plain.rows.find((x) => x.rank === 20).own, false);
  assert.equal(plain.rows.find((x) => x.rank === 30).own, false);
  const chosen = [{ tool: 'claude-code', provider: 'anthropic', rank: 20, model_id: 'claude-opus-5-5' }];
  const withChoice = levelRows(moved, 'anthropic', '', chosen);
  assert.equal(withChoice.rows.find((x) => x.rank === 20).own, true);
  assert.equal(withChoice.rows.find((x) => x.rank === 30).own, false);
  const mx = levelMatrix([{ id: 1, provider: 'anthropic', label: 'Pro' }], moved, chosen);
  assert.equal(mx.rows[1].cells[0].own, true);
  assert.equal(mx.rows[2].cells[0].own, false);
});

test('the level shows the model the choice names, even when another is current', () => {
  const models = [
    m('a-model', 10, 10, true, '', [10, 20]),
    m('b-model', 10, 10, false, '', [20]),
  ];
  const choices = [{ tool: 'claude-code', provider: 'anthropic', rank: 20, model_id: 'b-model' }];
  const rows = levelRows(models, 'anthropic', '', choices);
  assert.equal(rows.rows.find((r) => r.rank === 20).current, 'claude-code|b-model');
  assert.equal(rows.rows.find((r) => r.rank === 20).own, true);
  // without a choice, the level shows the one arbitration gives now
  assert.equal(levelRows(models, 'anthropic').rows.find((r) => r.rank === 20).current, 'claude-code|a-model');
});

test('the model shown is the one given now, not the first of its level', () => {
  const two = [m('a', 10, 10), m('b', 10, 10, true)];
  assert.equal(levelRows(two, 'anthropic').rows[0].current, 'claude-code|b');
});

test('a choice sets only its own level: one PUT item per (tool, provider, level)', () => {
  assert.deepEqual(chooseModel(MODELS, 'anthropic', 10, 'claude-code|claude-extra-1'), [
    { tool: 'claude-code', provider: 'anthropic', rank: 10, model_id: 'claude-extra-1' },
  ]);
  assert.deepEqual(chooseModel(MODELS, 'anthropic', 20, 'claude-code|claude-sonnet-5-5'), [
    { tool: 'claude-code', provider: 'anthropic', rank: 20, model_id: 'claude-sonnet-5-5' },
  ]);
  // No model at all: model_id "".
  assert.deepEqual(chooseModel(MODELS, 'anthropic', 40, ''), [
    { tool: 'claude-code', provider: 'anthropic', rank: 40, model_id: '' },
  ]);
});

test('restoring a level sends model_id null for that level only', () => {
  assert.deepEqual(restoreLevel(MODELS, 'anthropic', 20), [
    { tool: 'claude-code', provider: 'anthropic', rank: 20, model_id: null },
  ]);
  assert.deepEqual(restoreLevel(MODELS, 'anthropic', 10), [
    { tool: 'claude-code', provider: 'anthropic', rank: 10, model_id: null },
  ]);
});

test('choosing for one level leaves the other levels untouched and not "chosen by you"', () => {
  const choices = chooseModel(MODELS, 'anthropic', 20, 'claude-code|claude-sonnet-5-5');
  assert.deepEqual(choices, [{ tool: 'claude-code', provider: 'anthropic', rank: 20, model_id: 'claude-sonnet-5-5' }]);
  const rows = levelRows(MODELS, 'anthropic', '', choices);
  const basic = rows.rows.find((r) => r.rank === 10);
  assert.equal(basic.name, 'Haiku 5.5');
  assert.equal(basic.own, false);
  assert.equal(rows.rows.find((r) => r.rank === 20).own, true);
});

test('restoring one level leaves the choice on the other', () => {
  const chosen = chooseModel(MODELS, 'anthropic', 20, 'claude-code|claude-sonnet-5-5');
  const restored = restoreLevel(MODELS, 'anthropic', 30);
  assert.deepEqual(restored, [{ tool: 'claude-code', provider: 'anthropic', rank: 30, model_id: null }]);
  assert.ok(chosen.some((c) => c.rank === 20));
  assert.ok(!restored.some((c) => c.rank === 20));
});

test('the same model chosen at two levels shows on both', () => {
  const models = [
    m('claude-haiku-5-5', 10, 10, true, '', [10]),
    m('claude-sonnet-5-5', 0, 20, false, '', [20, 40]),
  ];
  const choices = [
    { tool: 'claude-code', provider: 'anthropic', rank: 20, model_id: 'claude-sonnet-5-5' },
    { tool: 'claude-code', provider: 'anthropic', rank: 40, model_id: 'claude-sonnet-5-5' },
  ];
  const rows = levelRows(models, 'anthropic', '', choices);
  assert.equal(rows.rows.find((r) => r.rank === 20).name, 'Sonnet 5.5');
  assert.equal(rows.rows.find((r) => r.rank === 40).name, 'Sonnet 5.5');
  assert.equal(rows.rows.find((r) => r.rank === 20).own, true);
  assert.equal(rows.rows.find((r) => r.rank === 40).own, true);
});

test('the module is in the offline shell', () => {
  const sw = readFileSync(fileURLToPath(new URL('../../web/pwa/sw.js', import.meta.url)), 'utf8');
  assert.ok(sw.includes("'subscription-models-pure.js'"));
});

const ACCOUNTS = [
  { id: 1, provider: 'anthropic', provider_label: 'Anthropic', label: 'Max', suspended: false },
  { id: 2, provider: 'google', provider_label: 'Google', label: 'Pro', suspended: false },
  { id: 3, provider: 'openai', provider_label: 'OpenAI', label: 'Plus', suspended: true },
  { id: 4, provider: 'zai', provider_label: 'Z.ai', label: 'Coding', suspended: false },
];

test('levelMatrix builds the 5 tiers × all subscriptions in English, flagging suspended ones', () => {
  setAppLanguage('en');
  const own20 = [{ tool: 'claude-code', provider: 'anthropic', rank: 20, model_id: 'claude-opus-5-5' }];
  const mx = levelMatrix(ACCOUNTS, MODELS, own20);
  assert.deepEqual(
    mx.columns.map((c) => [c.id, c.provider, c.label, c.cardId, c.suspended, c.manualOnly, c.inactive]),
    [
      [1, 'anthropic', 'Claude', 'sp-account-1', false, false, false],
      [2, 'google', 'Google', 'sp-account-2', false, false, false],
      [3, 'openai', 'OpenAI', 'sp-account-3', true, false, true],
      [4, 'zai', 'GLM', 'sp-account-4', false, false, false],
    ],
  );
  assert.deepEqual(
    mx.rows.map((r) => [r.key, r.label]),
    [
      ['basic', 'Basic'],
      ['standard', 'Standard'],
      ['advanced', 'Advanced'],
      ['expert', 'Expert'],
      ['max', 'Max'],
    ],
  );
  assert.deepEqual(
    mx.rows.map((r) => r.cells.map((c) => [c.text, c.empty, c.cardId])),
    [
      [['Haiku 5.5', false, 'sp-account-1'], ['Hydrogen 4', false, 'sp-account-2'], ['—', true, 'sp-account-3'], ['—', true, 'sp-account-4']],
      [['Opus 5.5 · medium', false, 'sp-account-1'], ['—', true, 'sp-account-2'], ['—', true, 'sp-account-3'], ['—', true, 'sp-account-4']],
      [['Opus 5.5 · medium', false, 'sp-account-1'], ['—', true, 'sp-account-2'], ['—', true, 'sp-account-3'], ['—', true, 'sp-account-4']],
      [['Opus 5.5 · high', false, 'sp-account-1'], ['—', true, 'sp-account-2'], ['—', true, 'sp-account-3'], ['—', true, 'sp-account-4']],
      [['—', true, 'sp-account-1'], ['—', true, 'sp-account-2'], ['—', true, 'sp-account-3'], ['—', true, 'sp-account-4']],
    ],
  );
  assert.equal(mx.rows[1].cells[0].own, true); // standard: the stored choice
  assert.equal(mx.rows[0].cells[0].own, false);
  assert.equal(mx.rows[2].cells[0].own, false); // advanced: same model, no choice there
  assert.equal(tp('abonnements.matrix_title'), 'Models by level and subscription');
  assert.equal(tp('abonnements.matrix_level'), 'Level');
  assert.equal(tp('abonnements.matrix_goto', { nom: 'Claude' }), 'Go to Claude card');
  assert.equal(tp('forfaits.suspended_tag'), 'Suspended');
  assert.equal(tp('forfaits.manual_tag'), 'Manual');
});

test('levelMatrix localizes tier labels and matrix strings in French', () => {
  setAppLanguage('fr');
  const mx = levelMatrix(ACCOUNTS, MODELS);
  assert.deepEqual(
    mx.rows.map((r) => [r.key, r.label]),
    [
      ['basic', 'Basique'],
      ['standard', 'Standard'],
      ['advanced', 'Avancé'],
      ['expert', 'Expert'],
      ['max', 'Ultime'],
    ],
  );
  assert.equal(mx.rows[1].cells[0].text, 'Opus 5.5 · medium');
  assert.equal(mx.rows[2].cells[0].text, 'Opus 5.5 · medium'); // advanced: the chosen model keeps its default level
  assert.equal(mx.rows[2].cells[0].empty, false);
  assert.equal(mx.rows[4].cells[0].text, '—');
  assert.equal(mx.rows[4].cells[0].empty, true);
  assert.equal(tp('abonnements.matrix_title'), 'Modèles par niveau et abonnement');
  assert.equal(tp('abonnements.matrix_level'), 'Niveau');
  assert.equal(tp('abonnements.matrix_goto', { nom: 'Claude' }), 'Aller à la carte Claude');
  assert.equal(tp('forfaits.suspended_tag'), 'Suspendu');
  assert.equal(tp('forfaits.manual_tag'), 'Manuel');
});

test('levelMatrix keeps suspended and manual-only accounts with their models and handles empty inputs', () => {
  setAppLanguage('en');
  assert.deepEqual(levelMatrix([], MODELS), { columns: [], rows: [] });
  assert.deepEqual(levelMatrix(null, MODELS), { columns: [], rows: [] });

  const inactiveModels = [
    { provider: 'openai', tool: 'codex', model: 'gpt-5.4-mini', effort: '', rank: 10, default_rank: 10, current: true },
    { provider: 'openai', tool: 'codex', model: 'gpt-5.4', effort: 'high', rank: 40, default_rank: 40, current: true },
    { provider: 'google', tool: 'gemini', model: 'gemini-4-hydrogen', effort: '', rank: 10, default_rank: 10, current: true },
  ];
  const inactiveAccounts = [
    { id: 9, provider: 'openai', provider_label: 'OpenAI', label: 'Plus', suspended: true },
    { id: 12, provider: 'google', provider_label: 'Google', label: 'Pro', suspended: false, manual_only: true },
  ];
  const inactiveMx = levelMatrix(inactiveAccounts, inactiveModels);
  assert.deepEqual(
    inactiveMx.columns.map((c) => [c.id, c.label, c.cardId, c.suspended, c.manualOnly, c.inactive]),
    [
      [9, 'OpenAI', 'sp-account-9', true, false, true],
      [12, 'Google', 'sp-account-12', false, true, true],
    ],
  );
  assert.equal(inactiveMx.rows[0].cells[0].empty, false);
  assert.equal(inactiveMx.rows[0].cells[0].model, 'gpt-5.4-mini');
  assert.equal(inactiveMx.rows[0].cells[0].cardId, 'sp-account-9');
  assert.equal(inactiveMx.rows[3].cells[0].empty, false);
  assert.equal(inactiveMx.rows[3].cells[0].model, 'gpt-5.4');
  assert.equal(inactiveMx.rows[3].cells[0].effort, 'high');
  assert.equal(inactiveMx.rows[0].cells[1].empty, false);
  assert.equal(inactiveMx.rows[0].cells[1].model, 'gemini-4-hydrogen');

  const multi = [
    { id: 10, provider: 'anthropic', provider_label: 'Anthropic', label: 'Team A', suspended: false },
    { id: 11, provider: 'anthropic', provider_label: 'Anthropic', label: 'Team B', suspended: false },
  ];
  const mx = levelMatrix(multi, MODELS);
  assert.deepEqual(mx.columns.map((c) => c.label), ['Claude · Team A', 'Claude · Team B']);
  assert.equal(subscriptionShortName(multi[0], multi), 'Claude · Team A');
  assert.equal(subscriptionCardId(10), 'sp-account-10');
});

test('levelMatrix includes up_to ranges with current, native, then via-up_to precedence', () => {
  const accounts = [{ id: 31, provider: 'anthropic', provider_label: 'Anthropic', label: 'Pro' }];
  const ranged = [
    { provider: 'anthropic', tool: 'claude-code', model: 'range-first', effort: '', rank: 10, default_rank: 10, up_to_rank: 30, current: false },
    { provider: 'anthropic', tool: 'claude-code', model: 'native-second', effort: '', rank: 20, default_rank: 20, up_to_rank: 0, current: false },
    { provider: 'anthropic', tool: 'claude-code', model: 'current-range', effort: 'high', rank: 10, default_rank: 10, up_to_rank: 30, current: true },
    { provider: 'anthropic', tool: 'claude-code', model: 'max-range', effort: '', rank: 40, default_rank: 40, up_to_rank: 50, current: false },
  ];
  const mx = levelMatrix(accounts, ranged);
  assert.deepEqual(mx.rows.map((r) => [r.cells[0].model, r.cells[0].viaUpTo]), [
    ['current-range', false],
    ['native-second', false],
    ['range-first', true],
    ['max-range', false],
    ['', false],
  ]);
});

test('per-level overrides and levelMatrix scope cleanly by (provider, tool)', () => {
  setAppLanguage('en');
  const scoped = [
    { provider: 'anthropic', tool: 'claude-code', model: 'claude-sonnet-5-5', effort: '', rank: 20, default_rank: 20, current: true },
    { provider: 'anthropic', tool: 'opencode', model: 'anthropic/claude-sonnet-5-5', effort: '', rank: 20, default_rank: 20, current: true },
    { provider: 'anthropic', tool: 'opencode', model: 'anthropic/claude-haiku-5-5', effort: '', rank: 10, default_rank: 10, current: true },
  ];
  const ocRows = levelRows(scoped, 'anthropic', 'opencode');
  assert.deepEqual(ocRows.rows.map((r) => [r.rank, r.current]), [
    [10, 'opencode|anthropic/claude-haiku-5-5'],
    [20, 'opencode|anthropic/claude-sonnet-5-5'],
  ]);
  assert.deepEqual(chooseModel(scoped, 'anthropic', 20, '', 'opencode'), [
    { tool: 'opencode', provider: 'anthropic', rank: 20, model_id: '' },
  ]);

  const accs = [
    { id: 20, provider: 'anthropic', provider_label: 'Anthropic', label: 'Native', preferred_tool: 'claude-code', suspended: false },
    { id: 21, provider: 'anthropic', provider_label: 'Anthropic', label: 'Via OC', preferred_tool: 'opencode', suspended: false },
  ];
  const mx = levelMatrix(accs, scoped);
  assert.deepEqual(mx.columns.map((c) => c.displayLabel), [
    'Claude · Native · Claude Code',
    'Claude · Via OC · OpenCode',
  ]);
  assert.equal(mx.rows[0].cells[0].empty, true);
  assert.equal(mx.rows[0].cells[1].empty, false);
});

test('subscriptionToolPair formats subscription · tool and avoids duplicate Cursor · Cursor', () => {
  assert.equal(subscriptionToolPair('OpenRouter', 'opencode'), 'OpenRouter · OpenCode');
  assert.equal(subscriptionToolPair('Claude', 'claude-code'), 'Claude · Claude Code');
  assert.equal(subscriptionToolPair('Cursor', 'cursor-agent'), 'Cursor');
  assert.equal(subscriptionToolPair('Claude', ''), 'Claude');
  assert.equal(subscriptionToolPair('', 'opencode'), 'OpenCode');
});

test('accountToolOptions puts Automatic first, observed tools next, then remaining CLI tools', () => {
  setAppLanguage('en');
  const opts = accountToolOptions({
    preferred_tool: 'opencode',
    machines: [{ machine: 'host-a', tools: ['gemini'] }],
    installations: [{ tool: 'claude-code' }],
  });
  assert.deepEqual(opts[0], { value: '', label: 'Automatic' });
  assert.deepEqual(opts.slice(1, 4).map((o) => o.value), ['opencode', 'gemini', 'claude-code']);
  assert.equal(new Set(opts.map((o) => o.value)).size, opts.length);
  setAppLanguage('fr');
  assert.deepEqual(accountToolOptions(null)[0], { value: '', label: 'Automatique' });
});

test('localAccountStatus counts the places of a local server once, however many tools reach it', () => {
  const reading = { tool_account_id: 7, available: true, status: 'ready', warm: true, max_slots: 2, available_slots: 1 };
  const st = localAccountStatus({
    id: 7, type: 'local', billing_tier: 'local',
    installations: ['opencode', 'pi', 'dsh'].map((tool) => ({ tool, accounts: [{ ...reading }] })),
  });
  assert.deepEqual([st.state, st.slotsUsed, st.slotsMax], ['ready', 1, 2]);
});

test('localAccountStatus computes Ready, Cold, Busy, Offline and X/Y slots in EN and FR', () => {
  assert.equal(localAccountStatus({ id: 1, type: 'subscription', billing_tier: 'paid' }), null);

  const mkLocal = (binding, activeSessions = 0) => ({
    id: 7,
    type: 'local',
    billing_tier: 'local',
    active_sessions: activeSessions,
    installations: [{ tool: 'opencode', accounts: [{ tool_account_id: 7, ...binding }] }],
  });

  setAppLanguage('en');
  const ready = localAccountStatus(mkLocal({ available: true, status: 'ready', warm: true, max_slots: 4, available_slots: 3 }));
  assert.deepEqual([ready.state, ready.label, ready.slotsText], ['ready', 'Ready', '1/4 slots']);

  const cold = localAccountStatus(mkLocal({ available: true, status: 'ready', warm: false, max_slots: 2, available_slots: 2 }));
  assert.deepEqual([cold.state, cold.label, cold.slotsText], ['cold', 'Cold', '0/2 slots']);

  const busy = localAccountStatus(mkLocal({ available: true, status: 'busy', warm: true, max_slots: 4, available_slots: 0 }));
  assert.deepEqual([busy.state, busy.label, busy.slotsText], ['busy', 'Busy', '4/4 slots']);

  // Saturated local endpoint reports available: false with status: 'busy' (GH #493).
  const busyUnavailable = localAccountStatus(mkLocal({ status: 'busy', available: false, available_slots: 0, max_slots: 1 }));
  assert.deepEqual(
    [busyUnavailable.state, busyUnavailable.label, busyUnavailable.slotsUsed, busyUnavailable.slotsMax, busyUnavailable.slotsText],
    ['busy', 'Busy', 1, 1, '1/1 slots'],
  );

  // Ready binding with 0 available slots and available: false is also saturated, not offline.
  const readySaturated = localAccountStatus(mkLocal({ status: 'ready', available: false, available_slots: 0, max_slots: 1 }));
  assert.deepEqual([readySaturated.state, readySaturated.label, readySaturated.slotsText], ['busy', 'Busy', '1/1 slots']);

  // Truly unreachable binding with status: 'offline' stays strictly offline even with 0 available slots.
  const offline = localAccountStatus(mkLocal({ status: 'offline', available: false, available_slots: 0, max_slots: 1 }));
  assert.deepEqual([offline.state, offline.label], ['offline', 'Offline']);

  // Unavailable ready binding with free slots stays offline.
  const readyUnavailable = localAccountStatus(mkLocal({ status: 'ready', available: false, available_slots: 1, max_slots: 1 }));
  assert.deepEqual([readyUnavailable.state, readyUnavailable.label], ['offline', 'Offline']);

  // Server active_sessions count marks full slots as busy even if connector omitted available_slots.
  const fullBySessions = localAccountStatus(mkLocal({ available: true, status: 'ready', warm: true, max_slots: 2 }, 2));
  assert.deepEqual([fullBySessions.state, fullBySessions.slotsText], ['busy', '2/2 slots']);

  setAppLanguage('fr');
  assert.equal(localAccountStatus(mkLocal({ available: true, status: 'ready', warm: true, max_slots: 4, available_slots: 3 })).label, 'Prêt');
  assert.equal(localAccountStatus(mkLocal({ available: true, status: 'ready', warm: false, max_slots: 2, available_slots: 2 })).label, 'À froid');
  const busyFr = localAccountStatus(mkLocal({ status: 'busy', available: false, available_slots: 0, max_slots: 1 }));
  assert.deepEqual([busyFr.state, busyFr.label, busyFr.slotsText], ['busy', 'Occupé', '1/1 slots']);
  const offlineFr = localAccountStatus(mkLocal({ status: 'offline', available: false, available_slots: 0, max_slots: 1 }));
  assert.deepEqual([offlineFr.state, offlineFr.label], ['offline', 'Hors ligne']);
});

test('mergeAccountDetails attaches multi-account opencode installation to secondary local account', () => {
  setAppLanguage('en');
  const machinesAccounts = [
    { id: 1, provider: 'opencode', label: 'OpenCode Zen', type: 'subscription', billing_tier: 'free', machines: [] },
    { id: 2, provider: 'local-llm', label: 'Local GPU', type: 'local', billing_tier: 'local', machines: [] },
  ];
  const sharedInst = {
    id: 100,
    tool: 'opencode',
    tool_account_id: 1,
    accounts: [
      { tool_account_id: 1 },
      { tool_account_id: 2, available: true, status: 'ready', warm: true, max_slots: 4, available_slots: 3 },
    ],
  };
  // Server GetUIModelSelection attaches the installation only under the primary account (id: 1);
  // the secondary local account (id: 2) arrives with installations: [].
  const detailAccounts = [
    { id: 1, active_sessions: 0, installations: [sharedInst, { ...sharedInst }] },
    { id: 2, active_sessions: 1, installations: [] },
  ];

  const merged = mergeAccountDetails(machinesAccounts, detailAccounts);
  assert.equal(merged[0].installations.length, 1);
  assert.equal(merged[1].installations.length, 1);
  assert.equal(merged[1].installations[0].id, 100);

  const st = localAccountStatus(merged[1]);
  assert.deepEqual([st.state, st.label, st.slotsText], ['ready', 'Ready', '1/4 slots']);

  const toolOpts = accountToolOptions(merged[1]);
  assert.equal(toolOpts[1].value, 'opencode');
});

// End-to-end on RECORDED real server answers (#838): the fixtures are the projected
// responses of a live preview copy (GET /api/v3/ui/model-selection/panel and the
// PUT /api/v3/ui/model-selection/levels response) after choosing
// vibe/mistral/standard = mistral-medium-3.5, then after restoring that level.
const fixture = (name) => JSON.parse(readFileSync(
  fileURLToPath(new URL(`./fixtures/${name}`, import.meta.url)), 'utf8'));

test('recorded panel after a choice: the screen shows the chosen model at its level only', () => {
  const fx = fixture('levels-panel-838-after-choice.json');
  const rows = levelRows(fx.models, 'mistral', '', fx.choices);
  const basic = rows.rows.find((r) => r.rank === 10);
  const standard = rows.rows.find((r) => r.rank === 20);
  assert.equal(basic.current, 'vibe|mistral-large-4-0');
  assert.equal(basic.own, false);
  assert.equal(standard.current, 'vibe|mistral-medium-3.5');
  assert.equal(standard.own, true);
  // the chosen model serves its default level too, but without a choice there the
  // screen shows the model arbitration gives now, not the chosen one
  assert.deepEqual(rows.rows.filter((r) => r.current === 'vibe|mistral-medium-3.5').map((r) => r.rank), [20]);
  assert.equal(rows.rows.find((r) => r.rank === 10).current, 'vibe|mistral-large-4-0');

  const mx = levelMatrix(fx.accounts, fx.models, fx.choices);
  const col = mx.columns.findIndex((c) => c.provider === 'mistral');
  assert.equal(mx.rows[0].cells[col].model, 'mistral-large-4-0');
  assert.equal(mx.rows[0].cells[col].own, false);
  assert.equal(mx.rows[1].cells[col].model, 'mistral-medium-3.5');
  assert.equal(mx.rows[1].cells[col].own, true);
});

test('recorded panel after a restore: the level is back to the default model, no star', () => {
  const fx = fixture('levels-panel-838-after-restore.json');
  assert.ok(!fx.choices.some((c) => c.provider === 'mistral'));
  const rows = levelRows(fx.models, 'mistral', '', fx.choices);
  const standard = rows.rows.find((r) => r.rank === 20);
  assert.equal(standard.current, 'vibe|mistral-large-4-0');
  assert.equal(standard.own, false);
  const mx = levelMatrix(fx.accounts, fx.models, fx.choices);
  const col = mx.columns.findIndex((c) => c.provider === 'mistral');
  assert.equal(mx.rows[1].cells[col].model, 'mistral-large-4-0');
  assert.equal(mx.rows[1].cells[col].own, false);
});

test('recorded PUT response after a choice: the server serves only the chosen model at that level', () => {
  const fx = fixture('levels-put-838-response.json');
  assert.ok(fx.choices.some((c) => c.tool === 'vibe' && c.provider === 'mistral' && c.rank === 20 && c.model_id === 'mistral-medium-3.5'));
  const vibe20 = fx.levels['20'].candidates.filter((c) => c.tool === 'vibe');
  assert.deepEqual(vibe20.map((c) => c.model_id), ['mistral-medium-3.5']);
  const large10 = fx.levels['10'].candidates.find((c) => c.model_id === 'mistral-large-4-0');
  assert.deepEqual(large10.serves_ranks, [10]);
  assert.equal(large10.selected, true);
});
