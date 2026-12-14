// Unit tests for the visible selection of a question option on a "For You" card.
// Tapping an option must answer with more than a recoloring: the letter key of a
// single choice becomes a filled check, the edge and the fill go solid, the tap pops
// (unless reduced motion is asked), and the resting recommendation stays a quiet
// hint that never wears the colors of a selection — in every palette.
//
// COMMAND (from the repository root): node --test tests/front/for-you-option-selection.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { fileURLToPath } from 'node:url';

const staticPath = (rel) => fileURLToPath(new URL(`../../web/${rel}`, import.meta.url));
const forYouSrc = ['js/for-you.js', 'js/for-you-stack.js']
  .map((rel) => fs.readFileSync(staticPath(rel), 'utf8')).join('\n');
const cssSrc = ['css/for-you.css', 'css/palette-editorial.css', 'agora.css']
  .map((rel) => fs.readFileSync(staticPath(rel), 'utf8')).join('\n');

test('for-you.js: a single choice turns the option key into a check, and back into its letter', () => {
  // The state classes: "chosen" for the single choice, "checked" for the "several
  // choices" ticks.
  assert.match(forYouSrc, /bt\.classList\.toggle\('chosen', chosenOne\)/);
  assert.match(forYouSrc, /bt\.classList\.toggle\('checked', multi && b\.checked\)/);

  // The key swap: check while chosen, letter again otherwise (the letter names the
  // "Send B" button, it comes back as soon as the choice moves or cancels).
  assert.match(forYouSrc, /key\.textContent = chosenOne \? '✓' : String\.fromCharCode\(65 \+ i\)/);

  // Multi keeps its letters: the swap only happens for the single choice.
  assert.match(forYouSrc, /const chosenOne = !multi && b\.checked;/);

  // Every option is a toggle: its press state is announced in both modes.
  assert.match(forYouSrc, /bt\.setAttribute\('aria-pressed', String\(b\.checked\)\);/);
});

test('agora.css: the resting recommendation is a hint, not a half-selection', () => {
  // No accent halo on the recommended option at rest, and only a thin accent edge.
  const reco = cssSrc.match(/\.pt-copt\.reco \{[^}]*\}/)[0];
  assert.match(reco, /rgba\(var\(--accent-rgb\),\.42\)/);
  assert.match(reco, /box-shadow: none/);
  assert.doesNotMatch(reco, /0 0 24px/);

  // The recommended key stays outlined: filling it is reserved for the selection.
  const recoKey = cssSrc.match(/\.pt-copt\.reco \.pt-k \{[^}]*\}/)[0];
  assert.match(recoKey, /background: transparent/);
  assert.match(recoKey, /color: var\(--accent\)/);

  // The recommendation stays labeled by its badge, not by selection colors.
  assert.match(cssSrc, /\.pt-advice \{/);
});

test('agora.css: the chosen option is solid — full edge, inner ring, filled key', () => {
  const chosen = cssSrc.match(/\.pt-copt\.chosen \{[^}]*\}/)[0];
  assert.match(chosen, /border-color: var\(--accent-2\)/);
  assert.match(chosen, /rgba\(var\(--accent-2-rgb\),\.16\)/);
  assert.match(chosen, /box-shadow: inset 0 0 0 1px var\(--accent-2\)/);

  const chosenKey = cssSrc.match(/\.pt-copt\.chosen \.pt-k \{[^}]*\}/)[0];
  assert.match(chosenKey, /background: var\(--accent-2\)/);
  assert.match(chosenKey, /color: var\(--on-accent\)/);
  assert.match(chosenKey, /border-color: transparent/);

  // The "several choices" tick: the same solid treatment around its check glyph.
  const checked = cssSrc.match(/\.pt-copt\.checked \{[^}]*\}/)[0];
  assert.match(checked, /border-color: var\(--accent\)/);
  assert.match(checked, /box-shadow: inset 0 0 0 1px var\(--accent\)/);
  assert.match(cssSrc, /\.pt-card\.multi \.pt-copt\.checked::after \{ content: '✓';[^}]*background: var\(--accent\); \}/);
});

test('agora.css: the tap pops, and reduced motion keeps the state without the motion', () => {
  assert.match(cssSrc, /@keyframes pt-opt-pop \{/);
  assert.match(cssSrc, /\.pt-copt\.chosen \.pt-k, \.pt-card\.multi \.pt-copt\.checked::after \{\s*animation: pt-opt-pop/);
  assert.match(cssSrc, /\.pt-copt\.chosen \{ animation: pt-opt-flash-single \.32s ease-out; \}/);
  assert.match(cssSrc, /\.pt-copt\.checked \{ animation: pt-opt-flash-multi \.32s ease-out; \}/);

  const guard = cssSrc.match(/@media \(prefers-reduced-motion: reduce\)\s*\{\s*\.pt-copt\.chosen[^}]*\{ animation: none; \}/);
  assert.ok(guard, 'a reduced-motion block must silence the option animations');
});

test('agora.css: the selection stays solid in every palette, recommended included', () => {
  // Palettes re-edge or rim the options higher up (Forge and Obsidian left bars,
  // Editorial gold key); the reinforcement rules must come after all of them.
  assert.ok(cssSrc.includes(':root .pt-card .pt-copt.chosen { border-color: var(--accent-2);'));
  assert.ok(cssSrc.includes(':root .pt-card .pt-copt.checked { border-color: var(--accent);'));
  assert.ok(
    cssSrc.lastIndexOf(':root .pt-card .pt-copt.chosen') > cssSrc.indexOf('[data-palette="editorial"] .pt-copt.reco'),
    'the reinforcement rules must sit after the Editorial palette section to win the cascade',
  );

  // Editorial dark rims every option and gilds the recommended key: the check and
  // the solid selection win over the rim.
  assert.match(cssSrc, /#app \.pt-copt\.chosen \{ border-color: var\(--accent-2\);/);
  assert.match(cssSrc, /#app \.pt-copt\.chosen \.pt-k \{ background: var\(--accent-2\);/);
  assert.match(cssSrc, /#app \.pt-copt\.checked \{ border-color: var\(--accent\);/);
});
