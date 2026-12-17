// #943 follow-up — the arrival and departure lines read to the end: the reason is the point of
// the line, so the sentence wraps instead of being cut. Every other event keeps one row with an
// ellipsis. Pure: the stylesheet only, no browser.
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const TM = fs.readFileSync(path.join(ROOT, 'web/css/thread-messages.css'), 'utf8');

test('an arrival or a departure wraps, so the reason is readable whole', () => {
  const rule = /\.msg-sys\.fam-arrivee \.msg-sys-x,\s*\n?\.msg-sys\.fam-sortie \.msg-sys-x \{([^}]*)\}/.exec(TM);
  assert.ok(rule, 'the wrapping rule for fam-arrivee and fam-sortie is missing');
  assert.match(rule[1], /white-space:\s*normal/);
  assert.match(rule[1], /overflow-wrap:\s*anywhere/);
});

test('every other event stays on one row, shortened with an ellipsis', () => {
  const base = /^\.msg-sys-x \{([^}]*)\}/m.exec(TM);
  assert.ok(base, 'the base .msg-sys-x rule is missing');
  assert.match(base[1], /white-space:\s*nowrap/);
  assert.match(base[1], /text-overflow:\s*ellipsis/);
});

test('the pill, the time and the detail keep their place', () => {
  assert.match(TM, /^\.msg-sys-pill \{/m);
  assert.match(TM, /^\.msg-sys-t \{[^}]*flex:\s*none/m);
  assert.match(TM, /^\.msg-sys-detail \{/m);
});
