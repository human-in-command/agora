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

  it('says that a spawn whose first turn failed has failed, and what to do', () => {
    const msg = { kind: 'system', event: 'launch_failed',
      event_data: { ...sampleData, model: '', state: 'failed', reason: 'Authentication required', sign_in: true } };
    setAppLanguage('en');
    assert.equal(eventRendering(msg).texte,
      'Spawn failed for "Reviewer" on workstation (codex): Authentication required. Sign in to codex on workstation again.');
    setAppLanguage('fr');
    assert.equal(eventRendering(msg).texte,
      'Lancement échoué pour « Reviewer » sur workstation (codex) : Authentication required. Reconnectez codex sur workstation.');
    assert.equal(classifyEvent(msg).sousTitre, 'Authentication required. Reconnectez codex sur workstation.');
  });

  it('says once that a session can no longer be woken, and why', () => {
    setAppLanguage('en');
    const msg = { kind: 'system', event: 'invited',
      event_data: { by: 'wake_failed', par: 'wake_failed', session: 'a@m#abcde', reason: 'exit status 1', tool: 'codex', machine: 'm', sign_in: false } };
    assert.match(eventRendering(msg).texte, /can no longer be woken, its messages wait: exit status 1$/);
    const classified = classifyEvent(msg);
    assert.equal(classified.niveau, 'alerte');
    assert.equal(classified.sousTitre, 'exit status 1');
  });

  it('writes the sentence of a tool the owner keeps out, from the code', () => {
    const msg = { kind: 'system', event: 'spawn_refused',
      event_data: { kind: 'spawn_refused', machine: 'workstation', tool: 'claude-code', reason: 'tool_to_confirm', reason_code: 'tool_to_confirm' } };
    setAppLanguage('en');
    assert.equal(eventRendering(msg).texte,
      'Spawn refused on workstation (claude-code): Tool claude-code on workstation is detected and waits for its owner’s decision: only the owner can accept it, Machines page (Use button).');
    setAppLanguage('fr');
    assert.equal(eventRendering(msg).texte,
      'Lancement refusé sur workstation (claude-code) : L’outil claude-code sur workstation est détecté et attend la décision de son propriétaire : seul le propriétaire peut l’accepter, page Machines (bouton Utiliser).');
  });

  it('writes the sentence of a tool the owner excluded, from the code', () => {
    const msg = { kind: 'system', event: 'launch_failed',
      event_data: { kind: 'spawn_refused', machine: 'workstation', tool: 'codex', reason_code: 'tool_excluded', state: 'rejected' } };
    setAppLanguage('en');
    assert.equal(eventRendering(msg).texte,
      'Spawn refused on workstation (codex): Tool codex on workstation is excluded by its owner: only the owner can include it again, Machines page (Use button).');
    setAppLanguage('fr');
    assert.equal(eventRendering(msg).texte,
      'Lancement refusé sur workstation (codex) : L’outil codex sur workstation est exclu par son propriétaire : seul le propriétaire peut le réinclure, page Machines (bouton Utiliser).');
  });

  it('shows an older connector sentence as received, without a code', () => {
    setAppLanguage('fr');
    const msg = { kind: 'system', event: 'spawn_refused',
      event_data: { kind: 'spawn_refused', machine: 'workstation', tool: 'claude-code',
        reason: "tool detected on this machine, to be confirmed by the owner in Odea's Machines view" } };
    const rendered = eventRendering(msg);
    assert.match(rendered.texte,
      /Lancement refusé sur workstation \(claude-code\) : tool detected on this machine, to be confirmed by the owner in Odea's Machines view$/);
  });
});
