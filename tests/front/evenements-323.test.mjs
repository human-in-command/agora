import test from 'node:test';
import assert from 'node:assert/strict';
import { classifyEvent, eventRendering } from '../../web/js/events-pure.js';
import { indexThreadDocuments, threadLineDocumentStatus } from '../../web/js/documents-pure.js';
import { parisDateTime } from '../../web/js/core-pure.js';

const sys = (event, event_data = {}) => ({ id: 1, kind: 'system', event, event_data, content: '' });

test('Niveau 1 (action) — fichiers ajoutés, assemblage ouvert, document déposé, nouvelle version', () => {
  const f = classifyEvent(sys('document', { qui: 'cartes-gemini@sentinel', fichiers: 3, titre: 'Plateau Grimdark' }));
  assert.equal(f.niveau, 'action');
  assert.equal(f.qui, 'cartes-gemini');
  assert.match(f.action, /3 fichiers/);
  assert.equal(f.sousTitre, 'Plateau Grimdark');

  const t = classifyEvent(sys('document', { qui: 'agora-gemini@sentinel', travail: true, titre: 'Maquettes' }));
  assert.equal(t.niveau, 'action');
  assert.equal(t.sousTitre, 'Maquettes');

  const d = classifyEvent(sys('document', { qui: 'agora-gemini@sentinel', titre: 'Étude #835' }));
  assert.equal(d.niveau, 'action');
  assert.equal(d.sousTitre, 'Étude #835');

  const v = classifyEvent(sys('document', { qui: 'agora-gemini@sentinel', version: 2, titre: 'Plan' }));
  assert.equal(v.niveau, 'action');
  assert.match(v.action, /v2/);
});

test('Niveau 2 (alerte) — crédit épuisé, échec lancement/fin, fermeture froid, invitation expirée', () => {
  const c = classifyEvent(sys('invited', {
    par: 'credit_epuise', session: 'web-portal-zcode@sentinel « Dev T-2425 »',
    provider: 'zai', provider_libelle: 'GLM Coding Plan', fenetre: '5h',
    utilisation: 100.2, remise_paris: '01:29', outil_cible: 'gemini',
  }));
  assert.equal(c.niveau, 'alerte');
  assert.match(c.action, /GLM Coding Plan/);
  assert.match(c.sousTitre, /01:29/);
  assert.equal(eventRendering(sys('invited', {
    par: 'credit_epuise', session: 'web-portal-zcode@sentinel « Dev T-2425 »',
    provider: 'zai', provider_libelle: 'GLM Coding Plan', fenetre: '5h', utilisation: 100,
  })).ton, 'warn');

  const suspended = sys('invited', { par: 'credit_epuise', session: 'worker@host#abcde', provider: 'google', suspended: true });
  assert.match(eventRendering(suspended).texte, /Gemini suspendu/);
  assert.match(classifyEvent(suspended).action, /Gemini suspendu/);

  const raw = eventRendering(sys('invited', {
    par: 'credit_epuise', session: 'worker@host#abcde', provider: 'anthropic', fenetre: 'week',
    utilisation: 100, resets_at: '2026-12-10T05:00:00Z',
  }));
  assert.match(raw.texte, /Claude/);
  assert.match(raw.texte, /semaine/);
  assert.match(raw.texte, /10\/12.* 06:00/);

  assert.equal(classifyEvent(sys('launch_failed', { machine: 'sentinel', raison: 'poste muet' })).niveau, 'alerte');
  assert.equal(classifyEvent(sys('end_failed', { session: 's@m « R »', raison: 'timeout' })).niveau, 'alerte');
  assert.equal(classifyEvent(sys('closed_cold', { jours: 7 })).niveau, 'alerte');
  assert.equal(classifyEvent(sys('invited', { attente: 'expiree', invite: 'a@m', qui: 'clara@agora' })).niveau, 'alerte');
});

test('Niveau 3 (discret -> null) — retours humains, archives, notes, passations, entrées/sorties', () => {
  assert.equal(classifyEvent(sys('document', { qui: 'clara@agora', retours: true, titre: 'Maquettes' })), null);
  assert.equal(classifyEvent(sys('document', { qui: 'clara@agora', archive_doc: 'archiver', titre: 'Maquettes' })), null);
  assert.equal(classifyEvent(sys('document', { qui: 'a@m', destinataire: 'note', titre: 'Brief interne' })), null);
  assert.equal(classifyEvent(sys('invited', { par: 'relais', ancienne: 'a@m', releve: 'b@m' })), null);
  assert.equal(classifyEvent(sys('block_status', { qui: 'clara@agora', statut: 'retenu', extrait: 'X' })), null);
  assert.equal(classifyEvent(sys('waiting_turn', { session: 'a@m' })), null);
});

test('document/assemblage déjà tranché, rangé, lu, archivé ou note redescend en Niveau 3 discret', () => {
  const index = indexThreadDocuments([
    { genre: 'travail', cle: 't1148', id: 1148, titre: 'Maquettes', nature: 'decide', blocks: 7, to_review: 0 },
    { genre: 'travail', cle: 't1149', id: 1149, titre: 'En cours', nature: 'decide', blocks: 4, to_review: 2 },
    { genre: 'travail', cle: 't1150', id: 1150, titre: 'Rapport lu', nature: 'read', state: 'filed', comment: 'read' },
    { genre: 'travail', cle: 't1151', id: 1151, titre: 'Rapport rangé', nature: 'read', state: 'filed', comment: 'unopened' },
    { genre: 'travail', cle: 't1152', id: 1152, titre: 'Archivé', nature: 'read', archived_at: '2026-11-24T18:00:00Z' },
    { genre: 'travail', cle: 't1153', id: 1153, titre: 'Note interne', nature: 'read', audience: 'agents' },
    { genre: 'travail', cle: 't1154', id: 1154, titre: 'Nouveau doc', nature: 'read', state: 'new' },
  ]);

  // Review deck #1148 already decided (a_voir = 0) → opening and file additions become
  // discreet again
  const mOuv = sys('document', { qui: 'agora-gemini@sentinel', travail: true, document: 1148, titre: 'Maquettes' });
  const mFich = sys('document', { qui: 'agora-gemini@sentinel', fichiers: 4, document: 1148, titre: 'Maquettes' });
  const s1148 = threadLineDocumentStatus(mOuv, index);
  assert.deepEqual(s1148, { regle: true, libelle: 'tranché', classe: 'tranche', nature: 'decide' });
  assert.equal(classifyEvent(mOuv, s1148), null);
  assert.equal(classifyEvent(mFich, threadLineDocumentStatus(mFich, index)), null);

  // Review deck #1149 still to decide (a_voir = 2) → stays at Level 1 (action)
  const mActif = sys('document', { qui: 'agora-gemini@sentinel', travail: true, document: 1149, titre: 'En cours' });
  const s1149 = threadLineDocumentStatus(mActif, index);
  assert.deepEqual(s1149, { regle: false, nature: 'decide' });
  assert.equal(classifyEvent(mActif, s1149).niveau, 'action');

  // Documents read / filed / archived / note → discreet with the right label
  assert.deepEqual(threadLineDocumentStatus(sys('document', { qui: 'a@m', document: 1150, titre: 'Rapport lu' }), index),
    { regle: true, libelle: 'lu', classe: 'lu', nature: 'read' });
  assert.deepEqual(threadLineDocumentStatus(sys('document', { qui: 'a@m', document: 1151, titre: 'Rapport rangé' }), index),
    { regle: true, libelle: 'rangé', classe: 'range', nature: 'read' });
  assert.deepEqual(threadLineDocumentStatus(sys('document', { qui: 'a@m', document: 1152, titre: 'Archivé' }), index),
    { regle: true, libelle: 'archivé', classe: 'archive', nature: 'read' });
  assert.deepEqual(threadLineDocumentStatus(sys('document', { qui: 'a@m', document: 1153, titre: 'Note interne' }), index),
    { regle: true, libelle: 'note', classe: 'note', nature: 'read' });

  // New document to read (with 1 block) → stays at Level 1 (action)
  const idxNeuf = indexThreadDocuments([
    { genre: 'travail', cle: 't1154', id: 1154, titre: 'Nouveau doc', nature: 'read', blocks: 1, state: 'new' },
    { genre: 'travail', cle: 't1155', id: 1155, titre: 'Assemblage vide', nature: 'read', blocks: 0, state: 'new' },
  ]);
  const mNeuf = sys('document', { qui: 'a@m', document: 1154, titre: 'Nouveau doc' });
  assert.equal(classifyEvent(mNeuf, threadLineDocumentStatus(mNeuf, idxNeuf)).niveau, 'action');

  // empty review deck (0 blocks) -> discreet (no action pill)
  const mVide = sys('document', { qui: 'a@m', travail: true, document: 1155, titre: 'Assemblage vide' });
  const sVide = threadLineDocumentStatus(mVide, idxNeuf);
  assert.equal(sVide.regle, true);
  assert.equal(sVide.vide, true);
  assert.equal(classifyEvent(mVide, sVide), null);

  // opening of a review deck followed by a file addition -> discreet opening, files at
  // Level 1
  assert.equal(classifyEvent(mActif, { regle: false, nature: 'decide', suiviFichiers: true }), null);
  const mFichActif = sys('document', { qui: 'a@m', fichiers: 7, document: 1149, titre: 'En cours' });
  assert.equal(classifyEvent(mFichActif, { regle: false, nature: 'read' }).niveau, 'action');

  // Deleted document (absent from a complete index) → discreet
  const mSupp = sys('document', { qui: 'a@m', document: 9999, titre: 'Disparu' });
  const sSupp = threadLineDocumentStatus(mSupp, index);
  assert.equal(sSupp.regle, true);
  assert.equal(classifyEvent(mSupp, sSupp), null);
});

test('dateHeureParis rend toujours JJ/MM HH:MM (heure de Paris), même le jour même', () => {
  // Even for today, DD/MM is kept (no shortening to HH:MM)
  const aujourdhui = new Date();
  const renduAuj = parisDateTime(aujourdhui.toISOString());
  assert.match(renduAuj, /^\d{2}\/\d{2} \d{2}:\d{2}$/);

  // Winter time (CET, UTC+1) with server microseconds
  assert.equal(parisDateTime('2026-11-25T08:51:29.123456Z'), '25/11 09:51');
  // Summer time (CEST, UTC+2)
  assert.equal(parisDateTime('2026-07-14T22:30:00Z'), '15/07 00:30');
  // Empty or invalid inputs
  assert.equal(parisDateTime(null), '—');
  assert.equal(parisDateTime(''), '—');
  assert.equal(parisDateTime('pas-une-date'), '—');
});
