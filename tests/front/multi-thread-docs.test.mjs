// Pure unit tests for multi-thread live documents (#37):
// - documents-pure.js helpers (detachPath, isAttachedDocument, isEffectiveReadOnly,
//   attachedThreadsList, attachedThreadsCount, attachedThreadsBadge, originThreadInfo)
// - all-documents-pure.js line() badge projection and lineSignature()
// - events-pure.js attach / attach read-only / detach system pills (EN & FR)

import { describe, it, afterEach } from 'node:test';
import assert from 'node:assert/strict';

import { setAppLanguage } from '../../web/js/i18n-pure.js';
import {
  detachPath,
  isAttachedDocument,
  isEffectiveReadOnly,
  attachedThreadsList,
  attachedThreadsCount,
  attachedThreadsBadge,
  originThreadInfo,
} from '../../web/js/documents-pure.js';
import { line, lineSignature } from '../../web/js/all-documents-pure.js';
import { eventRendering } from '../../web/js/events-pure.js';

describe('multi-thread documents pure helpers', () => {
  afterEach(() => setAppLanguage('fr'));

  it('builds the UI detach path', () => {
    assert.equal(detachPath(42, 12), '/api/v3/ui/threads/42/decks/12/detach');
  });

  it('distinguishes origin vs attached documents and read-only states', () => {
    const origin = { id: 12, thread_id: 10, origin_thread_id: 10, is_origin: true, access_mode: 'edit' };
    assert.equal(isAttachedDocument(origin), false);
    assert.equal(isEffectiveReadOnly(origin), false);
    assert.equal(originThreadInfo(origin), null);

    const attachedEdit = {
      id: 12,
      thread_id: 42,
      origin_thread_id: 10,
      origin_thread_subject: 'Architecture',
      is_origin: false,
      access_mode: 'edit',
      effective_access_mode: 'edit',
    };
    assert.equal(isAttachedDocument(attachedEdit), true);
    assert.equal(isEffectiveReadOnly(attachedEdit), false);
    setAppLanguage('en');
    const info = originThreadInfo(attachedEdit);
    assert.deepEqual(info, {
      id: 10,
      subject: 'Architecture',
      href: '/threads/10',
      label: 'Origin: #10 Architecture',
      shortLabel: 'Origin: #10',
      readonly: false,
    });

    const attachedRO = { ...attachedEdit, access_mode: 'read', effective_access_mode: 'read' };
    assert.equal(isEffectiveReadOnly(attachedRO), true);
    assert.equal(originThreadInfo(attachedRO).readonly, true);

    const attachedGuestOrigin = { ...attachedEdit, origin_has_active_gateway: true };
    assert.equal(isEffectiveReadOnly(attachedGuestOrigin), true);
  });

  it('computes +N threads badge in EN and FR without counting the origin link', () => {
    const doc = {
      id: 12,
      thread_id: 10,
      is_origin: true,
      attached_count: 2,
      attached_threads: [
        { thread_id: 10, thread_subject: 'Origin', is_origin: true, access_mode: 'edit' },
        { thread_id: 42, thread_subject: 'Sub-agent', is_origin: false, access_mode: 'edit' },
        { thread_id: 43, thread_subject: 'Review', is_origin: false, access_mode: 'read' },
      ],
    };

    assert.equal(attachedThreadsList(doc).length, 2);
    assert.equal(attachedThreadsCount(doc), 2);

    setAppLanguage('en');
    const enBadge = attachedThreadsBadge(doc);
    assert.equal(enBadge.label, '+2 threads');
    assert.equal(enBadge.cls, 'shared');
    assert.match(enBadge.title, /Shared in: #42 Sub-agent, #43 Review \(Read-only\)/);

    setAppLanguage('fr');
    const frBadge = attachedThreadsBadge({ ...doc, attached_count: 1, attached_threads: [doc.attached_threads[1]] });
    assert.equal(frBadge.label, '+1 fil');
    assert.match(frBadge.title, /Partagé dans : #42 Sub-agent/);

    assert.equal(attachedThreadsBadge({ id: 9, attached_count: 0, attached_threads: [] }), null);
  });

  it('projects attachedBadge onto all-documents line() and invalidates lineSignature()', () => {
    setAppLanguage('en');
    const baseItem = {
      id: 12,
      thread_id: 10,
      thread_subject: 'Origin Thread',
      title: 'Shared Spec',
      nature: 'read',
      state: 'open',
      activity_at: '2026-12-08T12:00:00Z',
      created_at: '2026-12-08T10:00:00Z',
      attached_count: 0,
      attached_threads: [],
    };
    const l0 = line(baseItem, new Date('2026-12-08T12:05:00Z'));
    assert.equal(l0.attachedBadge, null);
    assert.equal(l0.attachedCount, 0);

    const l2 = line({ ...baseItem, attached_count: 2 }, new Date('2026-12-08T12:05:00Z'));
    assert.equal(l2.attachedBadge.label, '+2 threads');
    assert.equal(l2.attachedCount, 2);
    assert.notEqual(lineSignature(l0, 'fil', false, false), lineSignature(l2, 'fil', false, false));
  });

  it('formats attach, read-only attach, and detach document system events in EN and FR', () => {
    const mk = (eventData) => ({ id: 1, kind: 'system', event: 'document', event_data: eventData, content: '' });

    setAppLanguage('en');
    assert.equal(
      eventRendering(mk({ action: 'attach', qui: 'Clara', titre: 'Spec', origin_thread_id: 10, effective_access_mode: 'edit' })).texte,
      'Clara attached “Spec” (from thread #10)',
    );
    assert.equal(
      eventRendering(mk({ action: 'attach', qui: 'Clara', titre: 'Spec', origin_thread_id: 10, effective_access_mode: 'read' })).texte,
      'Clara attached “Spec” read-only (from thread #10)',
    );
    assert.equal(
      eventRendering(mk({ action: 'detach', qui: 'Clara', titre: 'Spec', origin_thread_id: 10 })).texte,
      'Clara detached “Spec” from this thread',
    );

    setAppLanguage('fr');
    assert.equal(
      eventRendering(mk({ action: 'attach', qui: 'Clara', titre: 'Spec', origin_thread_id: 10, effective_access_mode: 'edit' })).texte,
      'Clara a rattaché « Spec » (depuis le fil #10)',
    );
    assert.equal(
      eventRendering(mk({ action: 'attach', qui: 'Clara', titre: 'Spec', origin_thread_id: 10, effective_access_mode: 'read' })).texte,
      'Clara a rattaché « Spec » en lecture seule (depuis le fil #10)',
    );
    assert.equal(
      eventRendering(mk({ action: 'detach', qui: 'Clara', titre: 'Spec', origin_thread_id: 10 })).texte,
      'Clara a détaché « Spec » de ce fil',
    );
  });
});
