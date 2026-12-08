// Pure unit tests for summary-flip-pure.js (GH #42):
// eligibility rules for long agent messages (> 1,500 chars with a summary),
// session-scoped flip state persistence, keyboard triggers, SW registration,
// CSS reduced-motion rules, and FR/EN i18n parity.

import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import {
  SUMMARY_FLIP_THRESHOLD,
  SUMMARY_FLIP_STORAGE_KEY,
  SUMMARY_FLIP_MAX_STORED,
  charLength,
  isAddressedToViewer,
  isSummaryFlipEligible,
  shouldFlipOnKey,
  createSummaryFlipStore,
} from '../../web/js/summary-flip-pure.js';
import { setAppLanguage, tp } from '../../web/js/i18n-pure.js';

const WEB = fileURLToPath(new URL('../../web/', import.meta.url));

function makeAgentMsg(overrides = {}) {
  return {
    id: 4201,
    kind: 'message',
    author: { agent_type: 'claude-code', name: 'dev-claude' },
    summary: 'Migrated the worker pool and verified backpressure.',
    content: 'a'.repeat(SUMMARY_FLIP_THRESHOLD + 1),
    ...overrides,
  };
}

function makeMemoryStorage(initial = {}) {
  const map = new Map(Object.entries(initial));
  return {
    getItem(k) { return map.has(k) ? map.get(k) : null; },
    setItem(k, v) { map.set(k, String(v)); },
    dump() { return Object.fromEntries(map.entries()); },
  };
}

describe('summary-flip-pure: charLength', () => {
  it('counts Unicode code points accurately', () => {
    assert.equal(charLength(''), 0);
    assert.equal(charLength(null), 0);
    assert.equal(charLength('abc'), 3);
    // Surrogate pair emoji counts as 1 code point (matches Go utf8.RuneCountInString)
    assert.equal(charLength('é😀a'), 3);
  });
});

describe('summary-flip-pure: isSummaryFlipEligible', () => {
  const viewer = { id: 7, login: 'operator' };

  it('accepts a normal agent message over 1,500 characters with a summary', () => {
    assert.equal(isSummaryFlipEligible(makeAgentMsg(), { viewer }), true);
  });

  it('rejects messages at or below the 1,500-character threshold', () => {
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ content: 'x'.repeat(SUMMARY_FLIP_THRESHOLD) }), { viewer }),
      false,
    );
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ content: 'Short update.' }), { viewer }),
      false,
    );
  });

  it('rejects messages without a non-empty summary', () => {
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ summary: null }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ summary: '' }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ summary: '   \n\t ' }), { viewer }), false);
  });

  it('rejects human messages even when long with a summary', () => {
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ author: { agent_type: 'human', name: 'Alex' } }), { viewer }),
      false,
    );
  });

  it('rejects questions, requests, and system messages', () => {
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ kind: 'request' }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ kind: 'system' }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ request: { open: 1 } }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ options: ['Option A'] }), { viewer }), false);
  });

  it('rejects cards addressed to the viewer', () => {
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ for_human: true }), { viewer }), false);
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ recipients: [{ user_id: 7, login: 'operator' }] }), { viewer }),
      false,
    );
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ recipients: ['operator@agora'] }), { viewer }),
      false,
    );
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ recipients: [{ agent_type: 'human' }] }), { viewer }),
      false,
    );
    // Addressed to another agent only -> still eligible
    assert.equal(
      isSummaryFlipEligible(makeAgentMsg({ recipients: [{ agent_type: 'codex', handle: 'codex@host' }] }), { viewer }),
      true,
    );
  });

  it('rejects deleted, hidden, withdrawn, secret, and local optimistic messages', () => {
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ deleted: true }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ hidden: true }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ removed_at: '2026-12-08T10:00:00Z' }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ secret: { id: 1 } }), { viewer }), false);
    assert.equal(isSummaryFlipEligible(makeAgentMsg({ _local: true }), { viewer }), false);
  });

  it('uses bodyText override when provided (e.g. carrier prefix stripped)', () => {
    const msg = makeAgentMsg({ content: 'a'.repeat(1600) });
    assert.equal(isSummaryFlipEligible(msg, { viewer, bodyText: 'short body' }), false);
    assert.equal(isSummaryFlipEligible(msg, { viewer, bodyText: 'b'.repeat(1501) }), true);
  });

  it('handles null/invalid inputs safely', () => {
    assert.equal(isSummaryFlipEligible(null), false);
    assert.equal(isSummaryFlipEligible({}), false);
    assert.equal(isAddressedToViewer(null, viewer), false);
  });
});

describe('summary-flip-pure: createSummaryFlipStore', () => {
  it('starts collapsed and toggles per message', () => {
    const storage = makeMemoryStorage();
    const store = createSummaryFlipStore(storage);
    assert.equal(store.isExpanded(101), false);
    assert.equal(store.toggle(101), true);
    assert.equal(store.isExpanded(101), true);
    assert.equal(store.isExpanded(202), false);
    assert.equal(store.toggle(101), false);
    assert.equal(store.isExpanded(101), false);
  });

  it('persists state across store instances sharing session storage', () => {
    const storage = makeMemoryStorage();
    const s1 = createSummaryFlipStore(storage);
    s1.setExpanded(500, true);
    s1.setExpanded(501, true);
    s1.setExpanded(500, false);

    const s2 = createSummaryFlipStore(storage);
    assert.equal(s2.isExpanded(500), false);
    assert.equal(s2.isExpanded(501), true);
    assert.equal(s2.size(), 1);
  });

  it('tolerates corrupt JSON and throwing storage', () => {
    const corrupt = makeMemoryStorage({ [SUMMARY_FLIP_STORAGE_KEY]: '{not-json' });
    const s1 = createSummaryFlipStore(corrupt);
    assert.equal(s1.size(), 0);
    assert.equal(s1.toggle(9), true);

    const broken = {
      getItem() { throw new Error('blocked'); },
      setItem() { throw new Error('quota'); },
    };
    const s2 = createSummaryFlipStore(broken);
    assert.equal(s2.toggle(12), true);
    assert.equal(s2.isExpanded(12), true);
  });

  it('bounds persisted entries to SUMMARY_FLIP_MAX_STORED', () => {
    const storage = makeMemoryStorage();
    const store = createSummaryFlipStore(storage);
    for (let i = 0; i < SUMMARY_FLIP_MAX_STORED + 25; i++) {
      store.setExpanded(i, true);
    }
    const saved = JSON.parse(storage.getItem(SUMMARY_FLIP_STORAGE_KEY));
    assert.equal(saved.length, SUMMARY_FLIP_MAX_STORED);
    assert.equal(saved[saved.length - 1], String(SUMMARY_FLIP_MAX_STORED + 24));
  });
});

describe('summary-flip-pure: shouldFlipOnKey', () => {
  it('accepts Enter and Space only', () => {
    assert.equal(shouldFlipOnKey('Enter'), true);
    assert.equal(shouldFlipOnKey(' '), true);
    assert.equal(shouldFlipOnKey('Escape'), false);
    assert.equal(shouldFlipOnKey('Tab'), false);
    assert.equal(shouldFlipOnKey('a'), false);
  });
});

describe('summary-flip wiring: SW, CSS, i18n', () => {
  it('registers summary-flip-pure.js in web/pwa/sw.js', () => {
    const sw = readFileSync(WEB + 'pwa/sw.js', 'utf8');
    assert.ok(sw.includes("'summary-flip-pure.js'"), 'summary-flip-pure.js must be listed in sw.js MODULES');
  });

  it('honours prefers-reduced-motion for .msg-flip in web/agora.css', () => {
    const css = readFileSync(WEB + 'agora.css', 'utf8');
    assert.ok(css.includes('.msg-flip-stage'), 'agora.css must style .msg-flip-stage');
    assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)\s*\{[^}]*\.msg-flip\.flipping-out/s);
  });

  it('provides FR and EN i18n keys for summary flip labels', () => {
    const keys = [
      'msg.summary_label',
      'msg.summary_flip_open',
      'msg.summary_flip_close',
      'msg.summary_flip_open_aria',
      'msg.summary_flip_close_aria',
    ];
    for (const lang of ['fr', 'en']) {
      setAppLanguage(lang);
      for (const k of keys) {
        const val = tp(k);
        assert.ok(val && val !== k, `${lang}: missing translation for ${k}`);
      }
    }
  });
});
