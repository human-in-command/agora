import test from 'node:test';
import assert from 'node:assert/strict';

import { goalStaleLine, canConfirmGoal, goalCardSig } from '../../web/js/goal-pure.js';
import { eventRendering } from '../../web/js/events-pure.js';
import * as I from '../../web/js/i18n-pure.js';

const tpFor = (lang) => (key, params) => {
  I.setAppLanguage(lang);
  return I.tp(key, params);
};

test('goalStaleLine formats sober FR and EN status lines with date and message count', () => {
  try {
    const staleThread = {
      goal: 'Keep one canonical goal rule',
      goal_stale: true,
      goal_date: '02/12',
      goal_messages_since: 47,
      state: 'open',
    };
    assert.equal(goalStaleLine(staleThread, tpFor('fr')), 'Non revu depuis le 02/12 (47 messages)');
    assert.equal(goalStaleLine(staleThread, tpFor('en')), 'Not reviewed since 02/12 (47 messages)');

    const oneMsg = { ...staleThread, goal_messages_since: 1 };
    assert.equal(goalStaleLine(oneMsg, tpFor('fr')), 'Non revu depuis le 02/12 (1 message)');
    assert.equal(goalStaleLine(oneMsg, tpFor('en')), 'Not reviewed since 02/12 (1 message)');

    const noCount = { goal: 'Keep it', goal_stale: true, goal_date: '02/12', state: 'open' };
    assert.equal(goalStaleLine(noCount, tpFor('fr')), 'Non revu depuis le 02/12');
    assert.equal(goalStaleLine(noCount, tpFor('en')), 'Not reviewed since 02/12');

    const fresh = { ...staleThread, goal_stale: false };
    assert.equal(goalStaleLine(fresh, tpFor('fr')), null);
    assert.equal(goalStaleLine({ goal: '', goal_stale: true }, tpFor('fr')), null);
  } finally {
    I.setAppLanguage('fr');
  }
});

test('canConfirmGoal and goalCardSig reflect staleness, count, and archive state', () => {
  const base = {
    goal: 'Ship v1',
    goal_stale: true,
    goal_date: '01/12',
    goal_messages_since: 42,
    state: 'open',
  };
  assert.equal(canConfirmGoal(base), true);
  assert.equal(canConfirmGoal({ ...base, goal_stale: false }), false);
  assert.equal(canConfirmGoal({ ...base, state: 'archived' }), false);
  assert.equal(canConfirmGoal({ ...base, goal: '' }), false);

  assert.notEqual(goalCardSig(base), goalCardSig({ ...base, goal_stale: false }));
  assert.notEqual(goalCardSig(base), goalCardSig({ ...base, goal_messages_since: 43 }));
  assert.notEqual(goalCardSig(base), goalCardSig({ ...base, goal_date: '05/12' }));
});

test('eventRendering renders goal confirmation system line in FR and EN', () => {
  try {
    const msg = {
      id: 42,
      kind: 'system',
      event: 'goal',
      event_data: { qui: 'demo-claude@box', but: 'Ship v1', confirmed: true },
    };
    I.setAppLanguage('fr');
    const fr = eventRendering(msg);
    assert.equal(fr.texte, 'demo-claude a confirmé le but : « Ship v1 »');

    I.setAppLanguage('en');
    const en = eventRendering(msg);
    assert.equal(en.texte, 'demo-claude confirmed the goal: “Ship v1”');
  } finally {
    I.setAppLanguage('fr');
  }
});
