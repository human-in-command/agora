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

describe('a launch chain: the start line says the subscription and the refusals (#1007)', () => {
  const joined = (extra = {}) => ({
    kind: 'system', event: 'joined',
    event_data: { by: 'launch', who: 'Lead', invited: 'Worker#abc', qui: 'Worker#abc', ...extra },
  });
  const refusals = [
    { provider: 'xai', label: 'Grok free', cause: 'quota exhausted' },
    { provider: 'google', cause: 'network unreachable' },
  ];

  it('appends "started with … (… refused: …)" to the arrival line', () => {
    setAppLanguage('en');
    const text = eventRendering(joined({ provider: 'openrouter', refusals })).texte;
    assert.match(text, /joined the thread/);
    assert.match(text, /started with openrouter \(Grok free refused: quota exhausted, google refused: network unreachable\)$/);
  });

  it('says it in French too', () => {
    setAppLanguage('fr');
    const text = eventRendering(joined({ provider: 'openrouter', refusals })).texte;
    assert.match(text, /démarrée avec openrouter \(Grok free a refusé : quota exhausted, google a refusé : network unreachable\)$/);
  });

  it('is the plain line without a chain', () => {
    setAppLanguage('en');
    assert.doesNotMatch(eventRendering(joined({ provider: 'openrouter' })).texte, /started with/);
    assert.doesNotMatch(eventRendering(joined({ refusals })).texte, /started with/);
  });

  it('the chain’s final failure line lists the refusals', () => {
    setAppLanguage('en');
    const msg = { kind: 'system', event: 'launch_failed', event_data: {
      kind: 'spawn_refused', state: 'failed', role: 'Builder', tool: 'openrouter', model: 'free',
      reason: 'network unreachable', refusals,
    } };
    const text = eventRendering(msg).texte;
    assert.match(text, /Spawn failed for "Builder"/);
    assert.match(text, /network unreachable\. refused before: Grok free refused: quota exhausted, google refused: network unreachable$/);
  });
});
