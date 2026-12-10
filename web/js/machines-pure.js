/*
 * Agora v2 — the user's interface, machines-pure.js:
 * the logic of the "Machines" screen (formerly "Postes"): the inventory folded when
 * everything is confirmed, sessions summarized (by state, by repository) instead of listed
 * one by one, what sessions can do shown once per tool. Also the box of each repository and
 * the approval question at spawn.
 * The model choice (search, short list) of a spawn (no more mode).
 * The order of the proposed tools (the server's) and the default choice, which is never a
 * deprecated tool.
 * Removing a machine: reason (1 to 300), label of each refusal, summary of success, and only
 * the removed machines of a `?retired=true` page (the server also puts the active ones back
 * there).
 * One card per machine: session rings, bar per repository, inventory footer, line under the
 * title.
 * A checked repository missing from disk (`manquant`) and the spawn refusal that goes with
 * it (409 `depot_manquant`).
 * The two-door "Participants" window (invite, spawn): cards, filter, repository index,
 * sentence and footer.
 * The effort field of a spawn (select or free field per tool, prefilled with Agora's
 * default).
 *
 * Pure logic (neither DOM nor network; imports only the translation, `tp` and `tn` of
 * i18n-pure.js): unit tests in tests/front/machines.test.mjs, depots-576.test.mjs,
 * lancement-597.test.mjs, lancement-579.test.mjs, postes-617.test.mjs,
 * manquants-631.test.mjs, fenetre-673.test.mjs and effort-lancement-95.test.mjs.
 */

import { tn, tp } from './i18n-pure.js';
import { groupByScope, prevails, scopeLabel } from './plan-metering.js';

/** Groups an account's quota rows by scope, each with its localized label. */
export function accountQuotaScopes(quotas) {
  return groupByScope(quotas).map(({ scope, quotas: items }) => ({
    scope,
    label: scopeLabel(scope),
    quotas: items,
  }));
}

/** Whether the readings of an account say how full it is (a full window says nothing once reset). */
function fillingKnown(quotas, nowMs) {
  return (quotas || []).some((q) => q && q.utilization != null
    && (q.utilization < 100 || !q.resets_at || Date.parse(q.resets_at) > nowMs));
}

/**
 * The accounts of the Subscriptions screen: those of a provider whose filling is known. Agora
 * never picks the others by itself, and has nothing to show of them; they keep running when
 * named. The only subscription of its owner always shows.
 */
export function shownAccounts(accounts, nowMs) {
  const all = accounts || [];
  if (new Set(all.map((c) => c.provider)).size <= 1) return all;
  const known = new Set(all.filter((c) => fillingKnown(c.quotas, nowMs)).map((c) => c.provider));
  return all.filter((c) => known.has(c.provider));
}

/** "3 sessions": the agreeing count (`tn`), in the interface language. */
const s = (base, n) => tn(base, n);
const hasRepo = (r) => !!r && r !== '-';

/**
 * The sessions of a machine counted by repository: the most populated first, then by name;
 * sessions without a repository last (`depot: null`).
 */
export function sessionsByRepo(sessions) {
  const m = new Map();
  for (const x of sessions || []) {
    const k = hasRepo(x.repo) ? x.repo : null;
    m.set(k, (m.get(k) || 0) + 1);
  }
  return [...m].map(([repo, n]) => ({ depot: repo, n })).sort((a, b) => {
    if ((a.depot === null) !== (b.depot === null)) return a.depot === null ? 1 : -1;
    return b.n - a.n || String(a.depot).localeCompare(String(b.depot));
  });
}

// Each state, in order, and the key of its agreeing count (`_one` / `_many`).
const STATE_LABELS = [['ecoute', 'machines.state_listening'], ['occupee', 'machines.state_busy'],
  ['injoignable', 'machines.state_unreachable']];

/**
 * The sessions of a machine counted by state, in the order of the states: `[{etat, n,
 * texte}]` ("2 do not receive"), without absent states.
 */
export function machineSessionStates(states) {
  const l = states || [];
  const n = (e) => l.filter((x) => x === e).length;
  return STATE_LABELS.filter(([e]) => n(e)).map(([e, base]) => ({ etat: e, n: n(e), texte: tn(base, n(e)) }));
}

/** "16 sessions: 14 listening, 2 not receiving": the link to Sessions. */
export function machineSessionsSummary(states) {
  const l = states || [];
  if (!l.length) return tp('machines.no_session');
  return `${s('machines.sessions', l.length)} : ` + machineSessionStates(l).map((x) => x.texte).join(', ');
}

/**
 * What reachable sessions can do, one line per tool: `{outil, n, oui, non, pareil, exemple,
 * attente}`. `oui`/`non`: the counts of the first session; `pareil`: all its sessions say
 * the same; `exemple`: the capabilities of the first (the unfoldable detail); `attente`:
 * what can be expected from the tool (that of the first session). A session without a
 * declaration does not count.
 */
export function capabilitiesByTool(sessions) {
  const par = new Map();
  for (const x of sessions || []) {
    if (x.etat === 'injoignable') continue;
    const capabilities = Object.entries(x.capacites || {});
    if (!capabilities.length) continue;
    const key = capabilities.map(([id, e]) => `${id}=${e.state === 'yes' ? 1 : 0}`).sort().join('|');
    if (!par.has(x.outil)) {
      par.set(x.outil, { outil: x.outil, n: 0, cle: key, pareil: true, exemple: x.capacites,
        attente: x.attente || null,
        oui: capabilities.filter(([, e]) => e.state === 'yes').length,
        non: capabilities.filter(([, e]) => e.state !== 'yes').length });
    }
    const o = par.get(x.outil);
    o.n += 1;
    if (o.cle !== key) o.pareil = false;
  }
  return [...par.values()].map(({ cle: key, ...o }) => o);
}

// -- approval per repository
// -----------------------------------------------------------------
//
// The user wanted a checkbox that makes them go repository by repository, and that checkbox
// is authoritative. What the server says (GET /v3/machines, `machines[].repositories[]`):
// `state` is the box alone (`confirmed`, `excluded`, `detected`: never touched); `checked`,
// the approval (the box, or a trusted root); `under_root`, the root that approves it without
// any action; `declared: false`, the machine no longer declares it. The box is
// authoritative: unchecking a repository under a trusted root EXCLUDES it (`excluded`), the
// root no longer approves it; rechecking it confirms it for itself. Option of a confirmed
// root: "trust new repositories" (`trust_new`). At spawn: 409
// `repository_needs_approval`, which the spawn dialog
// (participant-picker.js) offers to approve in one click.
// Tests: tests/front/depots-576.test.mjs.

// A comparable path: on Windows (drive letter), backslashes and case-insensitive, like
// `cle_depot` of the server; without a trailing separator.
const RE_READER = /^[A-Za-z]:/;
function comparable(filePath) {
  let c = String(filePath || '');
  if (RE_READER.test(c)) c = c.replace(/\//g, '\\').toLowerCase();
  while (c.length > 1 && /[\\/]$/.test(c) && !/^[a-z]:\\$/.test(c)) c = c.slice(0, -1);
  return c;
}

/**
 * The root (among `racines`, paths) that contains `chemin`, the deepest one, or null. By
 * components (`/home/a` does not contain `/home/ab`), case-insensitive on Windows.
 */
export function underRoot(filePath, roots) {
  const c = comparable(filePath);
  if (!c) return null;
  let better = null;
  for (const r of roots || []) {
    const k = comparable(r);
    if (!k) continue;
    const separator = RE_READER.test(k) ? '\\' : '/';
    const within = c === k || c.startsWith(k.endsWith(separator) ? k : k + separator);
    if (within && (!better || k.length > comparable(better).length)) better = r;
  }
  return better;
}

/**
 * The confirmed roots that carry the "trust new repositories" option
 * (`inventory.roots[]`).
 */
export function trustedRoots(roots) {
  return (roots || []).filter((r) => r && r.state === 'confirmed' && r.trust_new)
    .map((r) => r.path);
}

/**
 * The box of a repository: `coche` (approved), `vers` (the state a click posts), `classe` of
 * the line, `etiquette` [text, class] or null, visible `note` (the root that approves it,
 * what unchecking does) and `aide` (tooltip). `confiance`: the trusted roots of the machine.
 */
export function repoSlot(d, trust) {
  const checked = !!d.checked;
  const declare = d.declared !== false;
  const tools = (d.tools || []).join(', ') || tp('machines.the_tool');
  let tagLabel = null;
  let note = null;
  let help;
  if (checked && d.under_root) {
    note = tp('machines.depot_by_root', { racine: d.under_root });
    help = tp('machines.depot_by_root_tip', { racine: d.under_root, outils: tools });
  } else if (checked) {
    help = tp('machines.depot_checked_tip', { outils: tools });
  } else if (d.state === 'excluded') {
    tagLabel = [tp('machines.depot_unchecked'), 'faint'];
    const r = underRoot(d.key || d.path, trust);
    if (r) note = tp('machines.depot_excluded_from_root', { racine: r });
    help = tp('machines.depot_unchecked_tip', { outils: tools, malgre: r ? tp('machines.depot_despite_root', { racine: r }) : '' });
  } else {
    tagLabel = declare ? [tp('machines.depot_to_approve'), 'nonoff'] : null;
    help = tp('machines.depot_unapproved_tip');
  }
  if (d.missing) {
    return { coche: checked, vers: checked ? 'excluded' : 'confirmed', classe: 'manquant', etiquette: null,
      note: tp('machines.missing_note'),
      aide: tp('machines.missing_tip') };
  }
  if (!declare) {
    tagLabel = [tp('machines.depot_no_longer'), 'faint'];
    help += tp('machines.depot_no_longer_more');
  }
  const cssClass = !declare || d.state === 'excluded' ? 'exclu' : (checked ? '' : 'a-confirmer');
  return { coche: checked, vers: checked ? 'excluded' : 'confirmed', classe: cssClass, etiquette: tagLabel, note, aide: help };
}

/**
 * Per-repository ZDR toggle: ZDR is required by default unless the server
 * explicitly sets `zdr_required: false`. Clicking toggles `repository_zdr`
 * between `excluded` (ZDR not required) and `confirmed` (ZDR required).
 */
export function repoZdrToggle(d) {
  const required = d?.zdr_required !== false;
  const depot = d?.name || d?.key || '';
  return {
    required,
    to: required ? 'excluded' : 'confirmed',
    label: tp(required ? 'machines.zdr_required' : 'machines.zdr_not_required'),
    ariaLabel: tp(required ? 'machines.zdr_relax_aria' : 'machines.zdr_require_aria', { depot }),
    tip: tp(required ? 'machines.zdr_required_tip' : 'machines.zdr_not_required_tip'),
    cssClass: required ? 'dp-zdr required' : 'dp-zdr exempt',
  };
}

/**
 * Per-account manual-only toggle: accounts are eligible for automatic arbitration by
 * default unless the owner explicitly sets `manual_only: true`.
 */
export function accountManualOnlyToggle(c) {
  const manualOnly = c?.manual_only === true;
  const label = c?.label || c?.provider_label || c?.provider || '';
  return {
    manualOnly,
    next: !manualOnly,
    label: tp(manualOnly ? 'machines.manual_only_on' : 'machines.manual_only_off'),
    ariaLabel: tp(manualOnly ? 'machines.manual_only_disable_aria' : 'machines.manual_only_enable_aria', { compte: label }),
    tip: tp(manualOnly ? 'machines.manual_only_on_tip' : 'machines.manual_only_off_tip'),
    cssClass: manualOnly ? 'cp-manual on' : 'cp-manual',
  };
}

/**
 * Provider suspension toggle shown on each account card (#121): suspension holds for the
 * whole provider (every card of that provider shows it), and a suspended provider is never
 * used by Agora, neither by arbitration nor by an explicit --tool / --model, until the
 * owner resumes it.
 */
export function accountSuspendToggle(c) {
  const suspended = c?.suspended === true;
  const fournisseur = c?.provider_label || c?.provider || c?.label || '';
  return {
    suspended,
    next: !suspended,
    label: tp(suspended ? 'machines.suspended_on' : 'machines.suspended_off', { fournisseur }),
    ariaLabel: tp(suspended ? 'machines.suspended_resume_aria' : 'machines.suspended_suspend_aria', { fournisseur }),
    tip: tp(suspended ? 'machines.suspended_on_tip' : 'machines.suspended_off_tip', { fournisseur }),
    cssClass: suspended ? 'cp-suspend on' : 'cp-suspend',
  };
}

/**
 * The owner's marks on a subscription (#211): ZDR yes or no (clicking the mark in place
 * lifts it: not said), supervised by a company or not. Each button carries the body it
 * posts to `/ui/tool-accounts/{id}/marks`.
 */
export function accountMarkToggles(c) {
  const compte = c?.label || c?.provider_label || c?.provider || '';
  const zdr = c?.zdr === 'yes' || c?.zdr === 'no' ? c.zdr : 'unknown';
  const supervised = c?.supervised === true;
  const state = tp(`machines.zdr_mark_${zdr}`);
  const cssClass = (on) => (on ? 'cp-mark on' : 'cp-mark');
  return {
    zdrTip: tp('machines.zdr_mark_tip', { etat: state }),
    zdr: ['yes', 'no'].map((value) => ({
      on: zdr === value,
      label: tp(`machines.${value}_word`),
      ariaLabel: tp('machines.zdr_mark_aria', { compte, valeur: tp(`machines.${value}_word`) }),
      cssClass: cssClass(zdr === value),
      body: { zdr: zdr === value ? 'unknown' : value },
    })),
    supervised: {
      on: supervised,
      label: `${supervised ? '✓' : '+'} ${tp('machines.supervised')}`,
      ariaLabel: tp('machines.supervised_aria', { compte }),
      tip: tp('machines.supervised_tip'),
      cssClass: cssClass(supervised),
      body: { supervised: !supervised },
    },
  };
}

// -- a checked repository missing from disk
// --------------------------------------------------
//
// Contract: `machines[].repositories[].missing`: checked (`state: "confirmed"`) but absent
// from the last discovery; `state` and `checked` unchanged, the box can still be unchecked.
// `machines[].missing_repositories`: their number. A spawn towards it: 409
// `depot_manquant`. A server that does not say `missing` keeps the former display ("no
// longer declared").
// Tests: tests/front/manquants-631.test.mjs.

/** The tag of a machine card: "6 absents du disque", or null. */
export function missingTag(n) {
  const k = Math.max(0, Math.floor(Number(n) || 0));
  return k ? s('machines.missing', k) : null;
}

/**
 * The spawn refused because the targeted repository is absent from disk (409
 * `depot_manquant`), said plainly; null for any other refusal. `body`: what was sent
 * (`machine`, `repository` or `folder`).
 */
export function missingRefusal(err, body) {
  const b = err && err.body;
  if (!err || err.status !== 409 || !b || b.error !== 'depot_manquant') return null;
  const c = body || {};
  const key = typeof b.why === 'string' ? (/le dépôt (.+?) est coché sur/.exec(b.why) || [])[1] : null;
  const what = c.repository ? tp('machines.missing_repo_named', { depot: c.repository })
    : c.folder ? tp('machines.missing_repo_folder', { dossier: c.folder })
      : key ? tp('machines.missing_repo_key', { depot: key }) : tp('machines.missing_repo_this');
  return tp('machines.missing_repo_msg', { quoi: what,
    machine: c.machine ? tp('machines.missing_on_machine', { machine: c.machine }) : '' });
}

/**
 * The "trust new repositories" option of a confirmed root (null for another: it would not
 * serve).
 */
export function rootOption(r) {
  if (!r || r.state !== 'confirmed') return null;
  const checked = !!r.trust_new;
  return { coche: checked, vers: checked ? 'excluded' : 'confirmed',
    libelle: tp('machines.trust_new'),
    note: checked ? tp('machines.trust_new_note') : null,
    aide: tp('machines.trust_new_tip', { racine: r.path }) };
}

/**
 * Repositories filed under their root (the deepest in the inventory), in inventory order,
 * then those outside any root (`racine` null). Roots and repositories as served. A confirmed root without a repository stays
 * (its option applies to future ones); another, empty, disappears. Within a group: declared
 * repositories first, then by name; a missing one keeps its place among the declared. At the
 * top, repositories to approve (declared, unchecked: `aApprouver`), then the others
 * (`approuves`); `depots` puts them end to end. An ignored (`ignored`) and unchecked
 * repository leaves both lists for `ignores` (outside `depots`); the interface files them
 * under "Ignorés".
 */
export function repoGroups(repos, roots) {
  const rs = (roots || []).filter((r) => r && r.path && r.state !== 'absent');
  const par = new Map(rs.map((r) => [r.path, []]));
  const outside = [];
  for (const d of repos || []) {
    const r = underRoot(d.key || d.path, rs.map((x) => x.path));
    (r === null ? outside : par.get(r)).push(d);
  }
  const relegated = (d) => d.declared === false && !d.missing;
  const sortBy = (a, b) => relegated(a) - relegated(b)
    || String(a.name).localeCompare(String(b.name), 'fr', { sensitivity: 'base' });
  const group = (root, l) => {
    const ignored = (d) => !!d.ignored && !d.checked;
    const pendingWait = (d) => d.declared !== false && !d.checked;
    const toApprove = l.filter((d) => !ignored(d) && pendingWait(d)).sort(sortBy);
    const approved = l.filter((d) => !ignored(d) && !pendingWait(d)).sort(sortBy);
    const ignoredOnes = l.filter(ignored).sort(sortBy);
    return { racine: root, aApprouver: toApprove, approuves: approved, ignores: ignoredOnes, depots: [...toApprove, ...approved] };
  };
  const out = rs.filter((r) => par.get(r.path).length || r.state === 'confirmed')
    .map((r) => group(r, par.get(r.path)));
  if (outside.length) out.push(group(null, outside));
  return out;
}

/**
 * The spawn refused for lack of approval (409 `repository_needs_approval`): `{machine,
 * tool, repository, key, path}` to offer approving it, or null for any other refusal. `err`: the error of
 * `api()` (`status`, `body`).
 */
export function approvalRequested(err) {
  const b = err && err.body;
  if (!err || err.status !== 409 || !b || b.error !== 'repository_needs_approval' || !b.machine_id || !b.key) return null;
  return { machine_id: b.machine_id, machine: b.machine, tool: b.tool || null, repository: b.repository || null, key: b.key,
    path: b.path || b.key };
}

/** What "Trust this repository" posts (POST /v3/ui/machines/choices). */
export function approvalBody(a) {
  return { machine_id: a.machine_id, kind: 'repository', key: a.key, state: 'confirmed' };
}

/**
 * Does a folder chosen in the browser await an approval? Like the server
 * (`repository_needs_approval`): it counts as the declared repository containing it (the
 * deepest); else, if it is itself a repository, what the machine says of it; else null (the
 * machine will decide). `details`: `repository_details` of the offer; `chosen`:
 * `{to_approve, repository}` read in the browser.
 */
export function folderApproval(filePath, details, chosen) {
  const withIt = (details || []).filter((d) => d && d.path);
  const r = underRoot(filePath, withIt.map((d) => d.path));
  if (r !== null) return !!withIt.find((d) => d.path === r).to_approve;
  if (chosen && chosen.repository) return !!chosen.to_approve;
  return null;
}

/**
 * The neutral line of the spawn note (no more "the spawn will fail" warning: the 409 offers
 * to approve).
 */
export const toApproveNote = () => tp('machines.note_approve');

// -- model (search) of a spawn
// ---------------------------------------------------------------
//
// A tool can declare ~256 models (labels up to 60 characters). The selector only shows a
// short list; without a choice, no field is sent: it is the tool's default. No more spawn
// mode (`plan`, `ask` removed): every spawned session works as a full agent, no body carries
// `mode` nor `modes`.

/** Label of a model, bounded like the server (`MODEL_LABEL_MAX`). */
export const MODEL_LABEL_MAX = 60;

/**
 * The catalogue as the offer carries it (`{id, label, default}`), in order: empty
 * identifier, unknown shape and duplicate discarded; only the first `default` is kept.
 */
export function modelCatalog(raw) {
  const out = [];
  const seenOnes = new Set();
  let defaultTaken = false;
  for (const m of raw || []) {
    if (!m || typeof m !== 'object') continue;
    const id = typeof m.id === 'string' ? m.id.trim().slice(0, 100) : '';
    if (!id || seenOnes.has(id)) continue;
    seenOnes.add(id);
    const lib = (typeof m.label === 'string' ? m.label.trim() : '').slice(0, MODEL_LABEL_MAX);
    const fallback = !!m.default && !defaultTaken;
    defaultTaken = defaultTaken || !!m.default;
    out.push({ id, label: lib || id.split('/').pop(), default: fallback });
  }
  return out;
}

/**
 * Agora's default model for the tool of an offer (`agora_model`, set in agora.yaml), if it
 * is in the catalogue of its machine: the id of a model of this catalogue, or null.
 */
export function agoraModel(catalogue, agora) {
  const a = typeof agora === 'string' ? agora.trim() : '';
  if (!a) return null;
  return modelCatalog(catalogue).some((m) => m.id === a) ? a : null;
}

/**
 * The model on which an offer's selector opens: Agora's default if it is in the catalogue,
 * otherwise '' (the tool's default).
 */
export function initialModel(offer) {
  const o = offer || {};
  return agoraModel(o.models, o.agora_model) || '';
}

/**
 * The label of a catalogue line: "· Agora default" for Agora's default, "· default" for that
 * of the tool.
 */
function lineLabel(m, agora) {
  if (agora && m.id === agora) return tp('machines.model_agora_default', { nom: m.label });
  return m.default ? tp('machines.model_default', { nom: m.label }) : m.label;
}

/**
 * The label of the closed button. Without a choice (or a choice gone from the catalogue):
 * the tool's default, named when known. A chosen model that IS the default says "· default";
 * Agora's default (`agora`), "· Agora default".
 */
export function chosenModelLabel(catalogue, chosen, agora) {
  const cat = modelCatalog(catalogue);
  const d = cat.find((m) => m.default) || null;
  const m = chosen ? cat.find((x) => x.id === chosen) : null;
  if (!m) return d ? tp('machines.tool_default_named', { nom: d.label }) : tp('machines.tool_default');
  return lineLabel(m, agoraModel(cat, agora));
}

/** Under the list: nothing if it is complete; otherwise how many to narrow down. */
export function listText(result) {
  const r = result || { lignes: [], reste: 0 };
  if (!r.lignes.length) return tp('machines.no_model');
  if (!r.reste) return '';
  return tn('machines.model_others', r.reste);
}

/**
 * Where to place the highlight at opening: the current choice, else the first line. Empty
 * `id`: the tool's default.
 */
export function currentIndex(lines, id) {
  const i = (lines || []).findIndex((l) => l.id === (id || ''));
  if (i >= 0) return i;
  return lines && lines.length ? 0 : -1;
}

/**
 * The keyboard of the open selector. `etat`: `{index, n, requete}`. `action`: `rien` (the
 * highlight may have moved), `choisir`, `effacer` (Escape with a search: empty it, do not
 * close), `fermer`.
 */
export function pickerKey(state, key) {
  const n = state.n || 0;
  const index = state.index;
  if (key === 'ArrowDown') {
    if (!n) return { index: -1, action: 'rien' };
    return { index: index < 0 ? 0 : Math.min(n - 1, index + 1), action: 'rien' };
  }
  if (key === 'ArrowUp') {
    if (!n) return { index: -1, action: 'rien' };
    return { index: index <= 0 ? 0 : index - 1, action: 'rien' };
  }
  if (key === 'Home') return { index: n ? 0 : -1, action: 'rien' };
  if (key === 'End') return { index: n ? n - 1 : -1, action: 'rien' };
  if (key === 'Enter') {
    if (index >= 0 && index < n) return { index, action: 'choisir' };
    return { index, action: 'rien' };
  }
  if (key === 'Escape') {
    if (state.requete) return { index: n ? 0 : -1, action: 'effacer' };
    return { index, action: 'fermer' };
  }
  return { index, action: 'rien' };
}

/**
 * The model identifier to send, or null (tool default, or outside the catalogue).
 */
export function sentModel(model, catalogue) {
  const m = typeof model === 'string' ? model.trim() : '';
  if (!m) return null;
  return modelCatalog(catalogue).some((x) => x.id === m) ? m : null;
}

/**
 * The model of a spawn as the server must read it: the chosen id; '' ("Tool default" chosen
 * while Agora has a default for the tool: without it, the server would apply Agora's); or
 * null (no field: nothing to distinguish).
 */
export function creationModel(model, catalogue, agora) {
  const mid = sentModel(model, catalogue);
  if (mid) return mid;
  return agoraModel(catalogue, agora) ? '' : null;
}

/**
 * The `model` field of the body of POST …/launch, according to `creationModel`: absent,
 * the server applies Agora's default if it has one, else the tool serves its own. Never a
 * `mode`.
 */
export function launchFields(model, catalogue, agora = null) {
  const mid = creationModel(model, catalogue, agora);
  return mid !== null ? { model: mid } : {};
}

// -- the effort at spawn
// ---------------------------------------------------------------------
//
// The effort (reasoning) level is chosen in the "Role and brief" column, like the model.
// What the offer carries (GET /v3/ui/launch): `efforts`, the closed list of levels
// (claude-code: `claude --effort`), or null when the tool takes any well-formed level
// (zcode: a free field), or [] when it takes none at spawn (cursor: no field), and
// `default_effort`, Agora's default for the tool (set in agora.yaml), which
// prefills. A server that says nothing keeps the former form (no field).
// Tests: tests/front/effort-lancement-95.test.mjs.

/** The shape of a level, the server's (`RE_RAISONNEMENT` of the domain). */
export const EFFORT_SHAPE = /^[A-Za-z0-9_][A-Za-z0-9_-]{0,39}$/;
/** The length of the free field, that of the body the server accepts. */
export const EFFORT_MAX = 40;

/**
 * The effort field of an offer: `{genre: 'liste', options, defaut}` (a select), `{genre:
 * 'libre', defaut}` (a prefilled text field) or null (no field for this tool). `defaut`: the
 * preset value: Agora's default if allowed, else '' (the tool's default).
 */
export function effortField(offer) {
  const o = offer || {};
  const raw = typeof o.default_effort === 'string' ? o.default_effort.trim() : '';
  const allowed = (v) => typeof v === 'string' && EFFORT_SHAPE.test(v);
  const fallback = allowed(raw) ? raw : '';
  if (Array.isArray(o.efforts)) {
    const options = o.efforts.filter(allowed);
    if (!options.length) return null;
    return { genre: 'liste', options, defaut: options.includes(fallback) ? fallback : '' };
  }
  if (o.efforts === null) return { genre: 'libre', defaut: fallback };
  return null;
}

/**
 * What the body of POST …/launch carries: `{reasoning: v}` as soon as a value is set
 * (chosen or prefilled); nothing otherwise, and the server then applies Agora's default,
 * else the tool's. A malformed value goes as is: the server refuses it (422), the chip shows
 * it; the front end does not guess.
 */
export function bodyEffort(value) {
  const v = typeof value === 'string' ? value.trim().slice(0, EFFORT_MAX) : '';
  return v ? { reasoning: v } : {};
}

// -- order of tools and default choice
// --------------------------------------------------------
//
// The server already sorts (non-deprecated, then decreasing level, then name): offers and
// unavailable of GET /v3/ui/launch, installations and inventory of GET /v3/machines. The
// front end keeps this order. The first proposed tool (no choice made yet) is never a
// deprecated one; a deprecated one alone, or already chosen by the user, stays selectable.

/**
 * The readable mark of a deprecated tool, in the interface language (a function, the
 * language can change after loading).
 */
export const deprecatedMark = () => tp('machines.deprecated');

/** The displayed name, with the mark when the server says the tool is deprecated. */
export function toolLabel(name, deprecated) {
  const n = name || '—';
  return deprecated ? tp('machines.tool_deprecated', { nom: n }) : n;
}

/**
 * The tools of `vus`, in the order of the `references` (offers then unavailable, already
 * sorted). A tool absent from these lists follows, at its first encounter. Not re-ranked by
 * another criterion.
 */
export function toolOrder(seenOnes, referenceList) {
  const rank = new Map();
  for (const o of referenceList || []) {
    const id = o && o.tool;
    if (id && !rank.has(id)) rank.set(id, rank.size);
  }
  const view = [];
  const seen = new Set();
  for (const id of seenOnes || []) {
    if (!id || seen.has(id)) continue;
    seen.add(id);
    view.push(id);
  }
  const knownList = view.filter((id) => rank.has(id)).sort((a, b) => rank.get(a) - rank.get(b));
  return [...knownList, ...view.filter((id) => !rank.has(id))];
}

/**
 * The tool choice. `garder`: a choice already made, kept even if deprecated, as long as it
 * is still proposed and allowed. Otherwise the first non-deprecated one; a lone deprecated
 * one remains the choice. `deprecies` and `interdits`: sets or lists of identifiers.
 */
export function defaultToolChoice(tools, opts) {
  const o = opts || {};
  const set = (x) => (x instanceof Set ? x : new Set(x || []));
  const dep = set(o.deprecies);
  const off = set(o.interdits);
  const list = tools || [];
  const allowed = (id) => !off.has(id);
  if (o.garder && list.includes(o.garder) && allowed(o.garder)) return o.garder;
  return list.find((id) => allowed(id) && !dep.has(id)) || list.find(allowed) || null;
}

/**
 * Inserts the identifiers of `extra` (already sorted by the server) at the place this list
 * gives them relative to the common identifiers. `principal` is also already sorted.
 */
export function mergeToolOrder(main, extra) {
  const out = [];
  const seen = new Set();
  for (const id of main || []) {
    if (!id || seen.has(id)) continue;
    seen.add(id);
    out.push(id);
  }
  const place = () => new Map(out.map((id, i) => [id, i]));
  let ou = place();
  for (const id of extra || []) {
    if (!id || ou.has(id)) continue;
    let before = -1;
    for (const neighbor of extra) {
      if (neighbor === id) break;
      if (ou.has(neighbor)) before = ou.get(neighbor);
    }
    out.splice(before + 1, 0, id);
    ou = place();
  }
  return out;
}

/**
 * The display order of a machine's tools: installations and inventory merged (each already
 * sorted by the server), then tools only seen by a session. `sessions`: `{tool}`.
 */
export function toolsInOrder(installations, inventory, sessions) {
  const ids = (xs) => (xs || []).map((o) => o && o.tool).filter(Boolean);
  const fading = mergeToolOrder(ids(installations), ids(inventory));
  const seen = new Set(fading);
  for (const id of ids(sessions)) {
    if (!seen.has(id)) { fading.push(id); seen.add(id); }
  }
  return fading;
}

// -- one card per machine
// ----------------------------------------------------------------------
//
// Sessions as rings (initials, context as an arc), distribution per repository as a bar,
// inventory summarized at the bottom of the card. No repository color is invented: GET
// /v3/machines does not carry the Network palette slot; the bar is read by rank, a ring takes
// the level of its context.

/**
 * The level of a gauge: `bas`, `moyen`, `haut` (thresholds of the context gauge, `{moyen,
 * haut}`), `inconnue` without a measure.
 */
export function gaugeLevel(pct, thresholds) {
  if (pct == null || !Number.isFinite(Number(pct))) return 'inconnue';
  const p = Number(pct);
  return p >= thresholds.haut ? 'haut' : p >= thresholds.moyen ? 'moyen' : 'bas';
}

/**
 * Two letters for a session's ring: the initials of its first two words ("Expert UX UI" →
 * "EU", "Lot 617" → "L6"), or the first two letters of a single word ("cupuk" → "CU").
 */
export function sessionInitials(name) {
  const words = String(name || '').split(/[^\p{L}\p{N}]+/u).filter(Boolean);
  if (!words.length) return '?';
  const t = words.length > 1 ? words[0][0] + words[1][0] : words[0].slice(0, 2);
  return t.toLocaleUpperCase('fr');
}

/**
 * The segments of the "By repository" bar, in the order of `sessionsByRepo`: `{depot, n,
 * ton, teinte}`. `ton`: the rank of the repository (0 the most populated, capped at 4), null
 * without a repository; `teinte`: the palette slot of the repository if the server gives it
 * (`cases`, repository → slot), else null.
 */
export function repoBar(byRepo, slots) {
  const c = slots instanceof Map ? slots : new Map(Object.entries(slots || {}));
  let rank = 0;
  return (byRepo || []).map((d) => {
    if (d.depot === null) return { depot: null, n: d.n, ton: null, teinte: null };
    const t = c.has(d.depot) ? c.get(d.depot) : null;
    return { depot: d.depot, n: d.n, ton: Math.min(4, rank++), teinte: Number.isInteger(t) ? t : null };
  });
}

/**
 * The line under the title: "3 active · 40 sessions · the whole inventory is confirmed", or
 * what is waiting (to confirm, repositories to approve).
 */
export function machinesSubtitle({ machines: machineList = 0, sessions = 0, aConfirmer: toConfirm = 0, depots: repos = 0 } = {}) {
  const shares = [machineList ? s('machines.active', machineList) : tp('machines.none_active')];
  if (machineList) shares.push(sessions ? s('machines.sessions', sessions) : tp('machines.no_session_short'));
  if (toConfirm) shares.push(tp('machines.n_to_confirm', { n: toConfirm }));
  if (repos) shares.push(s('machines.to_approve', repos));
  if (machineList && !toConfirm && !repos) shares.push(tp('machines.all_confirmed'));
  return shares.join(' · ');
}

// -- removing a machine
// -----------------------------------------------------------------------

/**
 * The reason of a removal: 1 to 300 characters (the body of `POST
 * /api/v3/admin/machines/{id}/withdraw`).
 */
export const WITHDRAW_REASON_MAX = 300;

/**
 * The typed reason: `{ok, texte, longueur}`, trimmed; empty or beyond 300 characters,
 * refused.
 */
export function withdrawalCause(raw) {
  const text = String(raw ?? '').trim();
  const length = text.length;
  return { ok: length >= 1 && length <= WITHDRAW_REASON_MAX, texte: text, longueur: length };
}

/** The counter under the field: "12 / 300" (trimmed length). */
export function reasonCounter(raw) {
  return `${withdrawalCause(raw).longueur} / ${WITHDRAW_REASON_MAX}`;
}

// Each refusal and the key of its sentence (translated at use).
const WITHDRAW_REFUSALS = {
  operator_not_removable: 'machines.retire_refus_operator',
  already_removed: 'machines.retire_refus_already',
  not_found: 'machines.retire_refus_unknown',
  invalid_field: 'machines.retire_refus_reason',
};

/**
 * The human message of a removal refusal (`error` of the server). An unknown code has its
 * own sentence, distinct from the four expected refusals.
 */
export function refusalLabel(code) {
  return tp(WITHDRAW_REFUSALS[code] || 'machines.retire_refus_other');
}

/** The line after a successful removal: "nomade removed · 2 sessions ended". */
export function withdrawalSummary(machineName, sessions) {
  const n = Math.max(0, Math.floor(Number(sessions) || 0));
  const end = n === 0 ? tp('machines.retire_no_session') : tn('machines.retire_sessions', n);
  return tp('machines.retire_done', { machine: machineName, fin: end });
}

/**
 * Active machines of the same kind that `source` can be merged into ("this machine is that one").
 * Returns `[]` for operators or already-merged machines.
 */
export function mergeCandidates(source, activeMachines) {
  if (!source || source.is_operator || source.merged_into || source.mine === false) return [];
  const kind = source.kind || 'machine';
  return (activeMachines || [])
    .filter((m) => m && !m.is_operator && !m.retired_at && m.mine !== false && m.id !== source.id && (m.kind || 'machine') === kind)
    .sort((a, b) => String(a.name).localeCompare(String(b.name)));
}

/** Concise FR/EN summary banner after merging `source` into `target`. */
export function mergeSummary(sourceName, targetName, res = {}) {
  const parts = [];
  const transferred = Math.max(0, Math.floor(Number(res.presences_transferred) || 0));
  const archived = Math.max(0, Math.floor(Number(res.presences_archived) || 0));
  const sessions = Math.max(0, Math.floor(Number(res.sessions_ended) || 0));
  if (transferred > 0) parts.push(tn('machines.merge_presences_transferred', transferred));
  if (archived > 0) parts.push(tn('machines.merge_presences_archived', archived));
  if (sessions > 0) parts.push(tn('machines.retire_sessions', sessions));
  const suffix = parts.length ? ` · ${parts.join(' · ')}` : '';
  return tp('machines.merge_done', { source: sourceName, target: targetName, detail: suffix });
}

/**
 * The removed machines of a page. `GET ?retired=true` puts the active ones back with the
 * removed ones: only those carrying `retired_at` enter "Removed".
 */
export function removedMachines(items) {
  return (items || []).filter((m) => m && m.retired_at);
}

// -- labels of the accounts and of the quotas
// -----------------------------------------------------------------------
//
// The tables carry keys, translated at use (`tp`): the interface language can change
// after module load. Read by the Machines screen (the name of an account in a machine's
// inventory, the reliability of a capability) and by the Subscriptions screen.

/** The reliability of a measure, in words; an unknown value is shown as served. */
const RELIABILITY = { official: 'machines.reliability_official', observed: 'machines.reliability_observed', assumed: 'machines.reliability_assumed' };
export const reliability = (f) => (RELIABILITY[f] ? tp(RELIABILITY[f]) : f);

/** The state of an account on a machine (the owner's choice), in words. */
const MACHINE_STATE = { detected: 'machines.inv_to_confirm', confirmed: 'machines.inv_confirmed', excluded: 'machines.inv_excluded' };
export const machineState = (e) => (MACHINE_STATE[e] ? tp(MACHINE_STATE[e]) : e);

/**
 * The line under the title of the Subscriptions screen: "3 accounts · 2 providers", or
 * that none is declared.
 */
export function subscriptionsSubtitle({ comptes: accounts = 0, fournisseurs: providers = 0 } = {}) {
  if (!accounts) return tp('abonnements.none');
  return [tn('abonnements.accounts', accounts), tn('abonnements.providers', providers)].join(' · ');
}

// -- one screen for the machines
// -----------------------------------------------------------------------
//
// The Machines screen draws the directory (`GET /api/v3/machines`: the tools, the
// projects and the sessions of each machine) and the administration (`GET
// /api/v3/admin/machines`: the token and the identities of each machine, the removed
// ones). `machinesSheet` puts them together: one card per machine, the removed ones
// at the foot. Tests: tests/front/ecran-machines.test.mjs.

/** What the directory says makes a machine active: something declared, or a connector. */
export function machineIsLively(p) {
  return !!(p && (p.sessions.length || (p.installations || []).length
    || (p.tool_accounts || []).length || p.connector));
}

/**
 * The machines of the screen, from the directory and the administration pages.
 * `cards`: `{host, token, lively}` — the active machines of the directory first, in its
 * order, then the quiet ones that keep a token (they can still call Agora) or whose access
 * was cut (the card reconnects them), then the
 * machines only the administration knows (a token, nothing declared: `host` is null).
 * `quiet`: the names of the machines of the directory with neither token nor activity;
 * the removed ones stay out. `removed`: the removed machines
 * (`removedMachines`), which the screen shows at its foot.
 */
export function machinesSheet(directory, actives, withRetired) {
  const tokens = new Map((actives || [])
    .filter((m) => m && !m.is_operator && !m.retired_at).map((m) => [m.id, m]));
  const removed = removedMachines(withRetired);
  const retiredIds = new Set(removed.map((m) => m.id));
  const cards = [];
  const quiet = [];
  const seen = new Set();
  for (const p of directory || []) {
    if (!p || retiredIds.has(p.id)) continue;
    seen.add(p.id);
    const token = tokens.get(p.id) || null;
    const lively = machineIsLively(p);
    if (lively || token || p.access_cut) cards.push({ host: p, token, lively });
    else quiet.push(p.machine);
  }
  for (const token of tokens.values()) {
    if (!seen.has(token.id)) cards.push({ host: null, token, lively: false });
  }
  return { cards, quiet, removed };
}

// -- the "Participants" window, two doors
// ------------------------------------------------------
//
// Path B of the study: a single window replaces the cascade machine → tool → who, at thread
// creation as at "add…" of an existing thread. "Invite" door: cards (live sessions, agents
// without an open session, humans) that a filter shortens; "Spawn" door: three columns
// (repository, tool, role and brief) and a sentence saying what will happen; "In the
// thread": the chosen ones as chips. Here the grouping, the filter, the index of spawnable
// repositories, the sentence and the footer summary; the labelling (names, tools) stays with
// the window. Tests: tests/front/fenetre-673.test.mjs.

/**
 * The name of an agent without its tool: "ops-control-zcode" reads "ops-control"
 * under the tool just chosen; the full address stays on hover.
 */
export function agentName(c) {
  const n = c.name || c.handle || '';
  const suffixe = '-' + String(c.agent_type || '').toLowerCase();
  return n.length > suffixe.length && n.toLowerCase().endsWith(suffixe)
    ? n.slice(0, n.length - suffixe.length) : n;
}

/** Lowercase, without accents: the compared form of a card search. */
export function foldCard(v) {
  return String(v || '').normalize('NFD').replace(/\p{M}/gu, '').toLowerCase();
}

/**
 * The cards of the "Invite" door, in three groups: live sessions, agents without an open
 * session (Agora spawns them on invitation) and humans. `brutes`: already labelled cards
 * `{ref, titre, sous, depot, outil, machine, humain, session_id, indisponible,
 * avertissement}`; within each group, by repository (those without one last), then by title.
 */
export function inviteCards(rawOnes) {
  const sortBy = (a, b) => {
    const da = a.depot ? 0 : 1;
    const db = b.depot ? 0 : 1;
    if (da !== db) return da - db;
    return String(a.depot).localeCompare(String(b.depot), 'fr', { sensitivity: 'base' })
      || String(a.titre).localeCompare(String(b.titre), 'fr', { sensitivity: 'base' });
  };
  const l = (rawOnes || []).filter((x) => x && x.ref);
  return {
    vivantes: l.filter((x) => !x.humain && x.session_id != null).sort(sortBy),
    sans: l.filter((x) => !x.humain && x.session_id == null).sort(sortBy),
    humains: l.filter((x) => x.humain).sort(sortBy),
  };
}

/**
 * The filter of the "Invite" door: the query (role, repository, tool, machine) keeps the
 * cards of which a field contains it, accent- and case-insensitive; empty, everything
 * passes. Empty groups disappear.
 */
export function filterCards(groups, query) {
  const q = foldCard(query).trim();
  const guard = (x) => !q || [x.titre, x.sous, x.depot, x.outil, x.machine]
    .some((v) => foldCard(v).includes(q));
  const g = groups || {};
  const filter = (xs) => (xs || []).filter(guard);
  return { vivantes: filter(g.vivantes), sans: filter(g.sans), humains: filter(g.humains) };
}

/**
 * The spawnable repositories of the offers of the "Spawn" door: one entry per repository,
 * its machines (several: the machine is chosen), its path; `manquant` and `a_approuver` when
 * a listing says so; and for each machine its tools in the server's order. `offers`:
 * `[{machine, tool, repository_details | repositories}]`.
 */
export function repoIndex(offers) {
  const byName = new Map();
  const tools = new Map();
  const detailOf = (o) => (o.repository_details && o.repository_details.length ? o.repository_details
    : (o.repositories || []).map((item) => (item && typeof item === 'object'
      ? { path: null, source: null, to_approve: false, ...item }
      : { name: item, path: null, source: null, to_approve: false })));
  for (const o of offers || []) {
    if (!o || !o.machine || !o.tool) continue;
    if (!tools.has(o.machine)) tools.set(o.machine, []);
    const ts = tools.get(o.machine);
    if (!ts.includes(o.tool)) ts.push(o.tool);
    for (const d of detailOf(o)) {
      if (!d || !d.name) continue;
      if (!byName.has(d.name)) byName.set(d.name, { nom: d.name, chemin: d.path || null,
        machines: [], listings: 0, manquants: 0, aApprouver: false });
      const e = byName.get(d.name);
      e.listings += 1;
      if (d.missing) e.manquants += 1;
      e.aApprouver = e.aApprouver || !!d.to_approve;
      if (!e.machines.includes(o.machine)) e.machines.push(o.machine);
      if (!e.chemin && d.path) e.chemin = d.path;
    }
  }
  const repos = [...byName.values()].map(({ listings: listingList, manquants: missing, aApprouver: toApprove, ...e }) =>
    ({ ...e, manquant: listingList > 0 && missing === listingList, a_approuver: toApprove }))
    .sort((a, b) => String(a.nom).localeCompare(String(b.nom), 'fr', { sensitivity: 'base' }));
  return { depots: repos, outils: tools };
}

/**
 * The CONNECTED machines of the "Spawn" door: those that have an offer (the server only
 * serves live machines: `offers` of GET /v3/ui/launch). In the server's order, once each.
 */
export function connectedMachines(offers) {
  const out = [];
  for (const o of offers || []) {
    if (o && o.machine && o.tool && !out.includes(o.machine)) out.push(o.machine);
  }
  return out;
}

/**
 * The repositories of THIS machine only (same shape as `repoIndex(...).depots`, `machines`
 * carries only it).
 */
export function machineRepos(offers, machineName) {
  if (!machineName) return [];
  return repoIndex((offers || []).filter((o) => o && o.machine === machineName)).depots;
}

/**
 * The preselected machine: the current one if connected, else the first; '' without a
 * connected machine.
 */
export function initialMachine(machineList, currentOne) {
  const l = machineList || [];
  return l.includes(currentOne) ? currentOne : (l[0] || '');
}

/**
 * The "Tool" column of the "Spawn" door. With a repository (or a folder), the tools of its
 * machine and its unavailable ones, as before. Without a place chosen yet, the tools of ALL
 * machines: the machine taken by default at opening (the first of the offers) silenced a
 * tool that was only on another machine. An unavailable one is greyed there only if it
 * spawns on no machine, and only once. `outils`: the Map machine → tools of `repoIndex`.
 */
export function offeredTools({ outils: tools, indispos: unavailableOnes, machine: machineName, sansLieu: noPlace }) {
  const ind = unavailableOnes || [];
  if (!noPlace) {
    return { lancables: [...((tools && tools.get(machineName)) || [])],
      indispos: ind.filter((x) => x && x.machine === machineName) };
  }
  const launchable = [];
  for (const ts of (tools ? tools.values() : [])) {
    for (const o of ts) if (!launchable.includes(o)) launchable.push(o);
  }
  const seenOnes = new Set(launchable);
  const leftovers = [];
  for (const x of ind) {
    if (!x || !x.tool || seenOnes.has(x.tool)) continue;
    seenOnes.add(x.tool);
    leftovers.push(x);
  }
  return { lancables: launchable, indispos: leftovers };
}

/**
 * The machine where to spawn `outil`, among `machines` (those of the chosen repository, or
 * all): the current one if allowed and it spawns it, else the first one that spawns it;
 * failing that, the current one if allowed, else the first. `outils`: the Map of
 * `repoIndex`.
 */
export function machineForTool(machineList, tools, tool, currentOne) {
  const l = machineList || [];
  const launched = (m) => ((tools && tools.get(m)) || []).includes(tool);
  if (l.includes(currentOne) && launched(currentOne)) return currentOne;
  const m = l.find(launched);
  if (m) return m;
  if (l.includes(currentOne) || !l.length) return currentOne;
  return l[0];
}

/**
 * The sentence of the "Spawn" door, saying what will happen: "A Claude Code session on
 * workstation, in web-portal, will enter the thread as « Batch reviewer »." `outil`: the
 * label; `dansFil`: "the thread" or "this thread". Without a repository or folder: null
 * (nothing to say yet); without a role, "…" marks the wait.
 */
export function launchSentence({ outil: tool, machine: machineName, depot: repo, dossier: folder, role: roleName, dansFil: inThread }) {
  if (!repo && !folder) return null;
  const ou = folder ? tp('machines.launch_in_folder', { dossier: folder }) : tp('machines.launch_in_repo', { depot: repo });
  const name = String(roleName || '').trim() || '…';
  return tp('machines.launch_phrase', { outil: tool || '—', machine: machineName || '—', ou,
    fil: inThread || tp('cp.the_thread'), nom: name });
}

/**
 * The footer summary of the window: "1 participant · woken at creation" when creation comes
 * with no spawn, else "N participants · M session will be spawned"; when adding to a thread,
 * no "woken at creation". `participants`: everything chosen (chips); `lancees`: the machines
 * without a session and the new sessions.
 */
export function footerText({ participants, lancees: launchedOnes, creation: created }) {
  const n = Math.max(0, participants | 0);
  const m = Math.max(0, launchedOnes | 0);
  if (!n) return tp('machines.pied_none');
  const head = s('machines.participants', n);
  if (!m) return created ? tp('machines.pied_woken', { tete: head, etat: tn('machines.woken', n) }) : head;
  return `${head} · ${tn('machines.launched', m)}`;
}

/**
 * The "Without an open session" group of the "Invite" door is folded until it has been
 * opened AND no search queries it: a line "Without an open session · 38 ›", unfoldable; the
 * filter, if it has text, unfolds it and searches it too.
 */
export function noSessionFold(opened, query) {
  return !opened && !String(query || '').trim();
}

// -- prefilled unified modal, project → machine deduced, automatic role
// ------------------------

/**
 * Deduces `{depot, machine}` from the participants already present in a thread, favoring
 * open sessions that can be spawned on their offers, then any non-human agent. Returns
 * `{depot: '', machine: ''}` without a match.
 */
export function threadContext(participants, offers) {
  const offs = (offers || []).filter((o) => o && o.machine && o.tool);
  const machineList = connectedMachines(offs);
  const byMachine = new Map(machineList.map((m) => [m, new Set(machineRepos(offs, m).map((d) => d.nom))]));
  const candidates = (participants || []).filter((p) => p && p.agent_type && p.agent_type !== 'human');
  const score = (aliveOnly) => {
    const accounts = new Map();
    for (const p of candidates) {
      const aliveOne = p.session_id != null && !p.session_ended_at;
      if (aliveOnly && !aliveOne) continue;
      const repo = typeof p.repo === 'string' && p.repo.trim() && p.repo !== 'aucun' ? p.repo.trim() : '';
      const machineRef = typeof p.machine === 'string' ? p.machine.trim() : '';
      if (repo && machineRef && byMachine.has(machineRef) && byMachine.get(machineRef).has(repo)) {
        const key = `${machineRef}|${repo}`;
        accounts.set(key, (accounts.get(key) || 0) + 1);
      } else if (repo) {
        const m = machineForRepo(offs, repo, '', machineRef);
        if (m && byMachine.has(m) && byMachine.get(m).has(repo)) {
          const key = `${m}|${repo}`;
          accounts.set(key, (accounts.get(key) || 0) + 1);
        }
      }
    }
    let best = null;
    for (const [key, n] of accounts.entries()) {
      if (!best || n > best.n) best = { cle: key, n };
    }
    if (!best) return null;
    const [machineName, repo] = best.cle.split('|');
    return { depot: repo, machine: machineName };
  };
  const found = score(true) || score(false);
  if (found) return found;
  const soleMachine = candidates.map((p) => p.machine).find((m) => machineList.includes(m)) || '';
  return { depot: '', machine: soleMachine };
}

/**
 * All spawnable repositories, the `recents` (active / recently seen) first in their order,
 * without duplicates and excluding missing ones, then the rest sorted A→Z.
 */
export function orderedRepos(offers, recentOnes) {
  const all = repoIndex(offers).depots;
  const byName = new Map(all.map((d) => [d.nom, d]));
  const head = [];
  const seenOnes = new Set();
  for (const r of recentOnes || []) {
    const name = typeof r === 'string' ? r.trim() : '';
    const d = name && byName.get(name);
    if (!d || d.manquant || seenOnes.has(name)) continue;
    seenOnes.add(name);
    head.push({ ...d, recent: true });
  }
  const next = all.filter((d) => !seenOnes.has(d.nom)).map((d) => ({ ...d, recent: false }));
  return [...head, ...next];
}

/**
 * Deduces the machine of a chosen repository: the only machine if alone; else `preferee` or
 * `actuelle` if they carry this repository; else the machine offering the most spawnable
 * tools there (avoids an alphabetical bias). Without a repository: same rule on all
 * connected ones.
 */
export function machineForRepo(offers, repo, currentOne = '', preferredOne = '') {
  const offs = (offers || []).filter((o) => o && o.machine && o.tool);
  const idx = repoIndex(offs);
  const d = repo ? idx.depots.find((x) => x.nom === repo) : null;
  const allowedOnes = d ? d.machines : connectedMachines(offs);
  if (!allowedOnes.length) return '';
  if (allowedOnes.length === 1) return allowedOnes[0];
  if (preferredOne && allowedOnes.includes(preferredOne)) return preferredOne;
  if (currentOne && allowedOnes.includes(currentOne)) return currentOne;
  const toolCount = (m) => offs.filter((o) => o.machine === m && !o.deprecated
    && (!repo || (o.repositories || []).some((x) => x === repo || (x && x.name === repo))
      || (o.repository_details || []).some((x) => x && x.name === repo))).length;
  return allowedOnes.slice().sort((a, b) => toolCount(b) - toolCount(a))[0];
}

const SUFFIX_EFFORTS = ['low', 'medium', 'high', 'xhigh', 'max'];
const RE_EFFORT_END = /^(.*?)-(low|medium|high|xhigh|max)$/i;
const RE_EFFORT_LABEL = /\s*\((?:low|medium|high|xhigh|extra high|max)\)\s*$/i;

/**
 * Splits an identifier with an effort suffix (`gemini-4-carbon-medium` → `{base:
 * 'gemini-4-carbon', effort: 'medium'}`), or null without a suffix.
 */
export function extractModelEffort(id) {
  const m = RE_EFFORT_END.exec(String(id || '').trim());
  if (!m || !m[1]) return null;
  return { base: m[1].toLowerCase(), effort: m[2].toLowerCase() };
}

/**
 * Groups the effort variants of one base model when the catalogue counts at least two
 * (`gemini-4-carbon-{low,medium,high}` → 1 entry + pills `low · medium · high`), sorts from
 * lightest to strongest according to `descriptions` (increasing `rang`) and attaches the
 * descriptive sheet.
 */
export function regroupModelsByBase(catalogue, agora = null, descriptions = null) {
  const cat = modelCatalog(catalogue);
  const windowById = new Map();
  for (const m of catalogue || []) {
    if (m && typeof m.id === 'string' && Number.isFinite(Number(m.window)) && Number(m.window) > 0) {
      windowById.set(m.id.trim(), Number(m.window));
    }
  }
  const ag = agoraModel(cat, agora);
  const descriptionMap = descriptions && typeof descriptions === 'object' ? descriptions : {};
  const sheetOf = (id) => descriptionMap[id] || null;
  const byBase = new Map();
  for (const m of cat) {
    const dec = extractModelEffort(m.id);
    if (!dec) continue;
    if (!byBase.has(dec.base)) byBase.set(dec.base, []);
    byBase.get(dec.base).push({ m, effort: dec.effort });
  }
  const groups = [];
  const seenOnes = new Set();
  for (const m of cat) {
    const dec = extractModelEffort(m.id);
    const siblings = dec && byBase.get(dec.base);
    if (!siblings || siblings.length < 2) {
      const f = sheetOf(m.id);
      groups.push({
        base: m.id,
        libelle: m.label,
        idDefaut: m.id,
        defaut: m.default,
        estAgora: ag === m.id,
        fenetre: windowById.get(m.id) || null,
        fiche: f,
        rang: f && Number.isFinite(f.rank) ? f.rank : 90,
        ordreOrig: groups.length,
        efforts: [],
      });
      continue;
    }
    if (seenOnes.has(dec.base)) continue;
    seenOnes.add(dec.base);
    const sortedOnes = siblings.slice().sort((a, b) => SUFFIX_EFFORTS.indexOf(a.effort) - SUFFIX_EFFORTS.indexOf(b.effort));
    const preference = sortedOnes.find((x) => x.m.id === ag)
      || sortedOnes.find((x) => x.m.default)
      || sortedOnes.find((x) => x.effort === 'medium')
      || sortedOnes.find((x) => x.effort === 'high')
      || sortedOnes[0];
    const shortLabel = preference.m.label.replace(RE_EFFORT_LABEL, '').trim() || dec.base;
    const f = sheetOf(preference.m.id);
    groups.push({
      base: dec.base,
      libelle: shortLabel,
      idDefaut: preference.m.id,
      defaut: sortedOnes.some((x) => x.m.default),
      estAgora: sortedOnes.some((x) => x.m.id === ag),
      fenetre: windowById.get(preference.m.id) || null,
      fiche: f,
      rang: f && Number.isFinite(f.rank) ? f.rank : 90,
      ordreOrig: groups.length,
      efforts: sortedOnes.map((x) => ({ niveau: x.effort, id: x.m.id })),
    });
  }
  if (Object.keys(descriptionMap).length) {
    groups.sort((a, b) => (a.rang - b.rang) || (a.ordreOrig - b.ordreOrig));
  }
  return groups;
}

/**
 * Formats the hint/description line under the model selector (`{badges, description}`), or
 * null if the model has no sheet.
 */
export function modelDescriptionSummary(chosenModel, catalogue, agora = null, descriptions = null) {
  const cat = modelCatalog(catalogue);
  if (!cat.length) return null;
  const ag = agoraModel(cat, agora);
  const idEff = chosenModel || ag || ((cat.find((m) => m.default) || cat[0] || {}).id) || '';
  const descriptionMap = descriptions && typeof descriptions === 'object' ? descriptions : {};
  const f = descriptionMap[idEff];
  if (!f || !f.description) return null;
  const raw = (catalogue || []).find((m) => m && typeof m.id === 'string' && m.id.trim() === idEff);
  const rawWindow = raw && Number.isFinite(Number(raw.window)) && Number(raw.window) > 0 ? Number(raw.window) : null;
  const win = rawWindow
    ? (rawWindow >= 1000000 ? '1 M' : `${Math.round(rawWindow / 1024)} k`)
    : null;
  const badgeList = [f.cost, f.benchmark, win, f.media].filter(Boolean);
  return { badges: badgeList, description: f.description };
}

/**
 * Short readable name generated when the human leaves the role empty (60 characters max, one
 * line): never empty, tells apart two tools in the same thread.
 */
export function autoLaunchRole({ role: roleName, outilLibelle: toolLabel, modeleLibelle: modelLabel, depot: repo, dossier: folder, sujet: subject } = {}) {
  const typed = String(roleName || '').replace(/[\r\n]+/g, ' ').trim();
  if (typed) return typed.slice(0, 60);
  // The labels come from `chosenModelLabel` and `toolLabel`: the same keys strip them,
  // whatever the language.
  const fallback = tp('machines.tool_default');
  const escaped = (txt) => txt.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const end = (txt) => new RegExp(`${escaped(txt)}$`, 'i');
  const mod = String(modelLabel || '')
    .replace(new RegExp(`^${escaped(fallback)}\\s*·\\s*`, 'i'), '')
    .replace(end(tp('machines.model_agora_default').replace('{nom}', '')), '')
    .replace(end(tp('machines.model_default').replace('{nom}', '')), '')
    .replace(RE_EFFORT_LABEL, '')
    .trim();
  const who = (mod && mod !== fallback ? mod : String(toolLabel || 'Agent').trim())
    .replace(end(tp('machines.tool_deprecated').replace('{nom}', '')), '');
  const folderName = folder ? String(folder).replace(/[\\/]+$/, '').split(/[\\/]/).pop() : '';
  const place = String(repo || folderName || subject || '').replace(/[\r\n]+/g, ' ').trim();
  const base = place ? `${who} · ${place}` : who;
  return base.slice(0, 60).trim() || 'Session';
}

/**
 * Does the draft of "Spawn an agent" have all it needs to go, without requiring an
 * intermediate click on "Add to thread"?
 */
export function completeDraft(draft, offers) {
  const b = draft || {};
  if (!b.depot && !b.dossier) return false;
  return (offers || []).some((o) => o && o.machine === b.machine && o.tool === b.outil);
}

/**
 * Should the current draft be embedded automatically when the main button (Create / Spawn /
 * Add) is clicked?
 *  - On the `lancer` tab: yes as soon as it is complete and either no chip is pending yet,
 *    or the user filled/modified this draft.
 *  - On another tab (`sessions`, `personnes`): only if the user had explicitly written a
 *    role or a brief in `lancer`.
 */
export function includeAutoDraft({ porte: door, lignesCount: linesCount = 0, brouillon: draft, offres: offers } = {}) {
  if (!completeDraft(draft, offers)) return false;
  const b = draft || {};
  const explicit = Boolean(String(b.role || '').trim() || String(b.brief || '').trim());
  if (door === 'lancer') return linesCount === 0 || !!b.touche || explicit;
  return explicit;
}

/**
 * Separates the open sessions between those of the current `depot` (first) and the others.
 */
export function splitSessionsByRepo(aliveOnes, repo) {
  const d = String(repo || '').trim().toLowerCase();
  if (!d) return { duDepot: [], autres: aliveOnes || [] };
  const ofRepo = [];
  const others = [];
  for (const x of aliveOnes || []) {
    if (String(x.depot || '').trim().toLowerCase() === d) ofRepo.push(x);
    else others.push(x);
  }
  return { duDepot: ofRepo, autres: others };
}

/**
 * Sorts the open threads where to add a session, putting first those that already carry the
 * same repository (`repos` / `depots` or a mention in the subject).
 */
export function sortThreadsByRepo(threads, repo) {
  const d = String(repo || '').trim().toLowerCase();
  const list = (threads || []).slice();
  if (!d) return list.map((thread) => ({ fil: thread, memeDepot: false }));
  const matches = (f) => {
    const idle = (f.repos || f.depots || []).map((r) => String(r || '').toLowerCase());
    if (idle.includes(d)) return true;
    const shares = (f.participants || []).map((p) => String((p && p.repo) || '').toLowerCase());
    if (shares.includes(d)) return true;
    return foldCard(f.sujet || f.subject || '').includes(foldCard(d));
  };
  const yes = [];
  const no = [];
  for (const thread of list) {
    if (matches(thread)) yes.push({ fil: thread, memeDepot: true });
    else no.push({ fil: thread, memeDepot: false });
  }
  return [...yes, ...no];
}

/**
 * Short summary of a tool's quota from `GET /api/v3/ui/quotas` (`tool_accounts`), to inform the tool
 * choice before spawning.
 */
export function toolQuota(accounts, tool, machineName = '') {
  if (!tool || !Array.isArray(accounts)) return null;
  const cands = accounts.filter((c) => (c.machines || []).some((p) => p.state !== 'excluded'
    && (p.tools || []).includes(tool) && (!machineName || p.machine === machineName)));
  const cs = cands.length ? cands
    : accounts.filter((c) => (c.machines || []).some((p) => p.state !== 'excluded' && (p.tools || []).includes(tool)));
  if (!cs.length) return null;
  const qs = cs.flatMap((c) => c.quotas || []).filter((q) => q && q.unit !== 'amount' && Number.isFinite(Number(q.utilization)));
  if (!qs.length) return null;
  const windowName = { '5h': '5\u00a0h', week: tp('machines.week_short'), cycle: tp('machines.month') };
  const order = ['5h', 'week', 'cycle'];
  const byWindow = new Map();
  for (const q of qs) {
    const cur = byWindow.get(q.window);
    if (prevails(q, cur)) byWindow.set(q.window, q);
  }
  const retainedOnes = order.filter((f) => byWindow.has(f)).map((f) => byWindow.get(f));
  if (!retainedOnes.length) retainedOnes.push(qs[0]);
  const maxPct = Math.max(...retainedOnes.map((q) => Number(q.utilization)));
  const tier = maxPct >= 85 ? 'haut' : maxPct >= 50 ? 'moyen' : 'bas';
  const fmt = (n) => Math.round(Number(n) * 10) / 10;
  const text = retainedOnes.map((q) => `${windowName[q.window] || q.window} ${fmt(q.utilization)}\u00a0%`).join(' · ');
  return { texte: text, niveau: tier };
}

