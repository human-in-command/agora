// Pure unit test: the "last known measurement" of the plans indicator and its state
// (age, short cause). The bug: when the measurement failed (429 from Anthropic), the
// header showed a frozen figure without age or cause (the age was hidden under
// 1440 px).
// The trend follows the shortest window the provider measures (5 h for Claude and
// GLM, cycle for Cursor), and the existing rule stays whole — no curve without two
// measurements, no delta without the point it needs.
// The curve unrolled 24 h, the delta comes in several forms (30 min, 1 h, 24 h —
// always from the same measurement). The consumption of the week — tokens per hour
// slot and per provider, from the timeline of /v2/activite/historique (the source of
// the Network view).
//
// COMMAND (from the repository root):
//   node tests/front/forfaits-mesure.test.mjs
//
// plan-metering.js imports nothing (neither DOM nor core.js): it evaluates on its
// own.

import { REQUEST_HIST_MIN, abbreviateName, aggregateBy, shortCause, localizeCause, accountCause,
         measureLast, shownWindows, mainScope, scopeLabel, windowBurn, blockState, shortWindow,
         tokensByProvider, weekMarkers, windowSerie,
         PLANS_FOLDED_KEY, readPlansFolded, writePlansFolded, weeklyTokenTotal,
         isBackupProvider, isManualOnlyProvider, openRouterRequests, openRouterDaySeries, levelTier,
         longestQuota, mostCriticalQuota, bindingQuota, quotaTier,
         weekCreditBurn, creditCurveSummary, scopeCreditCurves, stackedScopeCurves,
         orderProvidersByImportance } from
  '../../web/js/plan-metering.js';
import { accountManualOnlyToggle, accountQuotaScopes } from '../../web/js/machines-pure.js';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

let echecs = 0;
let cas = 0;
function egal(nom, got, attendu) {
  cas++;
  if (JSON.stringify(got) !== JSON.stringify(attendu)) {
    echecs++;
    console.error(`ÉCHEC ${nom} : ${JSON.stringify(got)} ≠ ${JSON.stringify(attendu)}`);
  }
}

const NOW = Date.parse('2026-10-07T18:40:00Z');
const il_y_a = (min) => new Date(NOW - min * 60000).toISOString();

// -- causeCourte: the short word of the cause ------------------------------------
egal('429', shortCause('fournisseur : trop de requêtes (429)'), '429');
egal('401', shortCause('identifiants refusés (401) : jeton expiré ou révoqué'), '401');
egal('402', shortCause('fournisseur : solde épuisé (402)'), '402');
egal('http', shortCause('fournisseur : HTTP 503'), '503');
egal('http localisé court', localizeCause('fournisseur : HTTP 503', { short: true }), '503');
egal('réseau', shortCause('fournisseur injoignable (URLError)'), 'injoignable');
egal('autre court', shortCause('aucun poste ne le lit'), 'lecture impossible');
egal('autre long', shortCause('x'.repeat(80)).length <= 24, true);
egal('vide', shortCause(''), null);
egal('null', shortCause(null), null);

// Technical quota-reading causes are localized in both the compact ribbon and its detail.
const technicalCauses = [
  ['adapter xai does not implement lire_quotas()', 'non mesuré', 'unmeasured',
    'Lecture du quota non prise en charge par cet outil (xai)', 'Quota reading not supported by this tool (xai)'],
  ['no machine reads this account', 'aucune machine ne lit ce compte', 'no machine reads this account',
    'aucune machine ne lit ce compte', 'no machine reads this account'],
  ['OpenCode Zen Free does not expose a quota endpoint (optional quota_url not configured)',
    'quota indisponible', 'quota unavailable',
    'OpenCode Zen Free ne fournit pas de point de terminaison de quota (URL de quota facultative non configurée)',
    'OpenCode Zen Free does not provide a quota endpoint (optional quota URL not configured)'],
];
for (const [reason, shortFr, shortEn, detailFr, detailEn] of technicalCauses) {
  setAppLanguage('fr');
  egal(`cause courte FR ${reason}`, shortCause(reason), shortFr);
  egal(`cause complète FR ${reason}`, localizeCause(reason), detailFr);
  setAppLanguage('en');
  egal(`cause courte EN ${reason}`, shortCause(reason), shortEn);
  egal(`cause complète EN ${reason}`, localizeCause(reason), detailEn);
  egal(`pas de troncature ${reason}`, shortCause(reason).includes('…'), false);
}
const quotaReadingUnsupported = 'xai does not implement quota reading';
setAppLanguage('fr');
egal('lecture quota non prise en charge : court FR', shortCause(quotaReadingUnsupported), 'non mesuré');
egal('lecture quota non prise en charge : détail FR', localizeCause(quotaReadingUnsupported),
  'Lecture du quota non prise en charge par cet outil (xai)');
egal('absence endpoint : libellé court', shortCause('xai does not expose a quota endpoint'), 'quota indisponible');
setAppLanguage('en');
egal('quota reading unsupported: short EN', shortCause(quotaReadingUnsupported), 'unmeasured');
egal('quota reading unsupported: detail EN', localizeCause(quotaReadingUnsupported),
  'Quota reading not supported by this tool (xai)');
setAppLanguage('fr');
egal('quota non lu en français reconnu', localizeCause('xai ne lit pas le quota'),
  'Lecture du quota non prise en charge par cet outil (xai)');
egal('méthode de quota anglaise reconnue en court', shortCause('adapter xai does not implement read_quotas()'), 'non mesuré');
egal('méthode de quota française reconnue en détail', localizeCause('l’adaptateur xai n’implémente pas lire_quotas()'),
  'Lecture du quota non prise en charge par cet outil (xai)');
setAppLanguage('fr');
egal('raison technique inconnue localisée en court', shortCause('raw adapter detail that is not recognized'), 'lecture impossible');
egal('raison technique inconnue localisée en détail', localizeCause('raw adapter detail that is not recognized'), 'impossible de lire le quota pour une raison technique');
setAppLanguage('en');
egal('unknown technical cause localized short', shortCause('raw adapter detail that is not recognized'), 'reading failed');
egal('unknown technical cause localized detail', localizeCause('raw adapter detail that is not recognized'), 'the quota could not be read for a technical reason');
setAppLanguage('fr');

// -- causeCompte: where the cause comes from -------------------------------------
const R429 = 'fournisseur : trop de requêtes (429)';
egal('lisible non', accountCause({ quota_readable: { state: 'no', reason: R429 }, machines: [] }), R429);
egal('un poste en erreur', accountCause({ quota_readable: { state: 'yes', reason: null },
  machines: [{ error: R429, seen_at: il_y_a(1) }] }), R429);
egal('un poste sur deux en erreur : l\'autre mesure', accountCause({ quota_readable: { state: 'yes' },
  machines: [{ error: R429, seen_at: il_y_a(1) }, { error: null, seen_at: il_y_a(2) }] }), null);
egal('aucune erreur', accountCause({ quota_readable: { state: 'yes' }, machines: [{ error: null }] }), null);
egal('compte nu', accountCause({}), null);

// -- derniereMesure: the freshest measurement per window, nothing erased ---------
const q = (window, utilization, min) => ({ window, utilization, measured_at: il_y_a(min) });
const cs = [
  { id: 1, quotas: [q('5h', 10, 25), q('week', 87, 25)] },
  { id: 2, quotas: [q('5h', 40, 3)] },
];
const f = measureLast(cs);
egal('ordre 5h puis semaine', f.map((x) => x.window), ['5h', 'week']);
egal('5h : la plus fraîche (compte 2)', f[0].utilization, 40);
egal('semaine : seule mesure connue gardée', f[1].utilization, 87);
egal('rien mesuré : rien', measureLast([{ quotas: [] }, {}]), []);

// -- etatBloc: age, stale, cause ----------------------------------------------
const compte429 = { quotas: [q('5h', 10, 45), q('week', 87, 45)],
  quota_readable: { state: 'yes' }, machines: [{ error: R429, seen_at: il_y_a(1) }] };
let e = blockState([compte429], NOW);
egal('429 à 45 min : dégradé', [e.degrade, e.perimee, e.cause, Math.round(e.ageS / 60)], [true, false, '429', 45]);
const quotaNonLisible = { quotas: [q('week', 100, 4)], quota_readable: { state: 'no', reason: quotaReadingUnsupported }, machines: [] };
e = blockState([quotaNonLisible], NOW);
egal('quota déjà affiché avec lecture non prise en charge', [e.degrade, e.quotaUnreadable], [true, true]);
const vieux = { ...compte429, quotas: [q('5h', 10, 70), q('week', 87, 70)] };
e = blockState([vieux], NOW);
egal('429 à 70 min : périmé + cause', [e.degrade, e.perimee, e.cause], [true, true, '429']);
const sain = { quotas: [q('5h', 10, 4), q('week', 87, 4)], quota_readable: { state: 'yes' }, machines: [{ error: null }] };
e = blockState([sain], NOW);
egal('sain : rien à dire', [e.degrade, e.perimee, e.cause], [false, false, null]);
const perimeSansCause = { quotas: [q('5h', 10, 90)], quota_readable: { state: 'yes' }, machines: [] };
e = blockState([perimeSansCause], NOW);
egal('périmé sans cause : l\'âge seul', [e.degrade, e.perimee, e.cause], [true, true, null]);
// observed: the 16:42 measurement stale; one machine got a 429, another only defers
// (without error), the third is off on an old 401: the cause stays "429" (before:
// null, gauge struck through without a cause).
const differeApres429 = { quotas: [q('week', 70, 85)], quota_readable: { state: 'yes' },
  machines: [{ error: R429, seen_at: il_y_a(3) }, { error: null, seen_at: il_y_a(1) },
           { error: 'identifiants refusés (401) : jeton expiré ou révoqué', seen_at: il_y_a(3000) }] };
e = blockState([differeApres429], NOW);
egal('périmé, un poste en 429, l\'autre diffère : 429', [e.perimee, e.cause], [true, '429']);
e = blockState([{ ...differeApres429, quotas: [q('week', 70, 10)] }], NOW);
egal('frais : un poste sans erreur mesure, pas de cause', [e.degrade, e.cause], [false, null]);
// the cause of an account only applies if it carries the displayed measurement
const mixte = [compte429, { ...sain, quotas: [q('5h', 20, 2), q('week', 88, 2)] }];
e = blockState(mixte, NOW);
egal('un autre compte mesure frais : pas de cause', [e.degrade, e.cause], [false, null]);

// -- fenetreCourte: the shortest measured window ------------------------------
egal('5h avant semaine (Claude, GLM)', shortWindow([{ quotas: [q('week', 87, 5), q('5h', 10, 5)] }]), '5h');
egal('cycle seul (Cursor)', shortWindow([{ quotas: [q('cycle', 54, 5)] }]), 'cycle');
egal('5h gagne sur tous les comptes', shortWindow(
  [{ quotas: [q('cycle', 54, 5)] }, { quotas: [q('week', 20, 5), q('5h', 10, 5)] }]), '5h');
egal('semaine avant cycle', shortWindow([{ quotas: [q('cycle', 54, 5), q('week', 20, 5)] }]), 'week');
egal('solde seul : pas de fenêtre de temps', shortWindow([{ quotas: [q('solde USD', 12.5, 5)] }]), null);
egal('rien mesuré : rien', shortWindow([{ quotas: [] }, {}]), null);

// -- serieFenetre ------
const HIST = { measurements: [
  { tool_account_id: 7, window: '5h', utilization: 10, measured_at: il_y_a(1500) },     // outside the 24 h
  { tool_account_id: 8, window: '5h', utilization: 99, measured_at: il_y_a(40) },       // another account
  { tool_account_id: 7, window: 'week', utilization: 88, measured_at: il_y_a(40) },  // another window
  { tool_account_id: 7, window: '5h', utilization: 20, measured_at: il_y_a(90) },
  { tool_account_id: 7, window: '5h', utilization: 30, measured_at: il_y_a(40) },
  { tool_account_id: 7, window: '5h', utilization: 34, measured_at: il_y_a(10) },
] };
const s = windowSerie({ id: 7 }, HIST, '5h', NOW);
egal('série : le bon compte, la bonne fenêtre, 24 h', s.map((p) => p.v), [20, 30, 34]);
egal('série : du plus ancien au plus récent', s.map((p) => p.t),
  [Date.parse(il_y_a(90)), Date.parse(il_y_a(40)), Date.parse(il_y_a(10))]);
egal('pas de compte : rien', windowSerie(null, HIST, '5h', NOW), []);
egal('pas de fenêtre : rien', windowSerie({ id: 7 }, HIST, null, NOW), []);

const recente = windowSerie({ id: 7 }, { measurements: [
  { tool_account_id: 7, window: '5h', utilization: 30, measured_at: il_y_a(20) },
  { tool_account_id: 7, window: '5h', utilization: 34, measured_at: il_y_a(5) },
] }, '5h', NOW);
egal('deux mesures : la courbe a de quoi exister', recente.length, 2);
const presqueJour = [
  { tool_account_id: 7, window: '5h', utilization: 12, measured_at: il_y_a(1435) },
  { tool_account_id: 7, window: '5h', utilization: 30, measured_at: il_y_a(40) },
  { tool_account_id: 7, window: '5h', utilization: 34, measured_at: il_y_a(10) },
];
const serieMarge = windowSerie({ id: 7 }, { measurements: [
  { tool_account_id: 7, window: '5h', utilization: 8, measured_at: il_y_a(1470) },
  ...presqueJour,
] }, '5h', NOW, 1470);
egal('série élargie : le point de la marge rentre', serieMarge.length, 4);

const sc = windowSerie({ id: 7 }, { measurements: [
  { tool_account_id: 7, window: 'cycle', utilization: 53.98, measured_at: il_y_a(35) },
  { tool_account_id: 7, window: '5h', utilization: 99, measured_at: il_y_a(15) },
  { tool_account_id: 7, window: 'cycle', utilization: 54.15, measured_at: il_y_a(5) },
] }, 'cycle', NOW);
egal('cycle : deux points lus', sc.length, 2);

// -- jetonsParFournisseur: the consumption of the week ----------------------
// The response of GET /v2/activite/historique: debut + pas_min + sessions, each with
// its slots (debut, entree, sortie) — the source of the timeline of the Network
// view, reused as is.
const H = (min) => new Date(NOW - min * 60000).toISOString();
const HIST_ACT = {
  start: H(180), step_min: 60,
  sessions: [
    { id: 1, tool: 'claude-code', slices: [
      { start: H(180), input: 100, output: 50 },   // slot 0
      { start: H(60), input: 10, output: 5 },      // slot 2
    ] },
    { id: 2, tool: 'zcode', slices: [
      { start: H(120), input: 700, output: 300 },  // slot 1
    ] },
    { id: 3, tool: 'cursor-agent', slices: [
      { start: H(180), input: 7, output: 3 },      // slot 0
    ] },
    { id: 4, tool: 'cursor-ide', slices: [
      { start: H(120), input: 2, output: 1 },      // slot 1: same Cursor plan
    ] },
    { id: 5, tool: 'humain', slices: [ { start: H(180), input: 999, output: 999 } ] },
  ],
};
const conso = tokensByProvider(HIST_ACT, 3);
egal('claude : entrée + sortie par tranche, trous à 0',
  conso.get('anthropic'), [150, 0, 15]);
egal('zcode : sa tranche', conso.get('zai'), [0, 1000, 0]);
egal('cursor : agent et IDE au même forfait', conso.get('cursor'), [10, 3, 0]);
egal('un humain ne consomme pas un forfait', conso.has('application') || [...conso.keys()].length, 3);
egal('sans réponse : rien', tokensByProvider(null, 3).size, 0);
egal('sans sessions : rien', tokensByProvider({ start: H(0), step_min: 60, sessions: [] }, 3).size, 0);
egal('une tranche hors fenêtre est ignorée', tokensByProvider({
  start: H(120), step_min: 60,
  sessions: [{ id: 1, tool: 'zcode', slices: [{ start: H(180), input: 1, output: 1 }] }],
}, 2).get('zai'), [0, 0]);

// -- agregerPar: the hours summed by groups ------------
egal('168 heures en 42 points de 4 h',
  aggregateBy(new Array(168).fill(1), 4).length, 42);
egal('chaque point est la somme de ses heures',
  aggregateBy([1, 2, 3, 4, 5, 6], 3), [6, 15]);
egal('le groupe final incomplet est sommé tel quel',
  aggregateBy([1, 2, 3, 4, 5], 4), [10, 5]);
egal('par ≤ 1 : la série inchangée', aggregateBy([1, 0, 2], 1), [1, 0, 2]);
egal('série vide : vide', aggregateBy([], 4), []);

// the phone header distinguishes Claude, GLM and Group.
egal('Claude → Cl', abbreviateName('Claude'), 'Cl');
egal('Groupe → Gr', abbreviateName('Groupe'), 'Gr');
egal('GLM reste GLM', abbreviateName('GLM'), 'GLM');
egal('nom vide : vide', abbreviateName(''), '');

// -- reperesSemaine: the discreet 7-day gridlines -------
const rep = weekMarkers(168);
egal('bande des dernières 24 h à x=144..168', rep.bande24h, { x: 144, largeur: 24 });
egal('8 coches quotidiennes de x=168 à x=0', rep.coches.map((c) => c.x),
  [168, 144, 120, 96, 72, 48, 24, 0]);
egal('seule la coche −24 h (x=144) est en accent', rep.coches.map((c) => c.recent),
  [false, true, false, false, false, false, false, false]);
egal('les bords (x=168 et x=0) sont marqués bord', rep.coches.map((c) => c.bord),
  [true, false, false, false, false, false, false, true]);
egal('série de 24 h ou moins : pas de bande 24 h partielle', weekMarkers(24).bande24h, null);

// -- ecartConso: comparison with the previous period ----------------
egal('HIST_DEMANDE_MIN couvre au moins 48 h + marge', REQUEST_HIST_MIN >= 2880 + 30, true);
const claude48h = windowSerie({ id: 1 }, { measurements: [
  { tool_account_id: 1, window: 'week', utilization: 28, measured_at: il_y_a(2885) },
  { tool_account_id: 1, window: 'week', utilization: 55, measured_at: il_y_a(2100) },
  { tool_account_id: 1, window: 'week', utilization: 81, measured_at: il_y_a(1445) },
  { tool_account_id: 1, window: 'week', utilization: 88, measured_at: il_y_a(600) },
  { tool_account_id: 1, window: 'week', utilization: 94, measured_at: il_y_a(5) },
] }, 'week', NOW, REQUEST_HIST_MIN);
egal('Claude 24 h : 13 points', windowBurn(claude48h, NOW, 1440), 13);
// Reset of a 5 h window in the middle of the current period (30 → 0.5 → 6)
const glmReset = windowSerie({ id: 3 }, { measurements: [
  { tool_account_id: 3, window: '5h', utilization: 10, measured_at: il_y_a(125) },
  { tool_account_id: 3, window: '5h', utilization: 20, measured_at: il_y_a(62) },
  { tool_account_id: 3, window: '5h', utilization: 30, measured_at: il_y_a(40) },
  { tool_account_id: 3, window: '5h', utilization: 1, measured_at: il_y_a(25) },
  { tool_account_id: 3, window: '5h', utilization: 4, measured_at: il_y_a(5) },
] }, '5h', NOW, REQUEST_HIST_MIN);
egal('GLM 1 h avec remise à zéro : (30−20) + 1 + (4−1) = 14', windowBurn(glmReset, NOW, 60), 14);
// Gentle sliding decay (12.0 → 11.5): not confused with a reset
const glissant = [
  { t: Date.parse(il_y_a(65)), v: 10 },
  { t: Date.parse(il_y_a(32)), v: 12 },
  { t: Date.parse(il_y_a(15)), v: 11.5 },
  { t: Date.parse(il_y_a(2)), v: 11.5 },
];
egal('décroissance douce : 0 brûlé', windowBurn(glissant, NOW, 30), 0);
// Nothing made up: no reading near the start of the period, or none inside it
egal('aucune lecture avant la période : null', windowBurn(glissant.slice(2), NOW, 30), null);
egal('lecture trop loin du début : null', windowBurn([glissant[0], glissant[3]], NOW, 30), null);
egal('aucune lecture dans la période : null', windowBurn(glissant.slice(0, 2), NOW, 30), null);

// -- scoped limits (Anthropic week + Fable, Google Gemini + Claude/GPT) ----------
const qs = (scope, window, utilization, min) => ({ scope, window, utilization, measured_at: il_y_a(min) });
const anthropic = [{ id: 1, quotas: [qs('fable', 'week', 35, 5), qs('', 'week', 74, 5)] }];
const anthShown = shownWindows(anthropic);
egal('Anthropic : deux groupes (tout l’abonnement puis Fable)',
  anthShown.groupes.map((g) => g.scope), ['', 'fable']);
egal('Anthropic : portée principale = portée vide', mainScope(anthropic, NOW), '');
egal('Anthropic : fenêtre courte = week', shortWindow(anthropic, NOW), 'week');

const google = [{ id: 5, quotas: [
  qs('claude-gpt', 'week', 0, 5), qs('claude-gpt', '5h', 0, 5),
  qs('gemini', 'week', 76, 5), qs('gemini', '5h', 1, 5),
] }];
const googShown = shownWindows(google);
egal('Google : deux groupes ordonnés (gemini puis claude-gpt)',
  googShown.groupes.map((g) => [g.scope, g.quotas.map((x) => x.window)]),
  [['gemini', ['5h', 'week']], ['claude-gpt', ['5h', 'week']]]);
egal('Google : primary scope follows canonical order (gemini)', mainScope(google, NOW), 'gemini');
const googleClaudeHot = [{ id: 5, quotas: [
  qs('gemini', 'week', 10, 5), qs('claude-gpt', 'week', 85, 5),
] }];
egal('Google : primary scope stays gemini even when claude-gpt is hotter',
  mainScope(googleClaudeHot, NOW), 'gemini');

const scopedHist = { measurements: [
  { tool_account_id: 5, scope: 'gemini', window: '5h', utilization: 20, measured_at: il_y_a(30) },
  { tool_account_id: 5, scope: 'claude-gpt', window: '5h', utilization: 0, measured_at: il_y_a(30) },
  { tool_account_id: 5, scope: 'gemini', window: '5h', utilization: 35, measured_at: il_y_a(10) },
  { tool_account_id: 5, scope: 'claude-gpt', window: '5h', utilization: 5, measured_at: il_y_a(10) },
] };
egal('windowSerie filtrée sur scope gemini',
  windowSerie({ id: 5 }, scopedHist, '5h', NOW, 120, 'gemini').map((p) => p.v), [20, 35]);
egal('windowSerie filtrée sur scope claude-gpt',
  windowSerie({ id: 5 }, scopedHist, '5h', NOW, 120, 'claude-gpt').map((p) => p.v), [0, 5]);
egal('scopeLabel court et long',
  [scopeLabel(''), scopeLabel('fable'), scopeLabel('claude-gpt'), scopeLabel('claude-gpt', { short: true })],
  ['Tout l’abonnement', 'Fable', 'Claude et GPT', 'Cl·GPT']);
egal('accountQuotaScopes groupe par portée pour Machines',
  accountQuotaScopes(google[0].quotas).map((g) => [g.scope, g.label, g.quotas.length]),
  [['gemini', 'Gemini', 2], ['claude-gpt', 'Claude et GPT', 2]]);

// -- importance ordering, backup classification, binding window & fold storage ---
egal('weeklyTokenTotal somme les tranches positives et ignore vide/null',
  [weeklyTokenTotal(null), weeklyTokenTotal([]), weeklyTokenTotal([10, 0, 25, -3])],
  [0, 0, 35]);

egal('isBackupProvider: explicit backup flag only (free/trial/local are not backup)',
  [
    isBackupProvider([{ provider: 'anthropic', plan: 'max' }]),
    isBackupProvider([{ provider: 'cursor', plan: 'Enterprise' }]),
    isBackupProvider([{ provider: 'openai', plan: 'free' }]),
    isBackupProvider([{ provider: 'mistral', plan: 'trial' }]),
    isBackupProvider([{ provider: 'local-llm', type: 'local', billing_tier: 'local' }]),
    isBackupProvider([{ provider: 'custom', backup: true }]),
  ],
  [false, false, false, false, false, true]);

const ordered = orderProvidersByImportance([
  { provider: 'openrouter', name: 'OpenRouter', backup: true, tokens7d: 500_000, bindingPct: 95 },
  { provider: 'zai', name: 'GLM', backup: false, tokens7d: 20_000, bindingPct: 61 },
  { provider: 'google', name: 'Google', backup: false, tokens7d: 500_000, bindingPct: 86 },
  { provider: 'cursor', name: 'Cursor', backup: true, tokens7d: 800_000, bindingPct: 39 },
  { provider: 'anthropic', name: 'Claude', backup: false, tokens7d: 180_000, bindingPct: 78 },
]);
egal('orderProvidersByImportance : principaux par jetons 7j puis secours à la fin',
  ordered.map((x) => x.provider),
  ['google', 'anthropic', 'zai', 'cursor', 'openrouter']);

const tied = orderProvidersByImportance([
  { provider: 'b', name: 'Beta', backup: false, tokens7d: 0, bindingPct: 10 },
  { provider: 'a', name: 'Alpha', backup: false, tokens7d: 0, bindingPct: 45 },
  { provider: 'c', name: 'Gamma', backup: false, tokens7d: 0, bindingPct: 45 },
]);
egal('orderProvidersByImportance : départage sans jetons par utilisation puis nom',
  tied.map((x) => x.provider),
  ['a', 'c', 'b']);

const bind = bindingQuota([
  { window: '5h', utilization: 2, resets_at: '2026-10-07T20:00:00Z' },
  { window: 'week', utilization: 86, resets_at: '2026-10-12T00:00:00Z' },
  { window: '5h', utilization: 86, resets_at: '2026-10-07T21:00:00Z' },
]);
egal('bindingQuota : plus forte utilisation puis échéance la plus proche',
  [bind.window, bind.utilization, bind.resets_at],
  ['5h', 86, '2026-10-07T21:00:00Z']);

egal('quotaTier: green below 70, orange from 70, dark orange from 85, red only at 100',
  [quotaTier(99, true), quotaTier(100, false), quotaTier(99.9, false), quotaTier(85, false),
   quotaTier(84.9, false), quotaTier(70, false), quotaTier(69.9, false), quotaTier(20, false)],
  ['stale', 'blocked', 'warn', 'warn', 'warm', 'warm', 'open', 'open']);

const storeMap = new Map();
const fakeStorage = {
  getItem: (k) => (storeMap.has(k) ? storeMap.get(k) : null),
  setItem: (k, v) => { storeMap.set(k, v); },
};
egal('readPlansFolded absent -> false', readPlansFolded(null), false);
egal('writePlansFolded absent -> false', writePlansFolded(null, true), false);
egal('writePlansFolded/readPlansFolded persiste la préférence',
  [writePlansFolded(fakeStorage, true), readPlansFolded(fakeStorage), storeMap.get(PLANS_FOLDED_KEY),
   writePlansFolded(fakeStorage, false), readPlansFolded(fakeStorage)],
  [true, true, '1', true, false]);

// -- pace severity, longest window, OpenRouter free requests & manual-only ordering ---
const inDays = (days) => new Date(NOW + days * 86400 * 1000).toISOString();
const inHours = (hours) => new Date(NOW + hours * 3600 * 1000).toISOString();

egal('levelTier: color from the consumed level alone, whatever the time left',
  [
    levelTier({ window: 'week', utilization: 80, resets_at: inDays(1) }),
    levelTier({ window: 'week', utilization: 80, resets_at: inDays(6) }),
    levelTier({ window: '5h', utilization: 95, resets_at: inHours(4) }),
    levelTier({ window: 'week', utilization: 50, resets_at: inDays(6) }),
    levelTier({ window: 'week', utilization: 100, resets_at: inDays(1) }),
    levelTier({ window: 'week', utilization: 80, resets_at: inDays(5) }, true),
    levelTier({ unit: 'amount', utilization: 12 }),
  ],
  ['warm', 'warm', 'warn', 'open', 'blocked', 'stale', 'open']);

egal('longestQuota picks week over hotter 5h window',
  longestQuota([
    { window: '5h', utilization: 92, resets_at: inHours(3) },
    { window: 'week', utilization: 40, resets_at: inDays(4) },
  ], NOW).window,
  'week');

const multiScopeLongest = longestQuota([
  { scope: 'gemini', window: '5h', utilization: 10, resets_at: inHours(3) },
  { scope: 'gemini', window: 'week', utilization: 0, resets_at: inDays(5) },
  { scope: 'claude-gpt', window: '5h', utilization: 20, resets_at: inHours(3) },
  { scope: 'claude-gpt', window: 'week', utilization: 80, resets_at: inDays(5) },
], NOW);
egal('longestQuota picks most loaded scope on the longest window',
  [multiScopeLongest.scope, multiScopeLongest.window, multiScopeLongest.utilization],
  ['claude-gpt', 'week', 80]);

egal('longestQuota prefers cycle over week and jour over 5h',
  [
    longestQuota([{ window: 'week', utilization: 70 }, { window: 'cycle', utilization: 39 }], NOW).window,
    longestQuota([{ window: '5h', utilization: 80 }, { window: 'jour', utilization: 12 }], NOW).window,
  ],
  ['cycle', 'jour']);

const critChoice = mostCriticalQuota([
  { window: '5h', utilization: 85, resets_at: inHours(0.5) },
  { window: 'week', utilization: 80, resets_at: inDays(5) },
], NOW);
egal('mostCriticalQuota prefers the higher level tier (85 % dark orange over 80 % orange)',
  [critChoice.window, critChoice.utilization],
  ['5h', 85]);

egal('openRouterRequests converts daily percentage to requests over 1000',
  [
    openRouterRequests({ window: 'jour', utilization: 0 }),
    openRouterRequests({ window: 'jour', utilization: 12.4 }),
    openRouterRequests({ window: 'jour', utilization: 100 }),
  ],
  [{ used: 0, limit: 1000 }, { used: 124, limit: 1000 }, { used: 1000, limit: 1000 }]);

egal('openRouterDaySeries keeps only today UTC readings, highest use per timestamp',
  openRouterDaySeries([7], { measurements: [
    { tool_account_id: 7, window: 'day', utilization: 90, measured_at: '2026-10-06T23:55:00Z' },
    { tool_account_id: 7, window: 'jour', utilization: 1.2, measured_at: '2026-10-07T00:05:00Z' },
    { tool_account_id: 7, window: 'day', utilization: 4.7, measured_at: '2026-10-07T00:10:00Z' },
    { tool_account_id: 8, window: 'day', utilization: 99, measured_at: '2026-10-07T00:10:00Z' },
    { tool_account_id: 7, window: '5h', utilization: 50, measured_at: '2026-10-07T01:00:00Z' },
    { tool_account_id: 7, window: 'day', utilization: 12.4, measured_at: '2026-10-07T13:00:00Z' },
  ] }, NOW),
  { points: [
      { t: Date.parse('2026-10-07T00:05:00Z'), used: 12 },
      { t: Date.parse('2026-10-07T00:10:00Z'), used: 47 },
      { t: Date.parse('2026-10-07T13:00:00Z'), used: 124 },
    ], limit: 1000, start: Date.parse('2026-10-07T00:00:00Z') });

egal('openRouterDaySeries is null without a reading today',
  openRouterDaySeries([7], { measurements: [
    { tool_account_id: 7, window: 'day', utilization: 90, measured_at: '2026-10-06T23:55:00Z' },
  ] }, NOW),
  null);

egal('isManualOnlyProvider detects server set and account flag',
  [
    isManualOnlyProvider([{ provider: 'cursor', manual_only: false }], new Set(['cursor'])),
    isManualOnlyProvider([{ provider: 'cursor', manual_only: true }], null),
    isManualOnlyProvider([{ provider: 'anthropic', manual_only: false }], new Set(['cursor'])),
  ],
  [true, true, false]);

const orderedThreeGroups = orderProvidersByImportance([
  { provider: 'cursor', name: 'Cursor', backup: true, manualOnly: true, tokens7d: 900_000, bindingPct: 40 },
  { provider: 'openrouter', name: 'OpenRouter Free', backup: true, manualOnly: false, tokens7d: 50_000, bindingPct: 12 },
  { provider: 'zai', name: 'GLM', backup: false, manualOnly: false, tokens7d: 20_000, bindingPct: 61 },
  { provider: 'anthropic', name: 'Claude', backup: false, manualOnly: false, tokens7d: 180_000, bindingPct: 78 },
  { provider: 'custom', name: 'Custom', backup: false, manualOnly: true, tokens7d: 500_000, bindingPct: 10 },
]);
egal('orderProvidersByImportance places manual-only accounts at the far right after backup',
  orderedThreeGroups.map((x) => x.provider),
  ['anthropic', 'zai', 'openrouter', 'cursor', 'custom']);

setAppLanguage('fr');
egal('accountManualOnlyToggle returns FR labels and next state',
  [
    accountManualOnlyToggle({ label: 'Cursor', manual_only: false }).label,
    accountManualOnlyToggle({ label: 'Cursor', manual_only: false }).next,
    accountManualOnlyToggle({ label: 'Cursor', manual_only: true }).label,
    accountManualOnlyToggle({ label: 'Cursor', manual_only: true }).next,
  ],
  ['Choisi d’office', true, 'Seulement si on le nomme', false]);
setAppLanguage('en');
egal('accountManualOnlyToggle returns EN labels',
  [
    accountManualOnlyToggle({ label: 'Cursor', manual_only: false }).label,
    accountManualOnlyToggle({ label: 'Cursor', manual_only: true }).label,
  ],
  ['Picked by default', 'Only when named']);
setAppLanguage('fr');

// -- 7-day credit curve: percentage points burned per 4 h bucket ---------------------
// Six buckets of one hour ending at NOW keep the cases readable.
const HOUR_MS = 3600 * 1000;
const at = (hoursAgo) => new Date(NOW - hoursAgo * HOUR_MS).toISOString();
const reading = (id, scope, window, hoursAgo, utilization) =>
  ({ tool_account_id: id, scope, window, utilization, measured_at: at(hoursAgo) });
const grid = { buckets: 6, bucketMs: HOUR_MS };

const steady = { measurements: [
  reading(1, '', 'week', 7, 10),   // before the 7 "days": baseline only
  reading(1, '', 'week', 5.5, 12), // bucket 0: +2
  reading(1, '', 'week', 4.5, 15), // bucket 1: +3
  reading(1, '', 'week', 4.2, 15), // bucket 1: +0
  reading(1, '', 'week', 0.5, 16), // bucket 5: +1, the rise of the gap lands on the later reading
  reading(2, '', 'week', 0.5, 90), // another account: not ours
  reading(1, '', '5h', 0.5, 80),   // another window: not this curve
] };
egal('weekCreditBurn: rises per bucket, gaps stay null, foreign rows ignored',
  weekCreditBurn([1], steady, 'week', NOW, grid),
  [2, 3, null, null, null, 1]);

const reset = { measurements: [
  reading(1, '', 'week', 5.5, 97),
  reading(1, '', 'week', 4.5, 100),
  reading(1, '', 'week', 3.5, 0),  // reset: restarts from 0, nothing negative
  reading(1, '', 'week', 2.5, 4),
  reading(1, '', 'week', 1.5, 3.5), // sliding ease: counts nothing
  reading(1, '', 'week', 0.5, 5),
] };
egal('weekCreditBurn: a reset or a fall restarts from the new value, never negative',
  weekCreditBurn([1], reset, 'week', NOW, grid),
  [0, 3, 0, 4, 0, 1.5]);

const scopes = { measurements: [
  reading(5, '', 'week', 5.5, 20),
  reading(5, '', 'week', 4.5, 26),       // the old account-wide scope, until bucket 1
  reading(5, 'gemini', 'week', 2.5, 77),
  reading(5, 'gemini', 'week', 1.5, 78),
  reading(5, 'claude-gpt', 'week', 2.5, 40),
  reading(5, 'claude-gpt', 'week', 1.5, 45),
  reading(5, 'gemini', 'week', 0.5, 81),
  reading(5, 'claude-gpt', 'week', 0.5, 46),
] };
egal('weekCreditBurn: several scopes keep the most loaded bucket; scope filter keeps one',
  [weekCreditBurn([5], scopes, 'week', NOW, grid),
   weekCreditBurn([5], scopes, 'week', NOW, { ...grid, scope: 'gemini' })],
  [[0, 6, null, 0, 5, 3], [null, null, null, 0, 1, 3]]);

const cursorFlat = { measurements: [0, 1, 2, 3, 4, 5].map((k) => reading(4, '', 'cycle', 5.5 - k, 39)) };
egal('weekCreditBurn: a cycle that does not move stays flat at zero',
  weekCreditBurn([4], cursorFlat, 'cycle', NOW, grid),
  [0, 0, 0, 0, 0, 0]);

egal('weekCreditBurn: nothing readable gives null',
  [weekCreditBurn([1], null, 'week', NOW, grid), weekCreditBurn([1], { measurements: [] }, 'week', NOW, grid),
   weekCreditBurn([9], steady, 'week', NOW, grid)],
  [null, null, null]);

egal('creditCurveSummary skips the gaps of a curve',
  [creditCurveSummary([2, null, 3, 1]), creditCurveSummary(null)],
  [{ total: 6, peak: 3 }, null]);

egal('scopeCreditCurves: one curve per scope, each with its own peak and total',
  scopeCreditCurves(['gemini', 'claude-gpt'], [5], scopes, 'week', NOW, grid),
  [{ scope: 'gemini', points: [null, null, null, 0, 1, 3], total: 4, peak: 3 },
   { scope: 'claude-gpt', points: [null, null, null, 0, 5, 1], total: 6, peak: 5 }]);

egal('scopeCreditCurves: fewer than two readable scopes is not a multi-scope sheet',
  [scopeCreditCurves(['gemini'], [5], scopes, 'week', NOW, grid),
   scopeCreditCurves(['gemini', 'autre'], [5], scopes, 'week', NOW, grid),
   scopeCreditCurves(null, [5], scopes, 'week', NOW, grid),
   // a duplicate scope counts once
   scopeCreditCurves(['gemini', 'gemini', 'claude-gpt'], [5], scopes, 'week', NOW, grid)],
  [null, null, null,
   [{ scope: 'gemini', points: [null, null, null, 0, 1, 3], total: 4, peak: 3 },
    { scope: 'claude-gpt', points: [null, null, null, 0, 5, 1], total: 6, peak: 5 }]]);

egal('stackedScopeCurves: each scope uses its own vertical scale, preserving order and gaps',
  stackedScopeCurves([
    { scope: 'gemini', points: [null, 0, 3.1, 6.2], total: 9.3, peak: 6.2 },
    { scope: 'claude-gpt', points: [null, 0, 40, 20], total: 60, peak: 40 },
  ]),
  [
    { scope: 'gemini', cls: 'a', peak: 6.2, scale: 6.2, points: [null, 0, 3.1, 6.2], ratios: [null, 0, 0.5, 1] },
    { scope: 'claude-gpt', cls: 'b', peak: 40, scale: 40, points: [null, 0, 40, 20], ratios: [null, 0, 1, 0.5] },
  ]);

egal('stackedScopeCurves: flat-zero curve falls back to scale 1, empty input returns []',
  [stackedScopeCurves([{ scope: 'gemini', points: [0, null, 0], total: 0, peak: 0 }]),
   stackedScopeCurves([]),
   stackedScopeCurves(null)],
  [
    [{ scope: 'gemini', cls: 'a', peak: 0, scale: 1, points: [0, null, 0], ratios: [0, null, 0] }],
    [],
    [],
  ]);

console.log(echecs ? `ROUGE — ${echecs} échec(s) sur ${cas}` : `VERT — ${cas} cas`);
process.exit(echecs ? 1 : 0);
