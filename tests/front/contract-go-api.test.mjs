import test from 'node:test';
import assert from 'node:assert/strict';

import { eventRendering } from '../../web/js/events-pure.js';
import { threadLineSign } from '../../web/js/documents-pure.js';
import { handoffNoteItem } from '../../web/js/handoff-pure.js';
import { tags as autoHandoffTags } from '../../web/js/auto-handoff-pure.js';

test('Go handoff invited event renders cleanly without undefined', () => {
  const m = {
    id: 1001,
    kind: 'system',
    event: 'invited',
    event_data: {
      par: 'relais',
      by: 'handoff',
      handoff_id: 852,
      releve: 'claude-code@host-a#new34',
      invited: 'claude-code@host-a#new34',
      ancienne: 'claude-code@host-a#old12',
      predecessor: 'claude-code@host-a#old12',
      declencheur: 'auto',
      trigger: 'auto',
    },
    content: 'handoff: claude-code@host-a#old12 handed over to claude-code@host-a#new34',
  };
  const r = eventRendering(m);
  assert.ok(r && r.texte, 'expected rendered text');
  assert.ok(!r.texte.includes('undefined'), `unexpected undefined in ${r.texte}`);
  assert.equal(r.qui, 'claude-code', 'an unnamed session goes by its agent, not its code');
});

test('threadLineSign recognizes canonical English read/decide natures', () => {
  const readSign = threadLineSign({ event: 'document', event_data: { nature: 'read', fichiers: 2 } });
  const decideSign = threadLineSign({ event: 'document', event_data: { nature: 'decide', fichiers: 0 } });
  assert.notEqual(readSign, decideSign);
  assert.equal(readSign, threadLineSign({ event: 'document', event_data: { nature: 'lire' } }));
  assert.equal(decideSign, threadLineSign({ event: 'document', event_data: { nature: 'trancher' } }));
});

test('handoffNoteItem and autoHandoffTags work with Go session handoff payload', () => {
  const session = {
    id: 42,
    handoff: {
      id: 852,
      state: 'handoff_note',
      has_note: true,
      trigger: 'auto',
    },
  };
  const item = handoffNoteItem(session);
  assert.ok(item, 'expected handoffNoteItem to be enabled when has_note=true');
  const tags = autoHandoffTags(session);
  assert.ok(Array.isArray(tags) && tags.length > 0, 'expected auto-handoff tag when trigger=auto');
});
