// Pure unit tests for the deck/document end-of-review bar (GH #415):
// - Main button is "Send and file away" on wide (1440 px) and narrow (390 px) layouts, keeping pending count
// - Secondary menu holds "Send (wait for a round)" then "Send and discuss"
// - Tooltips in FR and EN state whether the deck/document is filed, and "Send and discuss" states it stays open
// - Wiring in decks-screen.js and odea.css

import { deckScreenSource } from './decks-screen-source.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { fileURLToPath } from 'node:url';

import { setAppLanguage } from '../../web/js/i18n-pure.js';
import {
  reviewBarLabels,
  reviewBarPrimaryLabel,
  reviewBarEndActions,
} from '../../web/js/decks-pure.js';

const WEB_ROOT = fileURLToPath(new URL('../../web/', import.meta.url));

function withLang(lang, fn) {
  setAppLanguage(lang);
  try {
    fn();
  } finally {
    setAppLanguage('fr');
  }
}

test('reviewBarPrimaryLabel appends pending count only when positive', () => {
  assert.equal(reviewBarPrimaryLabel('Envoyer et ranger', 0), 'Envoyer et ranger');
  assert.equal(reviewBarPrimaryLabel('Envoyer et ranger', -2), 'Envoyer et ranger');
  assert.equal(reviewBarPrimaryLabel('Envoyer et ranger', 4), 'Envoyer et ranger · 4');
  assert.equal(reviewBarPrimaryLabel('Send and file away', 1), 'Send and file away · 1');
});

test('reviewBarEndActions exposes Send and file away as main action and the three ways in order on 1440 px and 390 px', () => {
  for (const [layout, expectedLayout, expectedControls, includesGen] of [
    [1440, 'wide', ['meta', 'general_remark', 'more', 'primary'], false],
    ['wide', 'wide', ['meta', 'general_remark', 'more', 'primary'], false],
    ['bureau', 'wide', ['meta', 'general_remark', 'more', 'primary'], false],
    [390, 'narrow', ['more', 'primary'], true],
    ['narrow', 'narrow', ['more', 'primary'], true],
    ['mobile', 'narrow', ['more', 'primary'], true],
  ]) {
    withLang('fr', () => {
      const bar = reviewBarEndActions({ nature: 'decide' }, { pendingCount: 3, layout });
      assert.equal(bar.layout, expectedLayout);
      assert.deepEqual(bar.barControls, expectedControls);
      assert.equal(bar.secondaryMenu.includesGeneralRemark, includesGen);

      assert.equal(bar.primary.action, 'validate');
      assert.equal(bar.primary.files, true);
      assert.equal(bar.primary.staysOpen, false);
      assert.equal(bar.primary.baseLabel, 'Envoyer et ranger');
      assert.equal(bar.primary.label, 'Envoyer et ranger · 3');

      assert.deepEqual(
        bar.secondaryMenu.items.map((x) => x.action),
        ['send', 'discuss'],
      );
      assert.deepEqual(
        bar.secondaryMenu.items.map((x) => x.label),
        ['Envoyer (attendre un tour)', 'Envoyer et en discuter'],
      );
      assert.deepEqual(
        bar.secondaryMenu.items.map((x) => x.files),
        [false, false],
      );
      assert.deepEqual(
        bar.secondaryMenu.items.map((x) => x.staysOpen),
        [true, true],
      );

      assert.deepEqual(
        bar.ways.map((x) => x.action),
        ['validate', 'send', 'discuss'],
      );
    });

    withLang('en', () => {
      const bar = reviewBarEndActions({ nature: 'decide' }, { pendingCount: 2, layout });
      assert.equal(bar.layout, expectedLayout);
      assert.equal(bar.primary.action, 'validate');
      assert.equal(bar.primary.baseLabel, 'Send and file away');
      assert.equal(bar.primary.label, 'Send and file away · 2');
      assert.deepEqual(
        bar.secondaryMenu.items.map((x) => x.label),
        ['Send (wait for a round)', 'Send and discuss'],
      );
      assert.deepEqual(
        bar.ways.map((x) => x.action),
        ['validate', 'send', 'discuss'],
      );
    });
  }
});

test('review bar tooltips state whether the deck or document is filed and that Send and discuss keeps it open (FR/EN)', () => {
  withLang('fr', () => {
    const deck = reviewBarLabels({ nature: 'decide' });
    assert.equal(deck.finishLabel, 'Envoyer et ranger');
    assert.equal(deck.sendLabel, 'Envoyer (attendre un tour)');
    assert.equal(deck.discussLabel, 'Envoyer et en discuter');
    assert.match(deck.finishTip, /range l’assemblage/i);
    assert.match(deck.sendTip, /sans le ranger/i);
    assert.match(deck.discussTip, /sans ranger l’assemblage/i);
    assert.match(deck.discussTip, /reste ouvert/i);

    const doc = reviewBarLabels({ nature: 'read' });
    assert.match(doc.finishTip, /range le document/i);
    assert.match(doc.sendTip, /sans le ranger/i);
    assert.match(doc.discussTip, /sans ranger le document/i);
    assert.match(doc.discussTip, /reste ouvert/i);
    assert.doesNotMatch(doc.discussTip, /assemblage/i);
  });

  withLang('en', () => {
    const deck = reviewBarLabels({ nature: 'decide' });
    assert.equal(deck.finishLabel, 'Send and file away');
    assert.equal(deck.sendLabel, 'Send (wait for a round)');
    assert.equal(deck.discussLabel, 'Send and discuss');
    assert.match(deck.finishTip, /files the review deck/i);
    assert.match(deck.sendTip, /without filing it/i);
    assert.match(deck.discussTip, /without filing the review deck/i);
    assert.match(deck.discussTip, /stays open/i);

    const doc = reviewBarLabels({ nature: 'read' });
    assert.match(doc.finishTip, /files the document/i);
    assert.match(doc.sendTip, /without filing it/i);
    assert.match(doc.discussTip, /without filing the document/i);
    assert.match(doc.discussTip, /stays open/i);
    assert.doesNotMatch(doc.discussTip, /review deck/i);
  });
});

test('decks-screen.js and odea.css wire the main button and secondary menu for wide and narrow layouts', () => {
  const screenSrc = deckScreenSource()   // the screen and the factories cut out of it;
  const cssSrc = [WEB_ROOT + 'odea.css', WEB_ROOT + 'css/decks-margin.css']
    .map((p) => fs.readFileSync(p, 'utf8')).join('\n');

  assert.match(screenSrc, /reviewBarEndActions\(/);
  assert.match(screenSrc, /reviewBarPrimaryLabel\(/);
  assert.match(screenSrc, /class: 'trv-review-menu'/);
  assert.match(screenSrc, /'aria-haspopup': 'menu'/);
  assert.match(screenSrc, /onClickReviewMore/);
  assert.match(screenSrc, /if \(local\.reviewMore && ev\.key === 'Escape'\)/);

  // Secondary menu trigger stays visible on desktop too (no blanket display: none).
  assert.doesNotMatch(cssSrc, /^\.trv-review-more\s*\{\s*display:\s*none;\s*\}/m);
  assert.match(cssSrc, /\.trv-review-menu\s*\{/);
  assert.match(cssSrc, /\.trv\[data-mode="mobile"\] \.trv-review-menu\s*\{/);
  assert.match(cssSrc, /\.trv-review-finish\.primary/);
});
