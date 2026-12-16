// Pure unit tests: handing off a session — the action of the ⋯ menu of the Sessions
// view, the label of the line, the effect said before sending, the "Relais
// abandonnés" card of "Pour toi" (handoff-pure.js: no import, neither DOM nor
// network); the change signal after the action (change-pure.js).
//
// COMMAND (from the repository root):
//   node tests/front/relais.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../web/js/';
let P; let C; let I;
try {
  P = await import(fileURLToPath(new URL(dossier + 'handoff-pure.js', import.meta.url)));
  C = await import(fileURLToPath(new URL(dossier + 'change-pure.js', import.meta.url)));
  I = await import(fileURLToPath(new URL(dossier + 'i18n-pure.js', import.meta.url)));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const lancee = { mode: 'process', via: 'launch' };
const session = (x) => ({ id: 10, ended_at: null, origin: { agora: false }, end: { mode: 'none', code: 'pas_lancee' },
  machine: 'sentinel', tool: 'claude-code', handoff: null, takeover_of: null, ...x });
const relais = (x) => ({ id: 5, state: 'handoff_note', has_note: false, successor: null, previous: { id: 10, name: 'a#devops' },
  end_mode: null, reason: null, echeance: '2026-10-09T12:15:00Z', ...x });

cas('le geste s’offre sur une session ouverte sans relais', () => {
  const it = P.handoffItem(session({}));
  assert.equal(it.label, 'Passer le relais…');
  assert.equal(it.desactive, false);
  assert.match(it.aide, /passation/);
});

cas('pas de geste sur une session terminée', () => {
  assert.equal(P.handoffItem(session({ ended_at: '2026-10-09T10:00:00Z' })), null);
});

cas('un seul relais à la fois : le geste est grisé pendant le relais', () => {
  for (const etat of ['handoff_note', 'launch']) {
    const it = P.handoffItem(session({ handoff: relais({ etat }) }));
    assert.equal(it.desactive, true, etat);
    assert.equal(it.label, 'Relais en cours');
  }
});

cas('une session déjà relayée (marquée) ne se relaie plus', () => {
  const it = P.handoffItem(session({ handoff: relais({ state: 'done', end_mode: 'marked',
    successor: { id: 11, name: 'a#devops' } }) }));
  assert.equal(it.desactive, true);
  assert.equal(it.label, 'Relayée');
});

cas('après un abandon, on peut relancer un relais', () => {
  const it = P.handoffItem(session({ handoff: relais({ state: 'abandoned', reason: 'pas de passation' }) }));
  assert.equal(it.desactive, false);
  assert.equal(it.label, 'Passer le relais…');
});

cas('l’étiquette de la ligne suit l’état', () => {
  assert.equal(P.handoffTag(null), null);
  assert.equal(P.handoffTag(relais({})).texte, 'passation demandée');
  assert.equal(P.handoffTag(relais({ state: 'launch', has_note: true })).texte, 'relève lancée');
  const f = P.handoffTag(relais({ state: 'done', end_mode: 'marked', successor: { id: 11, name: 'a#kabu' } }));
  assert.equal(f.texte, 'relayée par a#kabu');
  const a = P.handoffTag(relais({ state: 'abandoned', reason: 'la relève ne s’est pas déclarée' }));
  assert.equal(a.texte, 'relais abandonné');
  assert.match(a.titre, /pas déclarée/);
});

cas('une relève dit de qui elle a pris la suite', () => {
  assert.equal(P.successorOf(session({ takeover_of: { id: 9, name: 'a#devops' } })), 'relève de a#devops');
  assert.equal(P.successorOf(session({})), null);
});

cas('l’effet dit ce qui arrivera à l’ancienne : terminée si Odea l’a lancée', () => {
  const e = P.handoffEffect(session({ origin: { agora: true }, end: lancee }));
  assert.match(e, /terminée/);
  assert.match(e, /sentinel/);
  assert.match(e, /Claude Code|claude-code/);
});

cas('l’effet dit ce qui arrivera à l’ancienne : marquée « relayée » sinon', () => {
  for (const fin of [{ mode: 'process', via: 'cle' }, { mode: 'none', code: 'pas_lancee' }]) {
    const e = P.handoffEffect(session({ fin }));
    assert.match(e, /relayée/);
    assert.match(e, /ferme-la/);
  }
});

cas('le geste « Lire la passation » n’apparaît qu’avec une passation déposée', () => {
  assert.equal(P.handoffNoteItem(session({})), null);
  assert.equal(P.handoffNoteItem(session({ handoff: relais({}) })), null);
  assert.equal(P.handoffNoteItem(session({ handoff: relais({ state: 'launch', has_note: true }) })).label,
    'Lire la passation');
});

cas('résumé des fils repris dans « Lire la passation »', () => {
  assert.equal(P.handoffNoteThreadsText(null), null);
  assert.equal(P.handoffNoteThreadsText([]), null);
  assert.equal(P.handoffNoteThreadsText([{ id: 259, subject: 'Assistant' }, { id: 2482, subject: 'Veille' }]),
    'Fils repris (2) : #259 « Assistant », #2482 « Veille »');
});

cas('offres de relais sur la même machine et corps UI', () => {
  const offres = [
    { machine: 'sentinel', tool: 'claude-code', repositories: ['assistant'], browse: true },
    { machine: 'sentinel', tool: 'gemini', repositories: ['assistant'], browse: true },
    { machine: 'sentinel', tool: 'cursor-agent', repositories: ['autre'], browse: false },
    { machine: 'alien', tool: 'gemini', repositories: ['assistant'], browse: true },
  ];
  const s = session({ machine: 'sentinel', tool: 'claude-code', repo: 'assistant', cwd: null });
  assert.deepEqual(P.sessionHandoffOffers(offres, s).map((o) => o.tool), ['claude-code', 'gemini']);
  // same tool, without model nor effort: empty body
  assert.deepEqual(P.handoffBodyUI({ outilInitial: 'claude-code', outil: 'claude-code', modele: '', effort: '' }), {});
  // switch to gemini + chosen model
  assert.deepEqual(P.handoffBodyUI({ outilInitial: 'claude-code', outil: 'gemini', modele: 'gemini-4-carbon-high', effort: '' }),
    { tool: 'gemini', model: 'gemini-4-carbon-high' });
  // the tool's default model
  assert.deepEqual(P.handoffBodyUI({ outilInitial: 'claude-code', outil: 'claude-code', modele: '__outil__', effort: 'high' }),
    { model: '', reasoning: 'high' });
  const eff = P.handoffEffect(s, { outilNom: 'Gemini', modele: 'gemini-4-carbon-high', effort: '' });
  assert.match(eff, /Gemini, modèle gemini-4-carbon-high/);
});

cas('sessionHandoffOffers matches {name, path} repositories and capabilities.browse from /api/v3/ui/launch', () => {
  const offers = [
    {
      machine: 'host-a',
      tool: 'claude-code',
      repositories: [{ name: 'agora', path: '/srv/perso/agora' }],
      capabilities: { browse: false },
    },
    {
      machine: 'host-a',
      tool: 'gemini',
      repositories: [{ name: 'agora', path: '/srv/perso/agora' }],
      capabilities: {},
    },
    {
      machine: 'host-a',
      tool: 'codex',
      repositories: [{ name: 'other', path: '/srv/other' }],
      capabilities: { browse: true },
    },
    {
      machine: 'host-a',
      tool: 'cursor-agent',
      repositories: [{ name: 'other', path: '/srv/other' }],
      capabilities: { browse: false },
    },
    {
      machine: 'host-b',
      tool: 'gemini',
      repositories: [{ name: 'agora', path: '/srv/perso/agora' }],
      capabilities: { browse: true },
    },
  ];

  // Match by repository name (no cwd): only same-machine tools carrying {name: 'agora'}.
  const byName = session({ machine: 'host-a', tool: 'claude-code', repo: 'agora', cwd: null });
  assert.deepEqual(P.sessionHandoffOffers(offers, byName).map((o) => o.tool), ['claude-code', 'gemini']);

  // Match by cwd path (with trailing slash) and capabilities.browse: codex also qualifies, cursor-agent and host-b stay excluded.
  const byCwd = session({ machine: 'host-a', tool: 'claude-code', repo: 'perso/agora', cwd: '/srv/perso/agora/' });
  assert.deepEqual(P.sessionHandoffOffers(offers, byCwd).map((o) => o.tool), ['claude-code', 'gemini', 'codex']);

  // Nested repo slug without s.cwd (real GET /api/v3/ui/sessions shape: has_folder=true, no cwd):
  // matches /srv/perso/agora and C:\Work\perso\agora, rejects /srv/pro/agora and /srv/my-perso/agora.
  const nestedOffers = [
    { machine: 'host-a', tool: 'claude-code', repositories: [{ name: 'agora', path: '/srv/perso/agora' }], capabilities: {} },
    { machine: 'host-a', tool: 'gemini', repositories: [{ name: 'agora', path: 'C:\\Work\\perso\\agora' }], capabilities: {} },
    { machine: 'host-a', tool: 'codex', repositories: [{ name: 'agora', path: '/srv/pro/agora' }], capabilities: {} },
    { machine: 'host-a', tool: 'cursor-agent', repositories: [{ name: 'agora', path: '/srv/my-perso/agora' }], capabilities: {} },
  ];
  const nestedSession = session({ machine: 'host-a', tool: 'claude-code', repo: 'perso/agora', has_folder: true });
  assert.deepEqual(P.sessionHandoffOffers(nestedOffers, nestedSession).map((o) => o.tool), ['claude-code', 'gemini']);

  // Worktree / subfolder cwd matches parent repository path, without false positive on sibling prefix.
  const worktreeSession = session({ machine: 'host-a', tool: 'claude-code', repo: null, cwd: '/srv/perso/agora/.worktrees/fix' });
  assert.deepEqual(P.sessionHandoffOffers(offers, worktreeSession).map((o) => o.tool), ['claude-code', 'gemini', 'codex']);
  const siblingOffers = [
    { machine: 'host-a', tool: 'claude-code', repositories: [{ name: 'agora', path: '/srv/perso/agora' }], capabilities: {} },
  ];
  const siblingSession = session({ machine: 'host-a', tool: 'claude-code', repo: null, cwd: '/srv/perso/agora-other' });
  assert.deepEqual(P.sessionHandoffOffers(siblingOffers, siblingSession), []);

  // Folder-only session (no repo): only tools with capabilities.browse (or top-level browse) qualify.
  const folderOnly = session({ machine: 'host-a', tool: 'claude-code', repo: 'aucun', cwd: '/tmp/scratch' });
  assert.deepEqual(P.sessionHandoffOffers(offers, folderOnly).map((o) => o.tool), ['codex']);

  // Windows path normalization on cwd match.
  const winOffers = [
    { machine: 'win-box', tool: 'claude-code', repositories: [{ name: 'app', path: 'C:\\Work\\App' }], capabilities: {} },
    { machine: 'win-box', tool: 'gemini', repositories: [{ name: 'other', path: 'C:\\Work\\Other' }], capabilities: {} },
  ];
  const winSession = session({ machine: 'win-box', tool: 'claude-code', repo: null, cwd: 'c:/work/app/' });
  assert.deepEqual(P.sessionHandoffOffers(winOffers, winSession).map((o) => o.tool), ['claude-code']);

  // No repo and no folder: nothing qualifies.
  const bare = session({ machine: 'host-a', tool: 'claude-code', repo: 'aucun', cwd: null });
  assert.deepEqual(P.sessionHandoffOffers(offers, bare), []);
});

cas('handoffEffect reads s.tool when no choice is given', () => {
  const e = P.handoffEffect(session({ machine: 'host-a', tool: 'Claude Code', end: lancee }));
  assert.match(e, /Claude Code/);
  assert.match(e, /host-a/);
  const missing = P.handoffEffect(session({ machine: 'host-a', tool: '', end: lancee }));
  assert.match(missing, /\?/);
});

cas('« Pour toi » : le titre et la ligne d’un relais abandonné', () => {
  assert.equal(P.abandonsTitle(1), 'Relais abandonné');
  assert.equal(P.abandonsTitle(3), 'Relais abandonnés');
  assert.equal(P.abandonLine({ previous: { name: 'a#devops' }, reason: 'pas de passation au bout de 15 min' }),
    'Le relais de a#devops est abandonné : pas de passation au bout de 15 min. Elle reste en place.');
});

cas('abandonment formatting strips trailing periods in FR and EN (no double period)', () => {
  const prev = I.currentAppLanguage();
  const sample = relais({
    state: 'abandoned',
    reason: 'Automatic handoff: context reached 85%.',
  });
  const emptyPunct = relais({ state: 'abandoned', reason: ' ... ' });
  try {
    I.setAppLanguage('fr');
    const lineFr = P.abandonLine(sample);
    const tipFr = P.handoffTag(sample).titre;
    assert.equal(lineFr, 'Le relais de a#devops est abandonné : Automatic handoff: context reached 85%. Elle reste en place.');
    assert.equal(tipFr, 'Relais abandonné : Automatic handoff: context reached 85%. Elle reste en place.');
    assert.ok(!lineFr.includes('..'), lineFr);
    assert.ok(!tipFr.includes('..'), tipFr);
    assert.equal(P.abandonLine(emptyPunct), 'Le relais de a#devops est abandonné : ?. Elle reste en place.');

    I.setAppLanguage('en');
    const lineEn = P.abandonLine(sample);
    const tipEn = P.handoffTag(sample).titre;
    assert.equal(lineEn, 'The handoff of a#devops is abandoned: Automatic handoff: context reached 85%. It stays in place.');
    assert.equal(tipEn, 'Handoff abandoned: Automatic handoff: context reached 85%. It stays in place.');
    assert.ok(!lineEn.includes('..'), lineEn);
    assert.ok(!tipEn.includes('..'), tipEn);
    assert.equal(P.abandonLine(emptyPunct), 'The handoff of a#devops is abandoned: ?. It stays in place.');
  } finally {
    I.setAppLanguage(prev);
  }
});

cas('« Pour toi » : une relève muette se signale à côté des abandons', () => {
  const muette = relais({ state: 'done', successor: { id: 11, name: 'a#kabu' }, done_at: '2026-10-09T12:00:00Z',
    feedback: { state: 'silent', due_at: '2026-10-09T12:15:00Z' } });
  assert.match(P.abandonLine(muette), /a#kabu/);
  assert.match(P.abandonLine(muette), /n’a encore rien écrit/);
  assert.equal(P.handoffTitle([muette]), 'Relève muette');
  assert.equal(P.handoffTitle([relais({ state: 'abandoned' })]), 'Relais abandonné');
  assert.equal(P.handoffTitle([muette, relais({ state: 'abandoned' })]), 'Relais à vérifier');
  assert.equal(P.handoffDate(muette), '2026-10-09T12:00:00Z');
  assert.equal(P.handoffDate(relais({ state: 'abandoned', abandoned_at: '2026-10-09T13:00:00Z' })),
    '2026-10-09T13:00:00Z');
});

cas('l’étiquette de l’ancienne dit une relève muette', () => {
  const f = P.handoffTag(relais({ state: 'done', successor: { id: 11, name: 'a#kabu' },
    feedback: { state: 'silent' } }));
  assert.equal(f.texte, 'relayée par a#kabu · relève muette');
});

cas('« Pour toi » : la méta-ligne ne prête jamais une hibernation ou une passation auto à un humain', () => {
  const prev = I.currentAppLanguage();
  const agoText = 'il y a 2 h';
  try {
    I.setAppLanguage('fr');
    const hibFr = P.handoffMetaLine(relais({ trigger_kind: 'hibernate' }), 'alice', agoText);
    const autoFr = P.handoffMetaLine(relais({ trigger_kind: 'auto' }), 'alice', agoText);
    assert.equal(hibFr, 'hibernation automatique · il y a 2 h');
    assert.equal(autoFr, 'passation automatique · il y a 2 h');
    assert.ok(!hibFr.includes('demandé par'), hibFr);
    assert.ok(!autoFr.includes('demandé par'), autoFr);
    assert.equal(P.handoffMetaLine(relais({ trigger_kind: 'manual' }), 'alice', agoText), 'demandé par alice · il y a 2 h');
    assert.equal(P.handoffMetaLine(relais({}), 'alice', agoText), 'demandé par alice · il y a 2 h');

    I.setAppLanguage('en');
    const hibEn = P.handoffMetaLine(relais({ trigger_kind: 'hibernate' }), 'alice', agoText);
    const autoEn = P.handoffMetaLine(relais({ trigger_kind: 'auto' }), 'alice', agoText);
    assert.equal(hibEn, 'automatic hibernation · il y a 2 h');
    assert.equal(autoEn, 'automatic handoff · il y a 2 h');
    assert.ok(!hibEn.includes('requested by'), hibEn);
    assert.ok(!autoEn.includes('requested by'), autoEn);
    assert.equal(P.handoffMetaLine(relais({ trigger_kind: 'manual' }), 'alice', agoText), 'requested by alice · il y a 2 h');
    assert.equal(P.handoffMetaLine(relais({}), 'alice', agoText), 'requested by alice · il y a 2 h');
  } finally {
    I.setAppLanguage(prev);
  }
});

cas('le geste relit Sessions et « Pour toi »', () => {
  for (const ch of ['/api/v3/ui/sessions/10/handoffs', '/api/v3/ui/handoffs/5/seen']) {
    const p = C.actionScope('POST', ch);
    assert.ok(p, ch);
    assert.equal(p.sessions, true, ch);
    assert.equal(p.pourtoi, true, ch);
  }
});

console.log(`${n - echecs}/${n} cas`);
if (echecs) process.exit(1);
