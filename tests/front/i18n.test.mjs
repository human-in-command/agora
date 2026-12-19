// Pure unit tests: i18n-pure.js (EN/FR detection, priority, interpolation, strict
// parity of the fr and en dictionaries).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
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

test('toute clé littérale passée à t, tr, tp, tn existe dans les deux catalogues', async () => {
  const { readFileSync, readdirSync } = await import('node:fs');
  // The comments go first: a '/*' inside a string must not swallow live code.
  const stripComments = (raw) => {
    let out = '', i = 0, q = null;
    while (i < raw.length) {
      const c = raw[i], n = raw[i + 1];
      if (q) {
        out += c;
        if (c === '\\') { out += n ?? ''; i += 2; continue; }
        if (c === q) q = null;
        i += 1; continue;
      }
      if (c === '/' && n === '/') { while (i < raw.length && raw[i] !== '\n') i += 1; continue; }
      if (c === '/' && n === '*') { i += 2; while (i < raw.length && !(raw[i] === '*' && raw[i + 1] === '/')) i += 1; i += 2; continue; }
      if (c === "'" || c === '"' || c === '`') { q = c; out += c; i += 1; continue; }
      out += c; i += 1;
    }
    return out;
  };
  // The keys of a first argument: one literal, or the branches of a ternary
  // (`cond ? 'a' : 'b'`), or either side of a nullish/logical fallback
  // (`x ?? 'k'`). The condition of a ternary never holds a key, and an
  // argument that indexes, calls or concatenates is run time: no key.
  const keysOf = (t) => {
    t = t.trim();
    if (!t) return [];
    if (t.startsWith('(')) { // a fully parenthesised expression
      let d = 0, q = null;
      for (let i = 0; i < t.length; i += 1) {
        const c = t[i];
        if (q) { if (c === '\\') i += 1; else if (c === q) q = null; continue; }
        if (c === "'" || c === '"' || c === '`') { q = c; continue; }
        if (c === '(') d += 1;
        else if (c === ')') { d -= 1; if (d === 0) { if (i === t.length - 1) return keysOf(t.slice(1, -1)); break; } }
      }
    }
    if (t.startsWith("'")) { // one literal as the whole argument
      const m = /^'(?:[^'\\]|\\.)*'$/.exec(t);
      return m ? [m[0].slice(1, -1)] : [];
    }
    const chars = []; // the significant characters: outside strings, outside (), [], {}
    { let q = null, d = 0;
      for (let i = 0; i < t.length; i += 1) {
        const c = t[i];
        if (q) { if (c === '\\') i += 1; else if (c === q) q = null; continue; }
        if (c === "'" || c === '"' || c === '`') { q = c; continue; }
        if (c === '(' || c === '[' || c === '{') { d += 1; continue; }
        if (c === ')' || c === ']' || c === '}') { d -= 1; continue; }
        if (d === 0) chars.push([c, i]);
      } }
    const isTern = (j) => chars[j][0] === '?' && chars[j + 1] !== undefined && chars[j + 1][0] !== '?' && chars[j + 1][0] !== '.';
    const q = chars.findIndex((_, j) => isTern(j));
    if (q !== -1) { // cond ? a : b, with the branches as the only keys
      let depth = 0, colon = -1;
      for (let j = q + 1; j < chars.length; j += 1) {
        const c = chars[j][0];
        if (isTern(j)) depth += 1;
        else if (c === ':') { if (depth === 0) { colon = chars[j][1]; break; } depth -= 1; }
      }
      if (colon !== -1) return [...keysOf(t.slice(chars[q][1] + 1, colon)), ...keysOf(t.slice(colon + 1))];
      return [];
    }
    for (const op of ['??', '||', '&&']) { // a fallback: either side can be the key
      const e = chars.findIndex((_, j) => chars[j][0] === op[0] && chars[j + 1] !== undefined && chars[j + 1][0] === op[1]);
      if (e !== -1) return [...keysOf(t.slice(0, chars[e][1])), ...keysOf(t.slice(chars[e][1] + 2))];
    }
    return [];
  };
  // Every literal key in the first argument of each t/tr/tp/tn call; a key
  // ending with '_' is a prefix, skipped. tn(base, n) reads `${base}_one`
  // and `${base}_many` in the catalogs.
  const CALL = /(?<![A-Za-z0-9_$."'])(?:t|tr|tp|tn)\(/g;
  const seen = new Map();
  for (const f of readdirSync(STATIC + 'js').filter((x) => x.endsWith('.js'))) {
    const src = stripComments(readFileSync(STATIC + 'js/' + f, 'utf8'));
    let m;
    CALL.lastIndex = 0;
    while ((m = CALL.exec(src))) {
      let i = m.index + m[0].length, depth = 1, q = null, arg = '', closed = false;
      while (i < src.length && !closed) {
        const c = src[i], n = src[i + 1];
        if (q) {
          arg += c;
          if (c === '\\') { arg += n ?? ''; i += 2; continue; }
          if (c === q) q = null;
          i += 1; continue;
        }
        if (c === "'" || c === '"' || c === '`') { q = c; arg += c; i += 1; continue; }
        if (c === '(' || c === '[' || c === '{') { depth += 1; arg += c; i += 1; continue; }
        if (c === ')' || c === ']' || c === '}') {
          depth -= 1;
          if (depth === 0) closed = true; else arg += c;
          i += 1; continue;
        }
        if (c === ',' && depth === 1) { closed = true; i += 1; continue; }
        arg += c;
        i += 1;
      }
      const isTn = m[0].startsWith('tn');
      for (const k of keysOf(arg)) {
        if (k.endsWith('_')) continue;
        for (const key of isTn ? [`${k}_one`, `${k}_many`] : [k]) {
          if (!seen.has(key)) seen.set(key, new Set());
          seen.get(key).add(f);
        }
      }
    }
  }
  const absents = [...seen.keys()].filter((k) => !I.DICT.fr[k] || !I.DICT.en[k])
    .map((k) => `${k} (${[...seen.get(k)].join(', ')})`);
  assert.deepEqual(absents, [], `clés passées au t/tr/tp/tn mais absentes d'un catalogue : ${absents.join(' ; ')}`);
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
    event_data: { bloc: 1, document: 2, extrait: 'Intro', libelle, par: 'human', qui: 'Emma', statut },
  });
  try {
    I.setAppLanguage('fr');
    const frKept = E.eventRendering(mk('kept', 'Retained'));
    assert.equal(frKept.texte, 'Emma a retenu « Intro »');
    assert.equal(frKept.libelle, 'Garder');
    const frRedo = E.eventRendering(mk('to_redo', 'To redo'));
    assert.equal(frRedo.texte, 'Emma a mis « Intro » à refaire');
    assert.equal(frRedo.libelle, 'Reprendre');
    const frDisc = E.eventRendering(mk('discarded', 'Discarded'));
    assert.equal(frDisc.texte, 'Emma a écarté « Intro »');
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

// One line per notice code the server sends: the sentence it replaced, in French and in English.
const NOTICE_SENTENCES = {
  no_push_deliverer: ['Cette session n’a pas de livreur actif.', 'Session has no active push deliverer.'],
  no_open_or_spawn: ['Aucune session ouverte et impossible à lancer sur cette machine.', 'No open session and cannot be spawned on this host.'],
  no_active_connector: ['non déclarée : aucun connecteur actif', 'not declared: no active connector'],
  no_connector_host: ['aucun connecteur sur cette machine', 'no connector on this host'],
  no_machine_reads_account: ['aucune machine ne lit ce compte', 'no machine reads this account'],
  session_ended: ['la session est terminée', 'session has ended'],
  not_declared: ['non déclaré par le connecteur', 'not declared by the connector'],
  no_account_attached: ['aucun abonnement rattaché à cette session', 'no subscription attached to this session'],
  tool_to_confirm: ['outil détecté : son propriétaire doit l’accepter dans la vue Machines (bouton Utiliser)', 'tool detected: its owner must accept it in the Machines view (Use button)'],
  tool_excluded: ['outil exclu par son propriétaire : à réinclure dans la vue Machines (bouton Utiliser)', 'tool excluded by its owner: include it again in the Machines view (Use button)'],
};

test('noticeText writes every server notice code in French and in English, and falls back to the free text', () => {
  try {
    for (const [code, [fr, en]] of Object.entries(NOTICE_SENTENCES)) {
      I.setAppLanguage('fr');
      assert.equal(I.noticeText(code), fr, `fr ${code}`);
      I.setAppLanguage('en');
      assert.equal(I.noticeText(code), en, `en ${code}`);
    }
    // A connector's free text is shown as it is; an unknown code is not a sentence.
    assert.equal(I.noticeText(null, 'CLI login required'), 'CLI login required');
    assert.equal(I.noticeText('a_future_code', 'free text'), 'free text');
    assert.equal(I.noticeText('a_future_code'), '');
    assert.equal(I.noticeText(undefined), '');
  } finally {
    I.setAppLanguage('fr');
  }
});

test('the notice codes are exactly the closed list of the server domain', () => {
  const go = readFileSync(fileURLToPath(new URL('../../server/internal/domain/notice_codes.go', import.meta.url)), 'utf8');
  const declared = [...go.matchAll(/NoticeCode = "([a-z_]+)"/g)].map((m) => m[1]);
  assert.deepEqual([...I.NOTICE_CODES].sort(), declared.sort());
  assert.deepEqual([...I.NOTICE_CODES].sort(), Object.keys(NOTICE_SENTENCES).sort());
});

test('the tables recognizing server sentences are gone', () => {
  assert.equal(I.localizeServerText, undefined);
  const source = readFileSync(fileURLToPath(new URL('../../web/js/i18n-pure.js', import.meta.url)), 'utf8');
  assert.equal(source.includes('SERVER_TEXT_KEYS'), false);
  assert.equal(source.includes('SERVER_TEXT_PATTERNS'), false);
});

test('MODEL_SELECTION_ROLES and RESTARTS follow active language', async () => {
  const M = await import(STATIC + 'js/model-selection-pure.js');
  const F = await import(STATIC + 'js/for-you-pure.js');
  try {
    I.setAppLanguage('fr');
    assert.equal(M.MODEL_SELECTION_ROLES[0].libelle, 'Basique');
    assert.equal(F.RESTARTS[0].libelle, 'Plus concis');
    assert.match(F.RESTARTS[0].texte, /Trop long/);

    I.setAppLanguage('en');
    assert.equal(M.MODEL_SELECTION_ROLES[0].libelle, 'Basic');
    assert.equal(M.MODEL_SELECTION_ROLES[2].libelle, 'Advanced');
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
      what_to_do: 'Pick a live session of this agent with `odea pulse`.',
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
      what_to_do: 'Pick a live session of this agent with `odea pulse`.',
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
    assert.doesNotMatch(fr.why + ' ' + fr.whatToDo, /odea pulse/i);

    const frLive = C.formatApiError(withLiveSessions);
    assert.equal(frLive.why, 'Cette session est terminée.');
    assert.equal(frLive.whatToDo, 'Sessions actives de cet agent : helper@host-a#zz99x.');

    const frLegacy = C.formatApiError(legacyErr);
    assert.equal(frLegacy.why, 'Cette session est terminée.');
    assert.doesNotMatch(frLegacy.whatToDo, /odea pulse/i);

    I.setAppLanguage('en');
    const en = C.formatApiError(structuredErr);
    assert.equal(en.why, 'This session has ended.');
    assert.equal(en.whatToDo, 'Pick an active session of this agent.');
    assert.doesNotMatch(en.why + ' ' + en.whatToDo, /odea pulse/i);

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

test('un compteur à zéro ne dit jamais « 1 » (écrans qui disent vrai, #1039)', () => {
  const prev = I.currentAppLanguage();
  try {
    I.setAppLanguage('fr');
    assert.equal(I.tn('machines.count_tools', 0), '0 outil');
    assert.equal(I.tn('machines.count_projects', 0), '0 projet');
    assert.equal(I.tn('machines.count_sessions', 0), '0 session');
    assert.equal(I.tn('machines.count_tools', 1), '1 outil');
    I.setAppLanguage('en');
    assert.equal(I.tn('machines.count_tools', 0), '0 tools');
    assert.equal(I.tn('machines.count_projects', 0), '0 projects');
    assert.equal(I.tn('machines.count_sessions', 0), '0 sessions');
    assert.equal(I.tn('machines.count_tools', 1), '1 tool');
  } finally {
    I.setAppLanguage(prev);
  }
});
