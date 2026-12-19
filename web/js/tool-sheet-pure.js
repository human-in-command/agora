/*
 * Odea v2 — the user's interface, tool-sheet-pure.js:
 * what the sheet of a tool and the comparison of the tools say (Machines screen): the
 * abilities, by subject, and for each tool a structured status: yes, unsupported,
 * unavailable, not_applicable, or unseen. Also the addresses of both views.
 *
 * An ability or a tool that arrives shows up by itself: whatever a connector declares is
 * listed, under a name made from its identifier until KNOW_HOW gives it words.
 * Quota belongs to Subscriptions (excluded here); compact stays hidden while 0 adapters
 * declare it yes and reappears automatically if one does.
 *
 * Pure logic (neither DOM nor network): unit tests in tests/front/tool-sheet.test.mjs.
 */

// @ts-check

/**
 * One capability declaration, as a connector reports it.
 * @typedef {import('../../tests/front/types/api.js').CapabilityDeclaration} CapabilityDeclaration
 */

/**
 * One machine of the Machines payload: its sessions and tool installations carry the
 * capability declarations the sheet reads.
 * @typedef {object} SheetMachine
 * @property {string} [machine]
 * @property {Array.<{capabilities?: Record.<string, CapabilityDeclaration>}>} [sessions]
 * @property {Array.<{tool?: string, state?: string, capabilities?: Record.<string, CapabilityDeclaration>}>} [installations]
 */

/**
 * One ability of the sheet: its subject and the capabilities it reads.
 * @typedef {object} Ability
 * @property {string} id
 * @property {string} subject
 * @property {string[]} caps
 * @property {string|null} name
 */

/**
 * What a tool can do on one ability.
 * @typedef {object} KnowHowRow
 * @property {string} id
 * @property {string} subject
 * @property {string|null} name
 * @property {string} answer
 * @property {string[]} except
 * @property {Array.<{machine: string, reason: string|null, code: string|null}>} unavailable
 * @property {Array.<{machine: string, reason: string|null, code: string|null}>} notApplicable
 */

import { sessionTool } from './machines-board-pure.js';

// -- the addresses
// ---------------------------------------------------------------------------------

export const TOOLS_PATH = '/machines/tools';
/** The sheet of a tool. */
/** @param {string} tool @returns {string} */
export const toolPath = (tool) => `${TOOLS_PATH}/${encodeURIComponent(tool)}`;

/**
 * What the address asks of the Machines screen: `{tool}`, the sheet of a tool; `{compare:
 * true}`, all of them side by side; null, the list. `segments`: those after `machines`.
 */
/**
 * @param {string[]|null|undefined} segments
 * @returns {{tool: string}|{compare: boolean}|null}
 */
export function toolsTarget(segments) {
  const [head, tool] = segments || [];
  if (head !== 'tools') return null;
  if (!tool) return { compare: true };
  try { return { tool: decodeURIComponent(tool) }; } catch (e) { return { compare: true }; }
}

// -- the abilities
// ---------------------------------------------------------------------------------

/** The subjects, in the order of the screen. */
export const SUBJECTS = ['launch', 'talk', 'follow', 'plan', 'more'];

/** The abilities that have words: their subject, and the capabilities each one reads. */
/** @type {Array.<[string, string, string[]]>} */
export const KNOW_HOW = [
  ['launch', 'launch', ['odea/host.session.spawn']],
  ['close', 'launch', ['odea/session.terminate']],
  ['find', 'launch', ['odea/host.sessions.list']],
  ['wake', 'talk', ['odea/session.wake.push']],
  ['permission', 'talk', ['odea/session.permission.answer']],
  ['effort', 'talk', ['odea/session.effort.set']],
  ['compact', 'talk', ['odea/session.compact.trigger']],
  ['state', 'follow', ['odea/session.busy.read', 'odea/session.activity.read']],
  ['memory', 'follow', ['odea/session.context.read']],
  ['model', 'follow', ['odea/session.model.read']],
  ['usage', 'follow', ['odea/session.tokens.read']],
  ['models', 'plan', ['odea/host.models.list']],
];

// Capabilities outside the tool capabilities view:
// - host.fs.browse belongs to the machine itself, not its tools
// - account.quota.read belongs to Subscriptions, not the tool sheet
const OUT_OF_TOOL_SCOPE = new Set(['odea/host.fs.browse', 'odea/account.quota.read']);

// Abilities hidden while 0 adapters across all machines declare them yes;
// they reappear automatically as soon as any adapter implements them.
export const HIDE_WHEN_ALL_ABSENT = new Set(['compact']);

const subjectOf = (id) => {
  const name = id.split('/').pop();
  if (name.startsWith('host.')) return 'launch';
  if (name.startsWith('account.')) return 'plan';
  if (!name.startsWith('session.')) return 'more';
  return name.endsWith('.read') ? 'follow' : 'talk';
};

/** A readable name for an ability without words ("odea/session.terminal.open": "Session terminal open"). */
/** @param {string} id @returns {string} */
export function plainName(id) {
  const words = String(id).split('/').pop().split(/[._-]+/).filter(Boolean).join(' ');
  return words.charAt(0).toUpperCase() + words.slice(1);
}

// Legacy fallback ONLY when structured `kind` is absent (older server/connector payloads).
const LEGACY_NOT_A_REFUSAL = /^(not declared|session has ended|no account attached|tool (detected|excluded))\b/;

const STATUS_RANK = { yes: 4, unsupported: 3, unavailable: 2, not_applicable: 1, unseen: 0 };

/**
 * Classifies one capability declaration into `{ status, reason, code }`: `reason` is the free
 * text of the connector, `code` the notice code the server sends when it decided.
 * Prefers structured `kind` (`yes`, `unsupported`, `unavailable`, `not_applicable`);
 * falls back cleanly to legacy `state`/`reason` only when `kind` is absent.
 */
/**
 * @param {CapabilityDeclaration|null|undefined} entry
 * @returns {{status: string, reason: string|null, code: string|null}}
 */
export function classifyCapability(entry) {
  if (!entry || typeof entry !== 'object') return { status: 'unseen', reason: null, code: null };
  const reason = entry.reason ? String(entry.reason) : null;
  const code = entry.reason_code ? String(entry.reason_code) : null;
  if (entry.kind === 'yes') return { status: 'yes', reason: null, code: null };
  if (entry.kind === 'unsupported') return { status: 'unsupported', reason, code };
  if (entry.kind === 'unavailable') return { status: 'unavailable', reason, code };
  if (entry.kind === 'not_applicable') return { status: 'not_applicable', reason, code };
  if (entry.state === 'yes') return { status: 'yes', reason: null, code: null };
  if (entry.state === 'no') {
    return LEGACY_NOT_A_REFUSAL.test(reason || '')
      ? { status: 'unseen', reason: null, code: null }
      : { status: 'unsupported', reason, code };
  }
  return { status: 'unseen', reason: null, code: null };
}

function strongestResult(results) {
  let best = { status: 'unseen', reason: null, code: null };
  for (const r of results) {
    const rank = STATUS_RANK[r.status] || 0;
    const bestRank = STATUS_RANK[best.status] || 0;
    if (rank > bestRank || (rank === bestRank && !best.reason && !best.code && (r.reason || r.code))) best = r;
  }
  return best;
}

function anyCapabilityYes(machines, capIds) {
  for (const p of machines || []) {
    const sources = [
      ...(p.sessions || []),
      ...((p.installations || []).filter((i) => i && i.state !== 'absent')),
    ];
    for (const src of sources) {
      const caps = src && src.capabilities;
      if (!caps) continue;
      for (const cid of capIds) {
        if (classifyCapability(caps[cid]).status === 'yes') return true;
      }
    }
  }
  return false;
}

/**
 * Every visible ability, by subject: those of KNOW_HOW (hiding `compact` while 0 adapters
 * declare it yes), then any extra capabilities declared by machines (excluding machine-level
 * and subscription-level capabilities). `{id, subject, caps, name}`.
 */
/** @param {SheetMachine[]|null} machines @returns {Ability[]} */
export function abilities(machines) {
  const allKnown = KNOW_HOW.map(([id, subject, caps]) => ({ id, subject, caps, name: null }));
  const knownCaps = new Set([...allKnown.flatMap((a) => a.caps), ...OUT_OF_TOOL_SCOPE]);
  const out = allKnown.filter((a) => !HIDE_WHEN_ALL_ABSENT.has(a.id) || anyCapabilityYes(machines, a.caps));
  const extra = new Set();
  for (const p of machines || []) {
    for (const x of [...(p.sessions || []), ...((p.installations || []).filter((i) => i && i.state !== 'absent'))]) {
      for (const id of Object.keys((x && x.capabilities) || {})) if (!knownCaps.has(id)) extra.add(id);
    }
  }
  for (const id of [...extra].sort()) out.push({ id, subject: subjectOf(id), caps: [id], name: plainName(id) });
  return out.sort((a, b) => SUBJECTS.indexOf(a.subject) - SUBJECTS.indexOf(b.subject));
}

/**
 * What a tool can do across `machines`:
 * `{id, subject, name, answer, except, unavailable, notApplicable}` per ability, in order.
 * - `answer`: `'yes' | 'unsupported' | 'unavailable' | 'not_applicable' | 'unseen'`
 * - `except`: machines disagreeing between `yes` and `unsupported`
 * - `unavailable`: `Array<{ machine, reason, code }>` for local/transient preconditions
 * - `notApplicable`: `Array<{ machine, reason, code }>` when execution mode makes the ability N/A
 */
/**
 * @param {string} tool
 * @param {SheetMachine[]|null} machines
 * @param {Ability[]} [list]
 * @returns {KnowHowRow[]}
 */
export function knowHow(tool, machines, list = abilities(machines)) {
  const heard = (machines || []).map((p) => {
    const voices = [
      ...(p.sessions || []).filter((s) => sessionTool(s) === tool).map((s) => s.capabilities || {}),
      ...(p.installations || []).filter((i) => i.tool === tool && i.state !== 'absent').map((i) => i.capabilities || {}),
    ];
    return { machine: p.machine, voices };
  }).filter((x) => x.voices.length);

  return list.map(({ id, subject, caps, name }) => {
    const byMachine = heard.map((x) => {
      const res = strongestResult(x.voices.flatMap((v) => caps.map((c) => classifyCapability(v[c]))));
      return { machine: x.machine, status: res.status, reason: res.reason, code: res.code };
    });
    const yesM = byMachine.filter((x) => x.status === 'yes');
    const unsupM = byMachine.filter((x) => x.status === 'unsupported');
    const unavailM = byMachine.filter((x) => x.status === 'unavailable').map((x) => ({ machine: x.machine, reason: x.reason, code: x.code }));
    const naM = byMachine.filter((x) => x.status === 'not_applicable').map((x) => ({ machine: x.machine, reason: x.reason, code: x.code }));

    if (yesM.length || unsupM.length) {
      const answer = yesM.length * 2 >= (yesM.length + unsupM.length) ? 'yes' : 'unsupported';
      const except = (answer === 'yes' ? unsupM : yesM).map((x) => x.machine);
      return { id, subject, name, answer, except, unavailable: unavailM, notApplicable: naM };
    }
    if (unavailM.length) {
      return { id, subject, name, answer: 'unavailable', except: [], unavailable: unavailM, notApplicable: naM };
    }
    if (naM.length) {
      return { id, subject, name, answer: 'not_applicable', except: [], unavailable: [], notApplicable: naM };
    }
    return { id, subject, name, answer: 'unseen', except: [], unavailable: [], notApplicable: [] };
  });
}

// -- the sheet
// ---------------------------------------------------------------------------------

// Up to this many lacks, "everything but N things" says it better than "N out of M".
const FEW = 4;

/**
 * The sentence under the name of a tool:
 * `{kind, yes, no, unsupported, unavailable, notApplicable, unseen, total}`.
 * `not_applicable` and `unavailable` are never counted as lacks (`unsupported`/`no`),
 * and `total` counts applicable abilities (`know.length - notApplicable`).
 */
/**
 * @param {KnowHowRow[]|null} know
 * @returns {{kind: string, yes: number, no: number, unsupported: number, unavailable: number, notApplicable: number, unseen: number, total: number}}
 */
export function verdict(know) {
  const n = (a) => (know || []).filter((k) => k.answer === a).length;
  const yes = n('yes');
  const unsupported = n('unsupported');
  const unavailable = n('unavailable');
  const notApplicable = n('not_applicable');
  const unseen = n('unseen');
  const total = Math.max(0, (know || []).length - notApplicable);
  const kind = !yes ? 'none' : unseen ? 'seen' : !unsupported ? 'all' : unsupported <= FEW && unsupported < yes ? 'but' : 'some';
  return { kind, yes, no: unsupported, unsupported, unavailable, notApplicable, unseen, total };
}

/** The abilities with that answer, by subject: `[{subject, items}]`, no empty subject. */
/**
 * @param {KnowHowRow[]|null} know
 * @param {string|null} [answer]
 * @returns {Array.<{subject: string, items: KnowHowRow[]}>}
 */
export function bySubject(know, answer = null) {
  return SUBJECTS.map((subject) => ({ subject, items: (know || []).filter((k) => k.subject === subject && (!answer || k.answer === answer)) }))
    .filter((g) => g.items.length);
}

/** A version without its build ("2026.12.10-878bda3" gives "2026.12.10"). */
/** @param {string|null|undefined} v @returns {string} */
export const shortVersion = (v) => String(v || '').replace(/-[0-9a-f]{6,}$/, '');

// -- the comparison
// ---------------------------------------------------------------------------------

/**
 * One row per ability: `{id, subject, name, answers, details, differs, hasMissing}`.
 * - `answers`: Map<tool, status>
 * - `details`: Map<tool, { answer, except, unavailable, notApplicable }>
 * - `differs`: one tool supports it (`yes`) and another truly lacks it (`unsupported`)
 * - `hasMissing`: at least one tool truly lacks it (`unsupported`)
 */
/**
 * @param {string[]|null} tools
 * @param {SheetMachine[]|null} machines
 * @returns {Array.<{id: string, subject: string, name: string|null, answers: Map.<string, string>, details: Map.<string, object>, differs: boolean, hasMissing: boolean}>}
 */
export function compareRows(tools, machines) {
  const list = abilities(machines);
  /** @type {Array.<[string, KnowHowRow[]]>} */
  const all = (tools || []).map((t) => [t, knowHow(t, machines, list)]);
  return list.map(({ id, subject, name }, i) => {
    const answers = new Map(all.map(([t, know]) => [t, know[i].answer]));
    const details = new Map(all.map(([t, know]) => [t, {
      answer: know[i].answer,
      except: know[i].except,
      unavailable: know[i].unavailable,
      notApplicable: know[i].notApplicable,
    }]));
    const said = new Set(answers.values());
    return {
      id,
      subject,
      name,
      answers,
      details,
      differs: said.has('yes') && said.has('unsupported'),
      hasMissing: said.has('unsupported'),
    };
  });
}
