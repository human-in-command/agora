import { describe, it } from 'node:test';
import assert from 'node:assert/strict';

import { classifyEvent, eventRendering } from '../../web/js/events-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

describe('spawn_refused and enriched launch_failed rendering', () => {
  const sampleData = {
    kind: 'spawn_refused',
    role: 'Reviewer',
    machine: 'workstation',
    tool: 'codex',
    model: 'gpt-6-luna',
    reason: 'model gpt-6-luna is not in tool codex catalog on machine workstation',
    target_thread_id: 101,
    origin_thread_id: 202,
  };

  it('renders event === "spawn_refused" clearly in English', () => {
    setAppLanguage('en');
    const msg = { kind: 'system', event: 'spawn_refused', event_data: sampleData };
    const rendered = eventRendering(msg);
    assert.equal(rendered.famille, 'echec');
    assert.equal(rendered.ton, 'warn');
    assert.equal(rendered.qui, null);
    assert.equal(
      rendered.texte,
      'Spawn refused for "Reviewer" on workstation (codex/gpt-6-luna): model gpt-6-luna is not in tool codex catalog on machine workstation',
    );

    const classified = classifyEvent(msg);
    assert.equal(classified.niveau, 'alerte');
    assert.equal(classified.action, 'Spawn refused for "Reviewer" on workstation (codex/gpt-6-luna)');
    assert.equal(classified.sousTitre, sampleData.reason);
  });

  it('renders event === "spawn_refused" clearly in French', () => {
    setAppLanguage('fr');
    const msg = { kind: 'system', event: 'spawn_refused', event_data: sampleData };
    const rendered = eventRendering(msg);
    assert.equal(rendered.famille, 'echec');
    assert.equal(rendered.ton, 'warn');
    assert.equal(rendered.qui, null);
    assert.equal(
      rendered.texte,
      'Lancement refusé pour « Reviewer » sur workstation (codex/gpt-6-luna) : model gpt-6-luna is not in tool codex catalog on machine workstation',
    );

    const classified = classifyEvent(msg);
    assert.equal(classified.niveau, 'alerte');
    assert.equal(classified.action, 'Lancement refusé pour « Reviewer » sur workstation (codex/gpt-6-luna)');
    assert.equal(classified.sousTitre, sampleData.reason);
  });

  it('renders enriched launch_failed (kind: "spawn_refused") identically in EN and FR', () => {
    const msg = { kind: 'system', event: 'launch_failed', event_data: sampleData };

    setAppLanguage('en');
    const en = eventRendering(msg);
    assert.match(en.texte, /^Spawn refused for "Reviewer" on workstation \(codex\/gpt-6-luna\): /);

    setAppLanguage('fr');
    const fr = eventRendering(msg);
    assert.match(fr.texte, /^Lancement refusé pour « Reviewer » sur workstation \(codex\/gpt-6-luna\) : /);
  });

  it('handles missing optional role/model fields gracefully', () => {
    setAppLanguage('en');
    const msg = {
      kind: 'system',
      event: 'spawn_refused',
      event_data: { machine: 'worker-1', tool: 'claude-code', reason: 'quota exhausted' },
    };
    const rendered = eventRendering(msg);
    assert.equal(rendered.texte, 'Spawn refused on worker-1 (claude-code): quota exhausted');

    setAppLanguage('fr');
    const renderedFr = eventRendering(msg);
    assert.equal(renderedFr.texte, 'Lancement refusé sur worker-1 (claude-code) : quota exhausted');
  });
});
