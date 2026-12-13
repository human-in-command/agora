// Pure unit tests: i18n-pure.js (EN/FR detection, priority, interpolation, strict
// parity of the fr and en dictionaries).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const I = await import(STATIC + 'js/i18n-pure.js');

test('normaliserLangue reconnaît fr/en et variantes régionales', () => {
  assert.equal(I.normalizeLanguage('fr'), 'fr');
  assert.equal(I.normalizeLanguage('fr-FR'), 'fr');
  assert.equal(I.normalizeLanguage('EN_US'), 'en');
  assert.equal(I.normalizeLanguage('de-DE'), null);
  assert.equal(I.normalizeLanguage(null), null);
});

test('langueEffective respecte la priorité : choix local > serveur fr > navigateur > serveur/en', () => {
  assert.equal(I.effectiveLanguage('en', 'fr-FR', 'fr'), 'en');
  assert.equal(I.effectiveLanguage('fr', 'en-US', 'en'), 'fr');
  // Original instance (serverLang=fr) stays FR by default
  assert.equal(I.effectiveLanguage(null, 'en-US', 'fr'), 'fr');
  // Open Source instance (serverLang=en) follows an FR browser, otherwise EN
  assert.equal(I.effectiveLanguage(null, 'fr-FR', 'en'), 'fr');
  assert.equal(I.effectiveLanguage(null, 'en-US', 'en'), 'en');
  assert.equal(I.effectiveLanguage(null, 'ja-JP', 'en'), 'en');
  assert.equal(I.effectiveLanguage(null, 'de-DE', null), 'en');
});

test('parité stricte des clés entre DICT.fr et DICT.en', () => {
  const fr = Object.keys(I.DICT.fr).sort();
  const en = Object.keys(I.DICT.en).sort();
  assert.deepEqual(en, fr);
  for (const k of fr) {
    assert.ok(I.DICT.fr[k].length > 0, `clé FR vide : ${k}`);
    assert.ok(I.DICT.en[k].length > 0, `clé EN vide : ${k}`);
  }
  // the interpolated variables are the same from one language to the other
  const vars = (s) => [...new Set(s.match(/\{[a-z_]+\}/g) || [])].sort().join(',');
  for (const k of fr) assert.equal(vars(I.DICT.en[k]), vars(I.DICT.fr[k]), `variables différentes : ${k}`);
});

test('quota ribbon technical cause labels exist in French and English', () => {
  for (const key of ['forfaits.cause_quota_endpoint', 'forfaits.cause_quota_endpoint_short',
    'forfaits.cause_unknown', 'forfaits.cause_unknown_short']) {
    assert.ok(I.DICT.fr[key]);
    assert.ok(I.DICT.en[key]);
    assert.notEqual(I.DICT.fr[key], I.DICT.en[key]);
  }
});

test('traduire interpole les variables et retombe proprement', () => {
  assert.equal(I.translate('en', 'nav.pourtoi'), 'For you');
  assert.equal(I.translate('fr', 'nav.pourtoi'), 'Pour toi');
  assert.equal(I.translate('en', 'lock.try_again', { temps: '4:30' }), 'Too many attempts: retry in 4:30.');
  assert.equal(I.translate('en', 'cle.inconnue'), 'cle.inconnue');
});

test('lireLangue / ecrireLangue ne jettent jamais sur un stockage absent', () => {
  assert.equal(I.readLanguage(null), null);
  assert.equal(I.writeLanguage(null, 'en'), false);
  const map = new Map();
  const store = { getItem: (k) => map.get(k) ?? null, setItem: (k, v) => map.set(k, v), removeItem: (k) => map.delete(k) };
  assert.equal(I.writeLanguage(store, 'en'), true);
  assert.equal(I.readLanguage(store), 'en');
  assert.equal(I.writeLanguage(store, null), true);
  assert.equal(I.readLanguage(store), null);
});

test('couverture EN complète des 5 écrans vitrine (zéro libellé FR résiduel)', async () => {
  const { readFileSync } = await import('node:fs');
  // 1. All the critical keys of the 5 views are translated into English (distinct from FR)
  const clesCritiques = [
    'act.working_many', 'ra.label', 'ra.off', 'pt.to_decide', 'pt.later', 'pt.decided',
    'pt.recommended_badge', 'pt.opt_placeholder', 'pt.send', 'pt.relance_concise',
    'pt.relance_context', 'pt.close_q', 'pt.await_many', 'threads.goal', 'threads.wakeups',
    'threads.no_wakeup', 'threads.schedule', 'threads.details', 'threads.compose_ph',
    'threads.status_prompt', 'threads.sec_epingles', 'threads.sec_miens', 'threads.sec_equipe',
    'threads.tag_team', 'threads.tag_open_access', 'docs.file_all', 'docs.state_nouveau',
    'docs.state_ouvert', 'net.reframe', 'net.ctx_l1', 'net.ctx_l2', 'net.now', 'net.guest',
    'net.guest_vu', 'usage.empty_ring', 'usage.note', 'usage.unpriced', 'usage.state_open',
  ];
  for (const k of clesCritiques) {
    const en = I.translate('en', k, { n: 2, liste: 'Alice', span: '3 min', heure: '10:00', ago: '2 min ago' });
    const fr = I.translate('fr', k, { n: 2, liste: 'Alice', span: '3 min', heure: '10:00', ago: 'il y a 2 min' });
    assert.notEqual(en, k, `clé EN manquante : ${k}`);
    assert.notEqual(en, fr, `clé EN restée en français : ${k} = ${en}`);
  }
  // 2. None of the DOM modules of the 5 screens keeps a hardcoded FR literal on these visible controls
  const verifs = [
    ['js/activity.js', /' travaillent'/],
    ['js/auto-handoff.js', /text:\s*'Relais auto'/],
    ['js/for-you.js', /pill\('À trancher'|text:\s*'✦ conseillé'|text:\s*'Envoyer'|text:\s*'clore la question'/],
    ['js/thread.js', /text:\s*'But du fil'|text:\s*'Réveils'|text:\s*'Détails & historique'|text:\s*'Raccourcis'/],
    ['js/composer.js', /text:\s*'Pour :'|text:\s*'Émojis'|text:\s*'tous'/],
    ['js/attachments.js', /text:\s*'Ajouter un fichier…'/],
    ['js/sketch.js', /text:\s*'✏ Croquis'/],
    ['js/wakeups-ui.js', /text:\s*'\+ Programmer'/],
    ['js/usage.js', /text:\s*'rien consommé dans la fenêtre'|text:\s*'ouverte'|text:\s*USAGE_NOTE/],
    ['js/network-scene.js', /text:\s*'Recadrer'|'contexte', h\('br'\), 'utilisé'/],
    ['js/network.js', /text:\s*'maintenant'/],
  ];
  for (const [rel, rx] of verifs) {
    const src = readFileSync(STATIC + rel, 'utf8');
    assert.equal(rx.test(src), false, `libellé FR en dur résiduel dans ${rel} (${rx})`);
  }
});

test('review deck default choice labels localize in FR and EN while preserving custom labels', async () => {
  const D = await import(STATIC + 'js/decks-pure.js');
  const enServerChoices = [
    { key: 'kept', label: 'Retained', resume: false },
    { key: 'to_redo', label: 'To redo', resume: true },
    { key: 'discarded', label: 'Discarded', resume: false },
  ];
  const frServerChoices = [
    { key: 'retenu', label: 'Retenu', resume: false },
    { key: 'a_refaire', label: 'À refaire', resume: true },
    { key: 'ecarte', label: 'Écarté', resume: false },
  ];
  const customChoices = [
    { key: 'kept', label: 'Piste A', resume: false },
    { key: 'oui', label: 'Oui', resume: false },
    { key: 'discarded', label: 'Discarded', resume: false },
  ];
  try {
    I.setAppLanguage('fr');
    assert.deepEqual(D.documentChoices({ choices: enServerChoices }).map((c) => c.libelle), ['Garder', 'Reprendre', 'Écarter']);
    assert.deepEqual(D.documentChoices({ choices: frServerChoices }).map((c) => c.libelle), ['Garder', 'Reprendre', 'Écarter']);
    assert.deepEqual(D.documentChoices({ choices: customChoices }).map((c) => c.libelle), ['Piste A', 'Oui', 'Écarter']);

    I.setAppLanguage('en');
    assert.deepEqual(D.documentChoices({ choices: enServerChoices }).map((c) => c.libelle), ['Keep', 'Redo', 'Discard']);
    assert.deepEqual(D.documentChoices({ choices: frServerChoices }).map((c) => c.libelle), ['Keep', 'Redo', 'Discard']);
    assert.deepEqual(D.documentChoices({ choices: customChoices }).map((c) => c.libelle), ['Piste A', 'Oui', 'Discard']);
  } finally {
    I.setAppLanguage('fr');
  }
});

test('block_status events handle canonical English status keys and localize default labels', async () => {
  const E = await import(STATIC + 'js/events-pure.js');
  const mk = (statut, libelle) => ({
    kind: 'system', event: 'block_status',
    event_data: { bloc: 1, document: 2, extrait: 'Intro', libelle, par: 'human', qui: 'Clara', statut },
  });
  try {
    I.setAppLanguage('fr');
    const frKept = E.eventRendering(mk('kept', 'Retained'));
    assert.equal(frKept.texte, 'Clara a retenu « Intro »');
    assert.equal(frKept.libelle, 'Garder');
    const frRedo = E.eventRendering(mk('to_redo', 'To redo'));
    assert.equal(frRedo.texte, 'Clara a mis « Intro » à refaire');
    assert.equal(frRedo.libelle, 'Reprendre');
    const frDisc = E.eventRendering(mk('discarded', 'Discarded'));
    assert.equal(frDisc.texte, 'Clara a écarté « Intro »');
    assert.equal(frDisc.libelle, 'Écarter');

    I.setAppLanguage('en');
    const enKept = E.eventRendering(mk('kept', 'Retenu'));
    assert.equal(enKept.libelle, 'Keep');
    const enCustom = E.eventRendering(mk('kept', 'Track A'));
    assert.equal(enCustom.libelle, 'Track A');
  } finally {
    I.setAppLanguage('fr');
  }
});

test('localizeServerText translates known server strings in FR and EN and preserves unknown text', () => {
  try {
    I.setAppLanguage('fr');
    assert.equal(I.localizeServerText('Session has no active push deliverer.'), 'Cette session n’a pas de livreur actif.');
    assert.equal(I.localizeServerText('No open session and cannot be spawned on this host.'), 'Aucune session ouverte et impossible à lancer sur cette machine.');
    assert.equal(I.localizeServerText('Custom server message'), 'Custom server message');
    for (const reason of ['adapter gemini does not implement compacter() : no on-demand compaction known',
      'l\'adaptateur google n\'implémente pas lister_modeles()']) {
      assert.equal(I.localizeServerText(reason), 'Agora ne sait pas le faire avec cet outil');
    }
    assert.equal(I.localizeServerText('not declared'), 'non déclaré par le connecteur');

    I.setAppLanguage('en');
    assert.equal(I.localizeServerText('Session has no active push deliverer.'), 'Session has no active push deliverer.');
    assert.equal(I.localizeServerText('No open session and cannot be spawned on this host.'), 'No open session and cannot be spawned on this host.');
  } finally {
    I.setAppLanguage('fr');
  }
});

test('MODEL_SELECTION_ROLES and RESTARTS follow active language', async () => {
  const M = await import(STATIC + 'js/model-selection-pure.js');
  const F = await import(STATIC + 'js/for-you-pure.js');
  try {
    I.setAppLanguage('fr');
    assert.equal(M.MODEL_SELECTION_ROLES[0].libelle, 'Petite main');
    assert.equal(F.RESTARTS[0].libelle, 'Plus concis');
    assert.match(F.RESTARTS[0].texte, /Trop long/);

    I.setAppLanguage('en');
    assert.equal(M.MODEL_SELECTION_ROLES[0].libelle, 'Helper');
    assert.equal(M.MODEL_SELECTION_ROLES[2].libelle, 'Coordinator');
    assert.equal(F.RESTARTS[0].libelle, 'More concise');
    assert.match(F.RESTARTS[0].texte, /Too long/);
  } finally {
    I.setAppLanguage('fr');
  }
});

test('thread goal placeholders, hint, and freshness reminder frame goal as stable compass in FR and EN', () => {
  for (const key of ['cp.goal_ph', 'fil.goal_ph', 'fil.goal_hint', 'fil.goal_stale', 'fil.goal_stale_detail', 'fil.goal_confirm', 'ev.goal_confirmed']) {
    const fr = I.translate('fr', key);
    const en = I.translate('en', key);
    assert.notEqual(fr, key, `missing FR key: ${key}`);
    assert.notEqual(en, key, `missing EN key: ${key}`);
    assert.notEqual(fr, en, `FR/EN identical for ${key}`);
  }
  assert.match(I.translate('en', 'cp.goal_ph'), /stable compass/i);
  assert.match(I.translate('fr', 'cp.goal_ph'), /boussole stable/i);
  assert.match(I.translate('en', 'fil.goal_ph'), /stable compass/i);
  assert.match(I.translate('fr', 'fil.goal_ph'), /boussole stable/i);
  assert.match(I.translate('en', 'fil.goal_stale_detail'), /not reviewed since/i);
  assert.match(I.translate('fr', 'fil.goal_stale_detail'), /non revu depuis le/i);
  assert.doesNotMatch(I.translate('en', 'fil.goal_stale'), /no need to update/i);
  assert.doesNotMatch(I.translate('fr', 'fil.goal_stale'), /inutile de le modifier/i);
});

test('formatApiError localizes 409 session_ended in FR and EN without leaking CLI hints', async () => {
  const C = await import(STATIC + 'js/core-pure.js');
  const structuredErr = {
    status: 409,
    body: {
      error: 'session_ended',
      why: 'Session helper@host-a#ab12c has ended.',
      what_to_do: 'Pick a live session of this agent with `agora pulse`.',
    },
  };
  const withLiveSessions = {
    status: 409,
    body: {
      error: 'session_ended',
      why: 'Session helper@host-a#ab12c has ended.',
      what_to_do: 'Live sessions of this agent: helper@host-a#zz99x.',
    },
  };
  const legacyErr = {
    status: 409,
    body: {
      error: 'unknown_session',
      why: 'Session helper@host-a#ab12c has ended.',
      what_to_do: 'Pick a live session of this agent with `agora pulse`.',
    },
  };
  const genericErr = {
    status: 400,
    body: { error: 'invalid_field', why: 'Bad input.', what_to_do: 'Fix field.' },
  };
  try {
    I.setAppLanguage('fr');
    const fr = C.formatApiError(structuredErr);
    assert.equal(fr.why, 'Cette session est terminée.');
    assert.equal(fr.whatToDo, 'Choisissez une session active de cet agent.');
    assert.doesNotMatch(fr.why + ' ' + fr.whatToDo, /agora pulse/i);

    const frLive = C.formatApiError(withLiveSessions);
    assert.equal(frLive.why, 'Cette session est terminée.');
    assert.equal(frLive.whatToDo, 'Sessions actives de cet agent : helper@host-a#zz99x.');

    const frLegacy = C.formatApiError(legacyErr);
    assert.equal(frLegacy.why, 'Cette session est terminée.');
    assert.doesNotMatch(frLegacy.whatToDo, /agora pulse/i);

    I.setAppLanguage('en');
    const en = C.formatApiError(structuredErr);
    assert.equal(en.why, 'This session has ended.');
    assert.equal(en.whatToDo, 'Pick an active session of this agent.');
    assert.doesNotMatch(en.why + ' ' + en.whatToDo, /agora pulse/i);

    const enLive = C.formatApiError(withLiveSessions);
    assert.equal(enLive.why, 'This session has ended.');
    assert.equal(enLive.whatToDo, 'Active sessions of this agent: helper@host-a#zz99x.');

    const gen = C.formatApiError(genericErr);
    assert.equal(gen.why, 'Bad input.');
    assert.equal(gen.whatToDo, 'Fix field.');
  } finally {
    I.setAppLanguage('fr');
  }
});
