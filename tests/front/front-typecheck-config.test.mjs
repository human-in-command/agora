/*
 * Odea — front-typecheck-config.test.mjs: guards the zero-bundler JSDoc typecheck itself.
 * The type contracts live in tests/front/types/, never in web/; the checked modules opt in
 * with `// @ts-check` so the rest of the plain ES modules stay untyped until migrated.
 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync, readdirSync, statSync } from 'node:fs';
import { dirname, join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../../', import.meta.url));
const TSCONFIG = join(ROOT, 'tests', 'front', 'tsconfig.check.json');
const WEB = join(ROOT, 'web');

test('tsconfig.check.json is valid JSON with a no-emit, JS-checking setup', () => {
  const config = JSON.parse(readFileSync(TSCONFIG, 'utf8'));
  assert.equal(config.compilerOptions.noEmit, true);
  assert.equal(config.compilerOptions.allowJs, true);
  assert.equal(config.compilerOptions.checkJs, false);
  assert.ok(Array.isArray(config.files) && config.files.length > 0);
});

test('every file listed in tsconfig.check.json exists on disk', () => {
  const config = JSON.parse(readFileSync(TSCONFIG, 'utf8'));
  for (const file of config.files) {
    assert.ok(existsSync(join(dirname(TSCONFIG), file)), `${file} listed in tsconfig.check.json is missing`);
  }
});

test('the progressive ratchet covers at least the sixty-six migrated pure modules', () => {
  const config = JSON.parse(readFileSync(TSCONFIG, 'utf8'));
  const expected = [
    'web/js/filter-bar-pure.js',
    'web/js/quota-forecast-pure.js',
    'web/js/plan-metering-core-pure.js',
    'web/js/sessions-usage-pure.js',
    'web/js/usage-investigation-pure.js',
    'web/js/usage-billing-pure.js',
    'web/js/warm-hibernate-pure.js',
    'web/js/admin-conduct-pure.js',
    'web/js/admin-commands-pure.js',
    'web/js/machines-list-pure.js',
    'web/js/machines-pending-pure.js',
    'web/js/tool-capabilities-pure.js',
    'web/js/tool-sheet-pure.js',
    'web/js/usage-cache-pure.js',
    'web/js/account-quota-pure.js',
    'web/js/auto-handoff-pure.js',
    'web/js/handoff-events-pure.js',
    'web/js/handoff-pure.js',
    'web/js/levels-panel-pure.js',
    'web/js/model-pure.js',
    'web/js/session-actions-pure.js',
    'web/js/sessions-gauges-pure.js',
    'web/js/subscriptions-view-pure.js',
    'web/js/wakeups-display-pure.js',
    'web/js/access-pure.js',
    'web/js/agent-address-pure.js',
    'web/js/agent-name-pure.js',
    'web/js/anchor-pure.js',
    'web/js/change-pure.js',
    'web/js/departure-pure.js',
    'web/js/documents-screen-pure.js',
    'web/js/download-pure.js',
    'web/js/first-day-pure.js',
    'web/js/formats-pure.js',
    'web/js/gateway-pure.js',
    'web/js/goal-pure.js',
    'web/js/guest-presence-pure.js',
    'web/js/human-presence-pure.js',
    'web/js/logins-pure.js',
    'web/js/machine-connect-pure.js',
    'web/js/mounting-pure.js',
    'web/js/neighborhood-pure.js',
    'web/js/startup-pure.js',
    'web/js/reconnect-pure.js',
    'web/js/paths-pure.js',
    'web/js/network-waves-pure.js',
    'web/js/network-cockpit-pure.js',
    'web/js/question-bubble-pure.js',
    'web/js/network-filter-pure.js',
    'web/js/passkeys-pure.js',
    'web/js/quote-pure.js',
    'web/js/shortcuts-pure.js',
    'web/js/one-to-one-thread-pure.js',
    'web/js/people-pure.js',
    'web/js/secret-pure.js',
    'web/js/poll-pure.js',
    'web/js/sse-pure.js',
    'web/js/thread-sections-pure.js',
    'web/js/permission-pure.js',
    'web/js/theme-pure.js',
    'web/js/machines-board-pure.js',
    'web/js/summary-flip-pure.js',
    'web/js/reactions-pure.js',
    'web/js/machines-view-pure.js',
    'web/js/markdown-pure.js',
    'web/js/admin-console-pure.js',
  ];
  const filesFromRoot = config.files.map((f) => relative(ROOT, resolve(dirname(TSCONFIG), f)).replace(/\\/g, '/'));
  for (const file of expected) {
    assert.ok(filesFromRoot.includes(file), `${file} must stay in tsconfig.check.json files`);
  }
  assert.ok(config.files.filter((f) => f.endsWith('.js')).length >= expected.length,
    'the ratchet only grows: list every module ever migrated');
});

test('every JS file listed in tsconfig.check.json opts in with // @ts-check', () => {
  const config = JSON.parse(readFileSync(TSCONFIG, 'utf8'));
  for (const file of config.files.filter((f) => f.endsWith('.js'))) {
    const head = readFileSync(join(dirname(TSCONFIG), file), 'utf8').split('\n').slice(0, 25).join('\n');
    assert.ok(head.includes('// @ts-check'), `${file} must carry // @ts-check near its top`);
  }
});

test('web/ holds no package.json, node_modules, nor .d.ts files', () => {
  const walk = (dir) => readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    return statSync(path).isDirectory() ? walk(path) : [path];
  });
  const files = walk(WEB);
  for (const path of files) {
    assert.ok(!path.endsWith('/package.json') && !path.endsWith('package.json'), `no package.json in web/: ${path}`);
    assert.ok(!path.includes(`${join(WEB, 'node_modules')}/`), `no node_modules in web/: ${path}`);
    assert.ok(!path.endsWith('.d.ts'), `no .d.ts in web/: ${path}`);
  }
});
