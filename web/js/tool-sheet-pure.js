/*
 * Odea v2 — the user's interface, tool-sheet-pure.js:
 * what the sheet of a tool and the comparison of the tools say (Machines screen): the
 * abilities, by subject, and for each tool a plain answer: yes, no, not seen yet. Also the
 * addresses of both views.
 *
 * An ability or a tool that arrives shows up by itself: whatever a connector declares is
 * listed, under a name made from its identifier until KNOW_HOW gives it words.
 *
 * Pure logic (neither DOM nor network): unit tests in tests/front/tool-sheet.test.mjs.
 */

import { sessionTool } from './machines-board-pure.js';

// -- the addresses
// ---------------------------------------------------------------------------------

export const TOOLS_PATH = '/machines/tools';
/** The sheet of a tool. */
export const toolPath = (tool) => `${TOOLS_PATH}/${encodeURIComponent(tool)}`;

/**
 * What the address asks of the Machines screen: `{tool}`, the sheet of a tool; `{compare:
 * true}`, all of them side by side; null, the board. `segments`: those after `machines`.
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
export const KNOW_HOW = [
  ['launch', 'launch', ['agora/host.session.spawn']],
  ['close', 'launch', ['agora/session.terminate']],
  ['find', 'launch', ['agora/host.sessions.list']],
  ['wake', 'talk', ['agora/session.wake.push']],
  ['permission', 'talk', ['agora/session.permission.answer']],
  ['effort', 'talk', ['agora/session.effort.set']],
  ['compact', 'talk', ['agora/session.compact.trigger']],
  ['state', 'follow', ['agora/session.busy.read', 'agora/session.activity.read']],
  ['memory', 'follow', ['agora/session.context.read']],
  ['model', 'follow', ['agora/session.model.read']],
  ['usage', 'follow', ['agora/session.tokens.read']],
  ['quota', 'plan', ['agora/account.quota.read']],
  ['models', 'plan', ['agora/host.models.list']],
];

// What a machine can do, whatever its tools.
const OF_THE_MACHINE = new Set(['agora/host.fs.browse']);

const subjectOf = (id) => {
  const name = id.split('/').pop();
  if (name.startsWith('host.')) return 'launch';
  if (name.startsWith('account.')) return 'plan';
  if (!name.startsWith('session.')) return 'more';
  return name.endsWith('.read') ? 'follow' : 'talk';
};

/** A readable name for an ability without words ("agora/session.terminal.open": "Session terminal open"). */
export function plainName(id) {
  const words = String(id).split('/').pop().split(/[._-]+/).filter(Boolean).join(' ');
  return words.charAt(0).toUpperCase() + words.slice(1);
}

/**
 * Every ability, by subject: those of KNOW_HOW, then what the machines declare beyond it.
 * `{id, subject, caps, name}`; `name`: only for the ones without words.
 */
export function abilities(machines) {
  const out = KNOW_HOW.map(([id, subject, caps]) => ({ id, subject, caps, name: null }));
  const known = new Set([...out.flatMap((a) => a.caps), ...OF_THE_MACHINE]);
  const extra = new Set();
  for (const p of machines || []) {
    for (const x of [...(p.sessions || []), ...(p.installations || [])]) {
      for (const id of Object.keys(x.capabilities || {})) if (!known.has(id)) extra.add(id);
    }
  }
  for (const id of [...extra].sort()) out.push({ id, subject: subjectOf(id), caps: [id], name: plainName(id) });
  return out.sort((a, b) => SUBJECTS.indexOf(a.subject) - SUBJECTS.indexOf(b.subject));
}

// Reasons that say nothing of the tool: nothing spoke yet, the session is over, it has no
// account, the owner has not chosen the tool there. None of them is "it cannot".
const NOT_A_REFUSAL = /^(not declared|session has ended|no account attached|tool (detected|excluded))\b/;

function answerOf(e) {
  if (!e) return 'unseen';
  if (e.kind === 'yes') return 'yes';
  if (e.kind === 'unavailable' || e.kind === 'not_applicable') return 'unseen';
  if (e.kind === 'unsupported') return 'no';
  if (e.state === 'yes') return 'yes';
  return NOT_A_REFUSAL.test(String(e.reason || '')) ? 'unseen' : 'no';
}

/** The strongest of several answers: one yes is a yes, a no beats what was never seen. */
const strongest = (l) => (l.includes('yes') ? 'yes' : l.includes('no') ? 'no' : 'unseen');

/**
 * What a tool can do, all machines together: `{id, subject, name, answer, except}` per
 * ability, in order. A machine answers by its open sessions of that tool, out of reach
 * included (what a tool can do does not change when its machine is off), and by what its
 * installation declares. `except`: the machines that answer otherwise ("except laptop").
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
    const said = heard.map((x) => ({ machine: x.machine,
      answer: strongest(x.voices.flatMap((v) => caps.map((c) => answerOf(v[c])))) }))
      .filter((x) => x.answer !== 'unseen');
    if (!said.length) return { id, subject, name, answer: 'unseen', except: [] };
    const yes = said.filter((x) => x.answer === 'yes').length;
    const answer = yes * 2 >= said.length ? 'yes' : 'no';
    return { id, subject, name, answer, except: said.filter((x) => x.answer !== answer).map((x) => x.machine) };
  });
}

// -- the sheet
// ---------------------------------------------------------------------------------

// Up to this many lacks, "everything but N things" says it better than "N out of M".
const FEW = 4;

/**
 * The sentence under the name of a tool: `{kind, yes, no, unseen, total}`. 'all'; 'but'
 * (everything but `no` things); 'some' (`yes` out of `total`); 'seen' (`yes` things, others
 * not seen yet); 'none' (nothing seen).
 */
export function verdict(know) {
  const n = (a) => know.filter((k) => k.answer === a).length;
  const [yes, no, unseen] = [n('yes'), n('no'), n('unseen')];
  const kind = !yes ? 'none' : unseen ? 'seen' : !no ? 'all' : no <= FEW && no < yes ? 'but' : 'some';
  return { kind, yes, no, unseen, total: know.length };
}

/** The abilities with that answer, by subject: `[{subject, items}]`, no empty subject. */
export function bySubject(know, answer = null) {
  return SUBJECTS.map((subject) => ({ subject, items: know.filter((k) => k.subject === subject && (!answer || k.answer === answer)) }))
    .filter((g) => g.items.length);
}

/** A version without its build ("2026.12.10-878bda3" gives "2026.12.10"). */
export const shortVersion = (v) => String(v || '').replace(/-[0-9a-f]{6,}$/, '');

// -- the comparison
// ---------------------------------------------------------------------------------

/**
 * One row per ability: `{id, subject, name, answers, differs}`, `answers`: tool -> its
 * answer. `differs`: one tool can, another cannot.
 */
export function compareRows(tools, machines) {
  const list = abilities(machines);
  const all = (tools || []).map((t) => [t, knowHow(t, machines, list)]);
  return list.map(({ id, subject, name }, i) => {
    const answers = new Map(all.map(([t, know]) => [t, know[i].answer]));
    const said = new Set(answers.values());
    return { id, subject, name, answers, differs: said.has('yes') && said.has('no') };
  });
}
