// @ts-check
/*
 * Odea v2 — machines-repos-pure.js: the approval of repositories: comparable paths, the root that contains a repository and the trust it carries, the box of each repository, their filing by root, the refusal of a missing one and the approval asked at spawn. It reads nothing of the other machine modules: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

import { tp } from './i18n-pure.js';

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

// -- a checked repository missing from disk
// --------------------------------------------------
//
// Contract: `machines[].repositories[].missing`: checked (`state: "confirmed"`) but absent
// from the last discovery; `state` and `checked` unchanged, the box can still be unchecked.
// `machines[].missing_repositories`: their number. A spawn towards it: 409
// `depot_manquant`. A server that does not say `missing` keeps the former display ("no
// longer declared").
// Tests: tests/front/manquants-631.test.mjs.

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
  const sortBy = (a, b) => Number(relegated(a)) - Number(relegated(b))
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
