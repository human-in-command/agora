import assert from 'node:assert/strict';
import { test } from 'node:test';

import { classifyEvent, eventRendering } from '../../web/js/events-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

function handoffMsg(data) {
  return { kind: 'system', event: 'invited', event_data: { par: 'relais', by: 'handoff', handoff_id: 42, ...data } };
}

test('note_deposited stage renders classic and hibernated lines in FR and EN as discreet Level 3 pills', () => {
  setAppLanguage('fr');
  const classicFr = eventRendering(handoffMsg({
    stage: 'note_deposited',
    ancienne: 'agora-gemini@workstation#PO Odea',
    declencheur: 'auto',
    contexte: 410000,
    seuil: 400000,
  }));
  assert.equal(classicFr.famille, 'fil');
  assert.equal(classicFr.ton, null);
  assert.equal(classicFr.qui, 'PO Odea');
  assert.equal(classicFr.texte, 'PO Odea a déposé sa passation · relève automatique, 410 k > 400 k');
  assert.equal(classifyEvent(handoffMsg({ stage: 'note_deposited', ancienne: 'agora-gemini@workstation#PO Odea' })), null);

  const hibFr = eventRendering(handoffMsg({
    stage: 'note_deposited',
    hibernated: true,
    ancienne: 'agora-gemini@workstation#Veilleur',
  }));
  assert.equal(hibFr.qui, 'Veilleur');
  assert.equal(hibFr.texte, 'Veilleur a déposé sa passation · veille automatique, réveil automatique au prochain message');

  setAppLanguage('en');
  const hibEn = eventRendering(handoffMsg({
    stage: 'note_deposited',
    hibernated: true,
    ancienne: 'agora-gemini@workstation#Watcher',
  }));
  assert.equal(hibEn.qui, 'Watcher');
  assert.equal(hibEn.texte, 'Watcher deposited its handoff note · automatic hibernation, woken automatically by the next message');
  setAppLanguage('fr');
});

test('launch_requested stage renders in FR and EN with optional tool/model changes and qui=null', () => {
  setAppLanguage('fr');
  const rFr = eventRendering(handoffMsg({
    stage: 'launch_requested',
    ancienne: 'agora-gemini@workstation#Veilleur',
    changes: { tool: ['claude-code', 'gemini'] },
  }));
  assert.equal(rFr.famille, 'arrivee');
  assert.equal(rFr.ton, null);
  assert.equal(rFr.qui, null);
  assert.equal(rFr.texte, 'Relève lancée pour Veilleur · outil claude-code → gemini');
  assert.equal(classifyEvent(handoffMsg({ stage: 'launch_requested', ancienne: 'agora-gemini@workstation#Veilleur' })), null);

  setAppLanguage('en');
  const rEn = eventRendering(handoffMsg({
    stage: 'launch_requested',
    ancienne: 'agora-gemini@workstation#Watcher',
  }));
  assert.equal(rEn.qui, null);
  assert.equal(rEn.texte, 'Successor launched for Watcher');
  setAppLanguage('fr');
});
