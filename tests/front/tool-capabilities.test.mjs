// Pure unit tests for the filterable "Tools & capabilities" view (#728, Lot 3):
// Missing only (strictly unsupported), machine filter, subject pills, tool isolation &
// lack counters, poll-free search, refresh filter reconciliation, and zero-icon/sphere guards.
// COMMAND: node --test tests/front/tool-capabilities.test.mjs
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const T = await import(STATIC + 'js/tool-sheet-pure.js');
const C = await import(STATIC + 'js/tool-capabilities-pure.js');

const host = (id, machine, installations) => ({ id, machine, sessions: [], installations });
const yes = { state: 'yes', kind: 'yes' };
const unsup = (reason = 'not supported') => ({ state: 'no', kind: 'unsupported', reason });
const unavail = (reason = 'auth expired') => ({ state: 'no', kind: 'unavailable', reason });
const na = (reason = 'headless mode') => ({ state: 'no', kind: 'not_applicable', reason });

const alpha = host(1, 'alpha', [
  { tool: 'codex', state: 'confirmed', capabilities: {
    'agora/host.session.spawn': yes,
    'agora/session.effort.set': unsup(),
    'agora/session.permission.answer': na(),
    'agora/host.models.list': unavail('not signed in on alpha'),
  } },
  { tool: 'claude-code', state: 'confirmed', capabilities: {
    'agora/host.session.spawn': yes,
    'agora/session.effort.set': yes,
    'agora/session.permission.answer': yes,
    'agora/host.models.list': yes,
  } },
]);

const beta = host(2, 'beta', [
  { tool: 'codex', state: 'confirmed', capabilities: {
    'agora/host.session.spawn': yes,
    'agora/session.effort.set': unsup(),
    'agora/host.models.list': yes,
  } },
]);

test('toolLackCounts counts only unsupported as missing, never unavailable or not_applicable', () => {
  const rows = T.compareRows(['codex', 'claude-code'], [alpha]);
  const counts = C.toolLackCounts(rows, ['codex', 'claude-code']);
  const codex = counts.find((x) => x.tool === 'codex');
  const claude = counts.find((x) => x.tool === 'claude-code');
  assert.equal(codex.missing, 1, 'only effort is unsupported');
  assert.equal(codex.unavailable, 1, 'models is unavailable, not missing');
  assert.equal(codex.yes, 1);
  assert.equal(claude.missing, 0);
  assert.equal(claude.yes, 4);
});

test('filterCapabilityRows: Missing only strictly keeps unsupported rows, supports subject, tool isolation, and accent-free search', () => {
  const rows = T.compareRows(['codex', 'claude-code'], [alpha]);
  const names = {
    launch: 'Se lance à distance',
    effort: "Change d'effort en pleine tâche",
    permission: 'Te demande ses permissions ici',
    models: 'Liste ses modèles',
  };
  const opts = { tools: ['codex', 'claude-code'], nameOf: (r) => names[r.id] || r.id };

  // Missing only: only effort (unsupported), never permission (not_applicable) or models (unavailable).
  const onlyMissing = C.filterCapabilityRows(rows, { ...C.DEFAULT_CAP_FILTERS, onlyMissing: true }, opts);
  assert.deepEqual(onlyMissing.rows.map((r) => r.id), ['effort']);
  assert.equal(onlyMissing.hasActiveFilters, true);

  // Isolating claude-code with Missing only yields 0 rows cleanly.
  const claudeMissing = C.filterCapabilityRows(rows, { ...C.DEFAULT_CAP_FILTERS, onlyMissing: true, tool: 'claude-code' }, opts);
  assert.deepEqual(claudeMissing.rows, []);
  assert.deepEqual(claudeMissing.activeTools, ['claude-code']);

  // Subject filter keeps only matching subject.
  const talk = C.filterCapabilityRows(rows, { ...C.DEFAULT_CAP_FILTERS, subject: 'talk' }, opts);
  assert.ok(talk.rows.every((r) => r.subject === 'talk'));

  // Accent- and case-insensitive search matches ability names.
  const search = C.filterCapabilityRows(rows, { ...C.DEFAULT_CAP_FILTERS, query: 'tache' }, opts);
  assert.deepEqual(search.rows.map((r) => r.id), ['effort']);
});

test('machinesForCapFilter and toolsForCapFilter scope the comparison to one selected machine', () => {
  const columns = [
    { id: 1, name: 'alpha', host: alpha },
    { id: 2, name: 'beta', host: beta },
  ];
  const toolRows = [
    { tool: 'codex', cells: new Map([[1, {}], [2, {}]]) },
    { tool: 'claude-code', cells: new Map([[1, {}]]) },
  ];

  assert.equal(C.machinesForCapFilter(columns, 'all').length, 2);
  assert.deepEqual(C.machinesForCapFilter(columns, '2').map((h) => h.machine), ['beta']);
  assert.deepEqual(C.toolsForCapFilter(toolRows, 'all'), ['codex', 'claude-code']);
  assert.deepEqual(C.toolsForCapFilter(toolRows, '2'), ['codex']);

  // On alpha alone, codex models is unavailable; across alpha+beta, beta yes wins while keeping alpha detail.
  const onAlpha = T.compareRows(['codex'], C.machinesForCapFilter(columns, '1'));
  assert.equal(onAlpha.find((r) => r.id === 'models').answers.get('codex'), 'unavailable');
  const onBeta = T.compareRows(['codex'], C.machinesForCapFilter(columns, '2'));
  assert.equal(onBeta.find((r) => r.id === 'models').answers.get('codex'), 'yes');
});

test('reconcileCapFilters preserves valid selections across refreshes and resets vanished ones', () => {
  const kept = C.reconcileCapFilters(
    { onlyMissing: true, machineId: '2', subject: 'talk', tool: 'codex', query: 'effort' },
    { machineIds: [1, 2], tools: ['codex', 'claude-code'], subjects: ['launch', 'talk'] },
  );
  assert.deepEqual(kept, { onlyMissing: true, machineId: '2', subject: 'talk', tool: 'codex', query: 'effort' });

  const pruned = C.reconcileCapFilters(
    { onlyMissing: true, machineId: '99', subject: 'more', tool: 'gone-tool', query: 'x' },
    { machineIds: [1], tools: ['codex'], subjects: ['launch', 'talk'] },
  );
  assert.deepEqual(pruned, { onlyMissing: true, machineId: 'all', subject: 'all', tool: 'all', query: 'x' });
});

test('tool-sheet.js has zero spheres, zero decorative icons, poll-free search, and What-it-does before Limits', () => {
  const src = readFileSync(STATIC + 'js/tool-sheet.js', 'utf8');
  assert.doesNotMatch(src, /machine-sphere\.js/, 'no sphere import');
  assert.doesNotMatch(src, /tool-icons\.js/, 'no decorative tool icons import');
  assert.doesNotMatch(src, /\bsvgIcon\b/, 'no decorative SVG icons');
  assert.doesNotMatch(src, /\.(?:innerHTML|outerHTML|insertAdjacentHTML)\b/, 'zero innerHTML');
  assert.match(src, /key:\s*'filter\|capabilities'[\s\S]{0,60}pollFree:\s*''/, 'capability search is poll-free');
  const bodyMatch = src.match(/const body = row \? \[([^\]]+)\]/);
  assert.ok(bodyMatch, 'toolSheet orders body sections explicitly');
  assert.ok(
    bodyMatch[1].indexOf('skillsSection') < bodyMatch[1].indexOf('limitsSection')
      && bodyMatch[1].indexOf('limitsSection') < bodyMatch[1].indexOf('unseenSection'),
    'What it does comes before Limits to know, which comes before Not seen yet',
  );
});
