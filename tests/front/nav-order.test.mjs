/*
 * Odea — nav-order.test.mjs: the Admin tab must sit rightmost of the desktop top nav.
 * File-reading checks only (no DOM): index.html ships Admin as the last tab before
 * #plus-btn, and app-chrome.js inserts the Machines tab just before Admin.
 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../../', import.meta.url));

test('index.html: the Admin tab is the last one before #plus-btn in the top nav', () => {
  const html = readFileSync(`${ROOT}web/index.html`, 'utf8');
  const nav = html.match(/<nav class="nav"[\s\S]*?<\/nav>/);
  assert.ok(nav, 'top nav found in index.html');
  const tabs = [...nav[0].matchAll(/<button class="tab[^"]*"([^>]*)>/g)].map((m) => m[1]);
  const adminIdx = tabs.findIndex((attrs) => attrs.includes('data-view="admin"'));
  const plusIdx = tabs.findIndex((attrs) => attrs.includes('id="plus-btn"'));
  assert.ok(adminIdx >= 0, 'Admin tab present in the top nav');
  assert.ok(plusIdx >= 0, '#plus-btn present in the top nav');
  assert.ok(tabs.slice(adminIdx + 1).every((attrs) => attrs.includes('id="plus-btn"')
    || attrs.includes('id="menu-btn-bottom"')), 'no screen tab after Admin');
  assert.ok(plusIdx > adminIdx, '#plus-btn comes after Admin');
});

test('app-chrome.js: the Machines tab is inserted before the Admin tab, not before #plus-btn', () => {
  const js = readFileSync(`${ROOT}web/js/app-chrome.js`, 'utf8');
  const insert = js.match(/nav\.insertBefore[\s\S]*?\$\('\.tab\[data-view="admin"\]', nav\) \|\| \$\('#plus-btn', nav\)/);
  assert.ok(insert, "Machines insert target is $('.tab[data-view=\"admin\"]', nav) || $('#plus-btn', nav)");
});

test('plans-header.css: at >= 1200px the Admin tab order is strictly greater than Machines', () => {
  const css = readFileSync(`${ROOT}web/css/plans-header.css`, 'utf8');
  const wide = css.match(/@media \(min-width: 1200px\) \{[\s\S]*?\n\}/);
  assert.ok(wide, 'min-width 1200px block found in plans-header.css');
  const orderOf = (view) => {
    const m = wide[0].match(new RegExp(`\\.top \\.nav \\.tab\\[data-view="${view}"\\] \\{\\s*order: (\\d+)`));
    return m ? Number(m[1]) : 0;
  };
  assert.ok(orderOf('admin') > orderOf('postes'), 'Admin order must be strictly greater than Machines order');
});
