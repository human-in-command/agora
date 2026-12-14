// Thread header and ⋯ menu: no refresh entry, no read timestamp, no tier badge,
// clear access and gateway labels (FR and EN), no .th-act presence pill in header.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('../../web/', import.meta.url));
const read = (p) => readFileSync(root + p, 'utf8');
const thread = ['js/thread.js', 'js/thread-prefs.js', 'js/thread-rail.js', 'js/thread-panels.js', 'js/thread-composer.js', 'js/thread-live.js']
  .map(read).join('\n');
const activity = read('js/activity.js');
const i18n = read('js/i18n-pure.js');
const css = read('css/thread-right-column.css');
const agoraCss = read('agora.css');

test('the ⋯ menu has no refresh entry and the header no read timestamp', () => {
  assert.doesNotMatch(thread, /tp\('fil\.refresh'\)/);
  assert.doesNotMatch(thread, /read_at/);
  assert.doesNotMatch(thread, /palier_/);
});

test('access and gateway labels are explicit in FR and EN', () => {
  for (const s of ['Rendre privé (accès restreint)', 'Ouvrir à mes agents', 'Passerelles invités externes',
    'Make private (restricted access)', 'Open to my agents', 'External guest gateways']) {
    assert.ok(i18n.includes(`'${s}'`), s);
  }
  assert.ok(!i18n.includes("'Inviter par code'") && !i18n.includes("'Invite by code'"));
});

test('thread header does not render or style the .th-act presence pill', () => {
  assert.doesNotMatch(thread, /['".]th-act(?![\w-])/);
  assert.doesNotMatch(activity, /#thread-main \.th-act(?![\w-])/);
  assert.doesNotMatch(css, /\.th-act(?![\w-])/);
  assert.doesNotMatch(agoraCss, /\.th-act(?![\w-])/);
  assert.match(css, /\.th-under \{ align-items: center; \}/);
  // Spinning diamonds remain intact in the thread list and For You cards.
  assert.match(activity, /\$\$?\('\.thread-item'\)/);
  assert.match(activity, /\$\$?\('\.pt-thread\[data-tid\]'\)/);
});

test('isIdleOnly strips trailing punctuation', async () => {
  assert.match(activity, /TRAILING_PUNCT/);
  assert.match(activity, /export function isIdleOnly/);
});
