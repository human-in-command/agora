import { describe, it } from 'node:test';
import assert from 'node:assert/strict';

import { eventRendering, mergeEvents } from '../../web/js/events-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

describe('the arrival line of a launched session shows why its launcher imposed a choice', () => {
  const joined = (extra = {}) => ({
    kind: 'system', event: 'joined',
    event_data: { by: 'launch', who: 'Lead', invited: 'Worker#abc', qui: 'Worker#abc', ...extra },
  });

  it('adds the launcher and the reason when there is one', () => {
    setAppLanguage('en');
    const text = eventRendering(joined({ because: 'the human asked for codex' })).texte;
    assert.match(text, /joined the thread/);
    assert.match(text, /launched by Lead/);
    assert.match(text, /“the human asked for codex”$/);
  });

  it('is the plain line without a reason', () => {
    setAppLanguage('en');
    const text = eventRendering(joined()).texte;
    assert.doesNotMatch(text, /launched by|“/);
  });

  it('keeps the reason as one line of plain text', () => {
    setAppLanguage('en');
    const text = eventRendering(joined({ because: '  msg 12 \n <b>x</b> ' })).texte;
    assert.match(text, /“msg 12 <b>x<\/b>”$/);
  });

  it('a join that is not a launch ignores it', () => {
    setAppLanguage('en');
    const m = joined({ because: 'x' });
    m.event_data.by = 'invite';
    assert.doesNotMatch(eventRendering(m).texte, /“/);
  });

  it('also ends the grouped arrival line (launch, then invitation)', () => {
    setAppLanguage('en');
    const groups = mergeEvents([
      { kind: 'system', event: 'launch', event_data: { qui: 'Lead', role: 'Worker' } },
      { kind: 'system', event: 'invited', event_data: { par: 'lancement', invite: 'Worker#abc', qui: 'Lead', because: 'asked by the human' } },
    ]);
    assert.equal(groups.length, 1);
    assert.match(groups[0].rendu.texte, /launched by Lead: “asked by the human”$/);
  });
});
