// Integration contracts for Front P0.2 fixes that span the static shell and DOM modules.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../../', import.meta.url));
const read = (path) => readFileSync(`${ROOT}${path}`, 'utf8');

test('Projects is translated and reachable from the mobile More menu', () => {
  const html = read('web/index.html');
  const css = read('web/odea.css');
  const i18n = read('web/js/i18n.js');
  const screens = read('web/js/screens-pure.js');
  assert.match(html, /id="plus-pop"[\s\S]*?data-view="depots"/);
  assert.match(screens, /id:\s*'depots'[\s\S]*?titleKey:\s*'nav\.depots'/);
  assert.match(i18n, /from '\.\/screens-pure\.js'/);
  const repositoriesCss = read('web/css/repositories.css');
  assert.match(repositoriesCss, /:is\(\.top \.nav \.tab, \.more-item\)\[data-view="depots"\]/);
  assert.match(css, /\.top \.nav \.tab:is\([^)]*\[data-view="depots"\]/);
});

test('Options stays in the header without responsive DOM relocation', () => {
  const app = read('web/js/app.js') + '\n' + read('web/js/app-chrome.js');
  const css = read('web/odea.css');
  assert.doesNotMatch(app, /placeMenu|SCREEN_LARGE/);
  assert.match(css, /@media \(min-width: 641px\) \{[\s\S]*?\.top > \.menu-wrap \{ flex: none; \}/);
});

test('header widgets redraw on language changes', () => {
  assert.match(read('web/js/auto-handoff.js'), /addEventListener\('odea:lang',[\s\S]{0,100}render\(true\)/);
  const activity = read('web/js/activity.js');
  assert.match(activity, /addEventListener\('odea:lang',[\s\S]{0,100}if \(lastTop\) renderTop\(\)/);
  assert.match(activity, /if \(!pop\.hidden\) fillPop\(pop/);
});

test('sessions prune tab filters, preserve action-strip focus and paginate ended rows', () => {
  const sessions = ['web/js/sessions.js', 'web/js/sessions-cards.js', 'web/js/sessions-tables.js']
    .map(read).join('\n');
  assert.match(sessions, /tab === 'hibernees' \? dimensions\.filter\(\(d\) => d\.key !== 'context' && d\.key !== 'end'\)/);
  assert.match(sessions, /pruneTabFilters\(v === 'hibernees' \? groups\.hibernated : v === 'terminees' \? groups\.ended : groups\.open\)/);
  assert.match(sessions, /const ENDED_PAGE = 50/);
  assert.match(sessions, /existingDock\.contains\(stripEl\)/);
  assert.match(sessions, /const nextDock = hasDock \? h\('div', \{ class: 'ss-dock' \}, stripEl, sb\)/);
  assert.match(sessions, /navigate\(`\/sessions\$\{location\.hash\}`/);
  assert.match(sessions, /tn\('ss\.plus_more', remainder\)/);
});
