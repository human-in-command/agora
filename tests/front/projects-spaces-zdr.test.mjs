// Wave 3b: the unused "Default" space is hidden, and project spaces are visually
// separated from ZDR/compliance marks on the Projects screen.
// COMMAND: node --test tests/front/projects-spaces-zdr.test.mjs
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import {
  visibleSpaces,
  spacePills,
  spaceChoices,
  nextProjectSpaces,
} from '../../web/js/context-filter-pure.js';

const REPOS_JS = readFileSync(new URL('../../web/js/repositories.js', import.meta.url), 'utf8');
const REPOS_CSS = readFileSync(new URL('../../web/css/repositories.css', import.meta.url), 'utf8');
const PURE_JS = readFileSync(new URL('../../web/js/context-filter-pure.js', import.meta.url), 'utf8');

// Line count matching Python splitlines(): a trailing newline does not
// produce an extra empty line (same rule as tests/front/architecture.test.mjs).
function lineCount(content) {
  if (content === '') return 0;
  return content.split(/\r?\n/).length - (content.endsWith('\n') ? 1 : 0);
}

// The source of a top-level function: from its declaration to its closing
// brace at the start of a line (the first such line after the declaration).
function functionSource(src, name) {
  const start = src.indexOf(`function ${name}(`);
  assert.notEqual(start, -1, `${name} must be declared`);
  const end = src.indexOf('\n}\n', start);
  assert.notEqual(end, -1, `${name} must close`);
  return src.slice(start, end + 3);
}

const UNUSED_DEFAULT_SPACES = [
  { key: 'default', label: 'Default', is_default: true, project_count: 0 },
  { key: 'work', label: 'Pro', is_default: false, project_count: 5 },
  { key: 'personal', label: 'Perso', is_default: false, project_count: 2 },
];

const USED_DEFAULT_SPACES = [
  { key: 'default', label: 'Default', is_default: true, project_count: 1 },
  { key: 'work', label: 'Pro', is_default: false, project_count: 5 },
];

const NO_COUNT_SPACES = [
  { key: 'default', label: 'Default', is_default: true },
  { key: 'work', label: 'Pro', is_default: false },
];

const ONLY_DEFAULT_SPACES = [
  { key: 'default', label: 'Default', is_default: true, project_count: 0 },
];

const keysOf = (spaces) => spaces.map((s) => s.key);

test('visibleSpaces hides the unused default space when another space exists', () => {
  assert.deepEqual(keysOf(visibleSpaces(UNUSED_DEFAULT_SPACES)), ['work', 'personal']);
  // A non-default space with no project is never hidden: only the default is.
  const withEmptyOther = [
    { key: 'default', label: 'Default', is_default: true, project_count: 0 },
    { key: 'labo', label: 'Labo', is_default: false, project_count: 0 },
  ];
  assert.deepEqual(keysOf(visibleSpaces(withEmptyOther)), ['labo']);
});

test('visibleSpaces keeps the default when it carries a project or is kept explicitly', () => {
  assert.deepEqual(keysOf(visibleSpaces(USED_DEFAULT_SPACES)), ['default', 'work']);
  assert.deepEqual(
    keysOf(visibleSpaces(UNUSED_DEFAULT_SPACES, ['default'])),
    ['default', 'work', 'personal'],
  );
});

test('visibleSpaces never reads a missing project_count as unused, and never hides the only space', () => {
  assert.deepEqual(keysOf(visibleSpaces(NO_COUNT_SPACES)), ['default', 'work']);
  assert.deepEqual(keysOf(visibleSpaces(ONLY_DEFAULT_SPACES)), ['default']);
  assert.deepEqual(visibleSpaces(null), []);
  assert.deepEqual(visibleSpaces(undefined), []);
  assert.deepEqual(visibleSpaces([]), []);
});

test('spacePills hides the unused default unless the project carries it', () => {
  const pills = spacePills([], false, UNUSED_DEFAULT_SPACES, 'en');
  assert.deepEqual(pills.map((p) => p.key), ['work', 'personal', 'all']);
  assert.equal(pills.find((p) => p.isAll).label, 'All');

  const attached = spacePills(['default'], false, UNUSED_DEFAULT_SPACES, 'en');
  assert.deepEqual(attached.map((p) => p.key), ['default', 'work', 'personal', 'all']);
  assert.equal(attached.find((p) => p.key === 'default').on, true);

  const usedDefault = spacePills([], false, USED_DEFAULT_SPACES, 'en');
  assert.deepEqual(usedDefault.map((p) => p.key), ['default', 'work', 'all']);
});

test('spaceChoices hides the unused default from the header menu unless it is the active mode', () => {
  const all = spaceChoices({ mode: 'all' }, UNUSED_DEFAULT_SPACES, 'en');
  assert.deepEqual(all.map((c) => c.mode), ['all', 'work', 'personal']);
  assert.equal(all[0].on, true);

  const active = spaceChoices({ mode: 'default' }, UNUSED_DEFAULT_SPACES, 'en');
  assert.deepEqual(active.map((c) => c.mode), ['all', 'default', 'work', 'personal']);
  assert.equal(active.find((c) => c.mode === 'default').on, true);
  assert.equal(active[0].on, false);

  const used = spaceChoices({ mode: 'all' }, USED_DEFAULT_SPACES, 'en');
  assert.deepEqual(used.map((c) => c.mode), ['all', 'default', 'work']);
});

test('nextProjectSpaces falls back to the first visible non-default space when "All" is turned off', () => {
  // Unused default: the first visible non-default space takes its place.
  assert.deepEqual(nextProjectSpaces([], true, 'all', UNUSED_DEFAULT_SPACES), {
    spaces: ['work'],
    all_spaces: false,
  });
  // Used default (project_count 1): the historical behavior is preserved.
  assert.deepEqual(nextProjectSpaces([], true, 'all', USED_DEFAULT_SPACES), {
    spaces: ['default'],
    all_spaces: false,
  });
  // Missing count is never read as unused.
  assert.deepEqual(nextProjectSpaces([], true, 'all', NO_COUNT_SPACES), {
    spaces: ['default'],
    all_spaces: false,
  });
  // The default is the only space: it stays, nothing is hidden.
  assert.deepEqual(nextProjectSpaces([], true, 'all', ONLY_DEFAULT_SPACES), {
    spaces: ['default'],
    all_spaces: false,
  });
  // The other transitions are unchanged.
  assert.deepEqual(nextProjectSpaces(['work'], false, 'all', UNUSED_DEFAULT_SPACES), {
    spaces: [],
    all_spaces: true,
  });
  assert.deepEqual(nextProjectSpaces([], true, 'work', UNUSED_DEFAULT_SPACES), {
    spaces: ['work'],
    all_spaces: false,
  });
});

test('the Projects controls render spaces and compliance as two separate aria groups', () => {
  const controls = functionSource(REPOS_JS, 'renderContextTags');
  assert.match(controls, /'rp-card-controls'/, 'one controls container');
  // Group 1: project spaces only.
  assert.match(controls, /'rp-ctx-tags', role: 'group', 'aria-label': contextLabels\(\)\.tag_group/);
  assert.match(controls, /'rp-ctx-pill'/);
  // Group 2: compliance/ZDR marks, labelled by the ZDR badge.
  assert.match(controls, /'rp-policy-tags', role: 'group', 'aria-label': tp\('repos\.zdr_badge'\)/);
  assert.match(controls, /renderClientZdrSwitch\(repo\)/);
  assert.match(controls, /renderMarkSwitch\(repo, 'no_supervised'\)/);
  // The compliance switches are built outside the spaces group node: the spaces
  // group's own call carries no switch, and the switches come after it.
  const spacesGroupAt = controls.indexOf("'rp-ctx-tags'");
  const policyGroupAt = controls.indexOf("'rp-policy-tags'");
  const zdrSwitchAt = controls.indexOf('renderClientZdrSwitch(repo)');
  assert.ok(spacesGroupAt !== -1 && policyGroupAt !== -1 && zdrSwitchAt !== -1);
  assert.ok(spacesGroupAt < policyGroupAt, 'the spaces group comes first');
  const spacesGroupSrc = controls.slice(spacesGroupAt, controls.indexOf('p.label)))', spacesGroupAt));
  assert.doesNotMatch(spacesGroupSrc, /renderClientZdrSwitch|renderMarkSwitch/);
  assert.ok(zdrSwitchAt > spacesGroupAt, 'the ZDR switch is built outside the spaces group');
  // The mark buttons carry the policy pill class, never the space pill class.
  const mark = functionSource(REPOS_JS, 'renderMarkSwitch');
  assert.match(mark, /'rp-policy-pill'/);
  assert.doesNotMatch(mark, /'rp-ctx-pill'/);
});

test('repositories.css keeps every new Projects colour on theme tokens', () => {
  // Same hardcoded-colour scan as tests/front/theme.test.mjs, scoped to this sheet:
  // no hex literal, no numeric rgb()/hsl() (rgba(var(--*-rgb), ...) is a token).
  assert.doesNotMatch(REPOS_CSS, /#[0-9a-fA-F]{3,8}\b/);
  assert.doesNotMatch(REPOS_CSS, /\b(?:rgba?|hsla?)\(\s*[\d.]/);
  // Spaces: accent tint; ZDR/compliance: warn tint; mono for the compliance marks.
  assert.match(REPOS_CSS, /\.rp-ctx-label \{[^}]*font-family: var\(--sans\)/);
  assert.match(REPOS_CSS, /\.rp-ctx-label \{[^}]*rgba\(var\(--accent-rgb\)/);
  assert.match(REPOS_CSS, /\.rp-zdr-pill \{[^}]*rgba\(var\(--warn-rgb\)/);
  assert.match(REPOS_CSS, /\.rp-policy-pill \{[^}]*font: 11px var\(--mono\)/);
  assert.match(REPOS_CSS, /\.rp-policy-pill \{[^}]*rgba\(var\(--warn-rgb\)/);
  assert.match(REPOS_CSS, /\.rp-card-controls \.rp-ctx-pill \{[^}]*var\(--accent\)/);
  // The separator between the two groups.
  assert.match(REPOS_CSS, /\.rp-policy-tags \{[^}]*border-left: 1px solid var\(--line\)/);
  assert.match(REPOS_CSS, /\.rp-card-controls \{/);
});

test('file size budgets hold (frozen caps from tests/front/architecture.test.mjs)', () => {
  assert.ok(lineCount(REPOS_JS) <= 1893, `repositories.js grew past 1893 lines (${lineCount(REPOS_JS)})`);
  assert.ok(lineCount(REPOS_CSS) <= 985, `repositories.css grew past 985 lines (${lineCount(REPOS_CSS)})`);
  assert.ok(lineCount(PURE_JS) <= 600, `context-filter-pure.js grew past 600 lines (${lineCount(PURE_JS)})`);
});
