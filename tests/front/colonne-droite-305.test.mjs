import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { briefLabel, modelPill } from '../../sentinel_agora/v2/static/js/model-pure.js';
import { threadSessionItems } from '../../sentinel_agora/v2/static/js/session-actions-pure.js';
import { layerPath, refFromPath, validRef } from '../../sentinel_agora/v2/static/js/documents-screen-pure.js';
import { eventRendering } from '../../sentinel_agora/v2/static/js/events-pure.js';
import { sortActiveWakeups } from '../../sentinel_agora/v2/static/js/wakeups-display-pure.js';
import { splitThreadDecisions } from '../../sentinel_agora/v2/static/js/one-to-one-thread-pure.js';

describe('colonne de droite épurée (2 cartes utiles, 0 ligne grisée)', () => {
  it('formate proprement les identifiants de modèles Gemini sans répéter medium', () => {
    assert.equal(briefLabel('gemini-4-carbon-medium'), 'Carbon 4');
    assert.equal(briefLabel('gemini-4-neon-medium'), 'Neon 4');
    assert.equal(briefLabel('gemini-3.1-flash-lite'), 'Flash 3.1 Lite');
    assert.equal(
      modelPill('gemini-4-carbon-medium', { level: 'medium', source: 'metric' }).texte,
      'Carbon 4 · medium',
    );
  });

  it('ne garde dans itemsSessionFil que les 4 gestes utiles du fil, sans aucun item grisé', () => {
    const f = () => {};
    const s = { id: 12, code: 'xiroc', tool: 'gemini', end: { mode: 'process', via: 'lancement' } };
    const items = threadSessionItems(s, { relayer: f, renommer: f, retirer: f, terminer: f });
    const boutons = items.filter((x) => x !== '-');
    assert.equal(boutons.every((x) => !x.desactive), true);
    assert.deepEqual(
      boutons.map((x) => x.label),
      ['Passer le relais…', 'Renommer…', 'Retirer de ce fil', 'Terminer la session…'],
    );

    // A line at whole-agent level only shows "Retirer de ce fil", without greyed lines
    const itemsAgent = threadSessionItems(null, { agent: true, retirer: f });
    assert.deepEqual(itemsAgent.map((x) => x.label), ['Retirer de ce fil']);
  });

  it('route /threads/<id>/docs vers la couche plein écran des documents du fil', () => {
    assert.equal(validRef('docs'), true);
    assert.equal(layerPath(2517, 'docs'), '/threads/2517/docs');
    assert.equal(refFromPath(['threads', '2517', 'docs']), 'docs');
  });

  it('trie les réveils actifs par prochaine échéance réelle et sépare vraies décisions / journal', () => {
    const tries = sortActiveWakeups([
      { number: 25, next_at: '2026-12-08T17:00:00Z', body: 'Dentiste' },
      { number: 31, next_at: '2026-11-24T16:30:00Z', body: 'Pharmacie' },
      { number: 26, next_at: '2026-11-28T09:00:00Z', body: 'Spotify' },
    ]);
    assert.deepEqual(tries.map((r) => r.number), [31, 26, 25]);

    const part = splitThreadDecisions([
      { id: 1, kind: 'renommage', text: 'Fil renommé' },
      { id: 2, kind: 'decision', text: 'Garder 2 boutons côte à côte' },
      { id: 3, kind: 'reouverture', text: 'Fil rouvert' },
    ]);
    assert.deepEqual(part.decisions.map((d) => d.id), [2]);
    assert.deepEqual(part.historique.map((d) => d.id), [1, 3]);
  });
});

describe('pastille système discrète pour les retours envoyés au fil', () => {
  it('rend une phrase centrée concise avec résumé pour Clara', () => {
    const r = eventRendering({
      kind: 'system',
      event: 'document',
      event_data: {
        par: 'humain',
        qui: 'Clara',
        titre: 'Audit de la colonne de droite',
        document: 1069,
        fil: 2517,
        travail: true,
        retours: true,
        resume: '1 remarque',
      },
    });
    assert.equal(r.famille, 'document');
    assert.equal(r.qui, 'Clara');
    assert.equal(r.texte, 'Clara a envoyé ses retours sur « Audit de la colonne de droite » (1 remarque)');
  });
});
