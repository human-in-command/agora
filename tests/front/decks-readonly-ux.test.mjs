// Unit and regression tests for read-only deck/document UX:
// - Explicit read-only cause and localized reason (FR/EN)
// - Closed/archived thread banner state and reopen endpoint
// - Block comment bubble disabled vs read-only modal behavior (zero dead clicks)
// - Verdict button tooltip in writable vs read-only mode
// - Document vs review deck bottom bar wording (read-kind vs decide-kind)

import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { fileURLToPath } from 'node:url';

import { setAppLanguage } from '../../web/js/i18n-pure.js';
import { deckScreenSource } from './decks-screen-source.mjs';
import {
  threadReopenPath,
  isReadOnlyKind,
  readOnlyCause,
  readOnlyReason,
  threadBannerState,
  blockCommentButtonState,
  verdictButtonTitle,
  reviewBarLabels,
} from '../../web/js/decks-pure.js';

const STATIC_ROOT = fileURLToPath(new URL('../../web/js/', import.meta.url));

function withLang(lang, fn) {
  setAppLanguage(lang);
  try {
    fn();
  } finally {
    setAppLanguage('fr');
  }
}

test('readOnlyCause and readOnlyReason cover all five read-only causes in FR and EN', () => {
  assert.equal(readOnlyCause({ threadState: 'open', doc: { nature: 'decide' } }), null);
  assert.equal(readOnlyReason({ threadState: 'open', doc: { nature: 'decide' } }), '');

  assert.equal(readOnlyCause({ threadState: 'closed' }), 'thread_closed');
  assert.equal(readOnlyCause({ threadState: 'archived' }), 'thread_archived');
  assert.equal(readOnlyCause({ threadState: 'open', doc: { archived_at: '2026-12-01T10:00:00Z' } }), 'doc_archived');
  assert.equal(readOnlyCause({ threadState: 'open', isPastRound: true }), 'past_version');
  assert.equal(readOnlyCause({ threadState: 'open', block: { archived: true } }), 'block_archived');

  // Thread state takes precedence over doc/block archive and past version.
  assert.equal(
    readOnlyCause({
      threadState: 'archived',
      doc: { archived_at: '2026-12-01T10:00:00Z' },
      isPastRound: true,
      block: { archived: true },
    }),
    'thread_archived',
  );

  withLang('fr', () => {
    assert.equal(readOnlyReason({ threadState: 'closed' }), 'Fil fermé — lecture seule.');
    assert.equal(readOnlyReason({ threadState: 'archived' }), 'Fil archivé — lecture seule.');
    assert.match(readOnlyReason({ threadState: 'open', doc: { nature: 'read', archived_at: '2026-12-01T10:00:00Z' } }), /Document archivé/);
    assert.match(readOnlyReason({ threadState: 'open', doc: { nature: 'decide', archived_at: '2026-12-01T10:00:00Z' } }), /Assemblage archivé/);
    assert.equal(readOnlyReason({ threadState: 'open', isPastRound: true, selectedRound: 2 }), 'Consultation de la version 2 (lecture seule)');
    assert.equal(readOnlyReason({ threadState: 'open', isPastRound: true }), 'Ancienne version — lecture seule.');
    assert.match(readOnlyReason({ threadState: 'open', block: { archived: true } }), /Bloc archivé/);
  });

  withLang('en', () => {
    assert.equal(readOnlyReason({ threadState: 'closed' }), 'Thread closed — read-only.');
    assert.equal(readOnlyReason({ threadState: 'archived' }), 'Thread archived — read-only.');
    assert.match(readOnlyReason({ threadState: 'open', doc: { nature: 'read', archived_at: '2026-12-01T10:00:00Z' } }), /Document archived/);
    assert.match(readOnlyReason({ threadState: 'open', doc: { nature: 'decide', archived_at: '2026-12-01T10:00:00Z' } }), /Review deck archived/);
    assert.equal(readOnlyReason({ threadState: 'open', isPastRound: true, selectedRound: 2 }), 'Viewing version 2 (read-only)');
    assert.equal(readOnlyReason({ threadState: 'open', isPastRound: true }), 'Previous version — read-only.');
    assert.match(readOnlyReason({ threadState: 'open', block: { archived: true } }), /Archived block/);
  });
});

test('threadBannerState and threadReopenPath expose closed reopen action and archived read-only banner', () => {
  assert.equal(threadReopenPath(42), '/api/v3/admin/threads/42/reopen');
  assert.equal(threadBannerState(null), null);
  assert.equal(threadBannerState({ state: 'open' }), null);

  withLang('fr', () => {
    const closed = threadBannerState({ state: 'closed' });
    assert.equal(closed.state, 'closed');
    assert.equal(closed.text, 'Fil fermé — lecture seule.');
    assert.equal(closed.canReopen, true);
    assert.equal(closed.reopenLabel, 'Rouvrir le fil pour commenter');
    assert.equal(closed.reopenShortLabel, 'Rouvrir le fil');

    const archived = threadBannerState({ state: 'archived' });
    assert.equal(archived.state, 'archived');
    assert.equal(archived.text, 'Fil archivé — lecture seule.');
    assert.equal(archived.canReopen, false);
  });

  withLang('en', () => {
    const closed = threadBannerState({ state: 'closed' });
    assert.equal(closed.text, 'Thread closed — read-only.');
    assert.equal(closed.canReopen, true);
    assert.equal(closed.reopenLabel, 'Reopen thread to comment');
    assert.equal(closed.reopenShortLabel, 'Reopen thread');

    const archived = threadBannerState({ state: 'archived' });
    assert.equal(archived.text, 'Thread archived — read-only.');
    assert.equal(archived.canReopen, false);
  });
});

test('blockCommentButtonState prevents dead clicks and misleading tooltips in read-only mode', () => {
  withLang('fr', () => {
    const writable = blockCommentButtonState({ readOnlyReason: '', remarkCount: 0 });
    assert.equal(writable.disabled, false);
    assert.equal(writable.mode, 'write');
    assert.equal(writable.title, 'Écrire sur ce bloc (C)');

    const roEmpty = blockCommentButtonState({ readOnlyReason: 'Fil fermé — lecture seule.', remarkCount: 0 });
    assert.equal(roEmpty.disabled, true);
    assert.equal(roEmpty.mode, 'disabled');
    assert.equal(roEmpty.title, 'Fil fermé — lecture seule.');
    assert.notEqual(roEmpty.title, 'Écrire sur ce bloc (C)');

    const roWithRemarks = blockCommentButtonState({ readOnlyReason: 'Fil fermé — lecture seule.', remarkCount: 3 });
    assert.equal(roWithRemarks.disabled, false);
    assert.equal(roWithRemarks.mode, 'modal_readonly');
    assert.equal(roWithRemarks.title, 'Voir les remarques — Fil fermé — lecture seule.');
  });

  withLang('en', () => {
    const roEmpty = blockCommentButtonState({ readOnlyReason: 'Thread closed — read-only.', remarkCount: 0 });
    assert.equal(roEmpty.disabled, true);
    assert.equal(roEmpty.mode, 'disabled');
    assert.equal(roEmpty.title, 'Thread closed — read-only.');

    const roWithRemarks = blockCommentButtonState({ readOnlyReason: 'Thread closed — read-only.', remarkCount: 1 });
    assert.equal(roWithRemarks.disabled, false);
    assert.equal(roWithRemarks.mode, 'modal_readonly');
    assert.equal(roWithRemarks.title, 'View remarks — Thread closed — read-only.');
  });
});

test('verdictButtonTitle uses readOnlyReason when blocked and shortcut label when writable', () => {
  withLang('fr', () => {
    assert.equal(
      verdictButtonTitle({ choiceLabel: 'Retenu', shortcut: 'R', isActive: false, readOnlyReason: '' }),
      'Retenu (R)',
    );
    assert.equal(
      verdictButtonTitle({ choiceLabel: 'Retenu', shortcut: 'R', isActive: true, readOnlyReason: '' }),
      'Remettre à voir (R)',
    );
    assert.equal(
      verdictButtonTitle({ choiceLabel: 'Retenu', shortcut: 'R', isActive: false, readOnlyReason: 'Fil fermé — lecture seule.' }),
      'Fil fermé — lecture seule.',
    );
  });

  withLang('en', () => {
    assert.equal(
      verdictButtonTitle({ choiceLabel: 'Kept', shortcut: 'R', isActive: false, readOnlyReason: 'Thread closed — read-only.' }),
      'Thread closed — read-only.',
    );
  });
});

test('reviewBarLabels uses document wording for read-kind documents and deck wording for decide-kind decks', () => {
  assert.equal(isReadOnlyKind({ nature: 'read' }), true);
  assert.equal(isReadOnlyKind({ kind: 'read' }), true);
  assert.equal(isReadOnlyKind({ nature: 'decide' }), false);

  withLang('fr', () => {
    const docLabels = reviewBarLabels({ nature: 'read' });
    assert.equal(docLabels.placeholder, 'Remarque générale sur le document…');
    assert.doesNotMatch(docLabels.placeholder, /assemblage/i);
    assert.doesNotMatch(docLabels.sendTip, /assemblage|verdict/i);
    assert.match(docLabels.sendTip, /document/i);
    assert.doesNotMatch(docLabels.finishTip, /assemblage/i);
    assert.doesNotMatch(docLabels.discussTip, /assemblage/i);

    const kindReadLabels = reviewBarLabels({ kind: 'read' });
    assert.equal(kindReadLabels.placeholder, 'Remarque générale sur le document…');

    const deckLabels = reviewBarLabels({ nature: 'decide' });
    assert.equal(deckLabels.placeholder, 'Remarque générale sur l’assemblage…');
    assert.match(deckLabels.sendTip, /verdicts/i);
    assert.match(deckLabels.sendTip, /assemblage/i);
  });

  withLang('en', () => {
    const docLabels = reviewBarLabels({ nature: 'read' });
    assert.equal(docLabels.placeholder, 'General remark on the document…');
    assert.doesNotMatch(docLabels.sendTip, /verdict|review deck/i);
    assert.match(docLabels.sendTip, /document/i);

    const deckLabels = reviewBarLabels({ nature: 'decide' });
    assert.equal(deckLabels.placeholder, 'General remark on the review deck…');
    assert.match(deckLabels.sendTip, /verdicts/i);
  });
});

test('decks-screen.js and documents-screen.js wire reopen banner, read-only footer, and modal notice', () => {
  const decksSrc = deckScreenSource();   // the screen and the factories cut out of it
  const docsSrc = fs.readFileSync(STATIC_ROOT + 'documents-screen.js', 'utf8');

  assert.match(decksSrc, /threadBannerState\(/);
  assert.match(decksSrc, /threadReopenPath\(tid\)/);
  assert.match(decksSrc, /blockCommentButtonState\(/);
  assert.match(decksSrc, /verdictButtonTitle\(/);
  assert.match(decksSrc, /reviewBarLabels\(/);
  assert.match(decksSrc, /trv-bmodal-ro/);
  assert.match(decksSrc, /is-readonly/);

  assert.match(docsSrc, /threadBannerState\(/);
  assert.match(docsSrc, /threadReopenPath\(tid\)/);
});

test('only the main send-and-file button is primary sends-agent; secondary exits stay in the menu', () => {
  const src = deckScreenSource();
  const primarySigned = [...src.matchAll(/class: 'btn primary sends-agent (trv-review-\w+)'/g)].map((m) => m[1]);
  assert.deepEqual(primarySigned, ['trv-review-finish']);
  assert.match(src, /class: `btn sends-agent trv-review-menu-item \$\{item\.className\}`/);
  assert.equal(src.match(/sends-agent/g).length, 2);
});
