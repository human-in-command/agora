// @ts-check
/*
 * Odea v2 — newcomer-guide-pure.js: the logic of the three-step guide of "For You". The server
 * decides the states (`guide` of GET /api/v3/ui/for-you: steps, agents, recommended, others,
 * ask); this file only turns them into what the screen draws and into the requests the
 * buttons send. Pure: no DOM, no network. Unit tests: tests/front/newcomer-guide.test.mjs.
 */

import { tp } from './i18n-pure.js';
import { launchRefusalText } from './spawn-refusal-pure.js';

/**
 * @typedef {{id: string, state: string}} GuideStep
 * @typedef {{machine_id: number, machine: string, tool: string, name: string, version?: string, state: string}} GuideAgent
 * @typedef {{tool: string, name: string, install: Object<string,string>, doc_url: string}} GuideTool
 * @typedef {{steps: GuideStep[], machine: string, agents: GuideAgent[], recommended: GuideTool|null, others: GuideTool[],
 *   ask: {machine: string, tool: string, name: string}|null}} Guide
 */

/** The three steps, in order, with their i18n keys. @type {Object<string,string>} */
export const STEP_TITLES = {
  connect: 'guide.step_connect',
  agent: 'guide.step_agent',
  ask: 'guide.step_ask',
};

/**
 * What each step draws: its number (a check when done), its state, its title key and what it
 * says once done (a key and its parameters, or null).
 * @param {Guide} guide
 * @returns {{id: string, n: number, state: string, titleKey: string, done: {key: string, params: object}|null}[]}
 */
export function stepViews(guide) {
  const agents = guide.agents || [];
  const ready = agents.find((a) => a.state === 'ready') || null;
  return (guide.steps || []).map((s, i) => {
    /** @type {{key: string, params: object}|null} */
    let done = null;
    if (s.state === 'done' && s.id === 'connect' && guide.machine) done = { key: 'guide.done_machine', params: { machine: guide.machine } };
    if (s.state === 'done' && s.id === 'agent' && ready) done = { key: 'guide.done_agent', params: { agent: ready.name } };
    return { id: s.id, n: i + 1, state: s.state, titleKey: STEP_TITLES[s.id] || '', done };
  });
}

/**
 * The install line to show for an operating system (`linux`, `macos`, `windows`; anything
 * else, or a system without its own line, takes the first line the tool has).
 * @param {GuideTool|null} tool @param {string|null} system
 * @returns {string}
 */
export function installLine(tool, system) {
  const lines = (tool && tool.install) || {};
  if (system && lines[system]) return lines[system];
  for (const k of ['linux', 'macos', 'windows']) if (lines[k]) return lines[k];
  return '';
}

/**
 * Where "Other agents" leads: the official page of the tool, else the Machines screen.
 * @param {GuideTool} tool
 * @returns {{href: string, external: boolean}}
 */
export function toolLink(tool) {
  return tool.doc_url ? { href: tool.doc_url, external: true } : { href: '/machines', external: false };
}

/** The body of the existing approval ("Use"): `POST /api/v3/ui/machines/choices`. */
/** @param {GuideAgent} a */
export function approvalBody(a) {
  return { machine_id: a.machine_id, kind: 'tool', key: a.tool, state: 'confirmed' };
}

const MIN_QUESTION = 3;
const MAX_SUBJECT = 80;

/**
 * The subject of the thread opened by the first question: its first line, cut at a word.
 * @param {string} text
 */
export function subjectOf(text) {
  const line = String(text || '').trim().split(/\r?\n/)[0].trim();
  if (line.length <= MAX_SUBJECT) return line;
  const cut = line.slice(0, MAX_SUBJECT);
  const at = cut.lastIndexOf(' ');
  return (at > MAX_SUBJECT / 2 ? cut.slice(0, at) : cut).trim();
}

/**
 * The body of `POST /api/v3/ui/sessions/launch` for the first question: a new thread and the
 * agent the server approved. No model, no level, no account: the normal selection picks them.
 * Null while the question is too short or no agent is ready.
 * @param {Guide} guide @param {string} text
 */
export function askBody(guide, text) {
  const question = String(text || '').trim();
  if (!guide || !guide.ask || question.length < MIN_QUESTION) return null;
  return {
    machine: guide.ask.machine,
    tool: guide.ask.tool,
    brief: question,
    // No project yet: the connector prepares the starter folder this first thread works in.
    starter: true,
    new_thread: { subject: subjectOf(question) },
  };
}

/** The thread a launch answer opened, or null. @param {any} res */
export function launchedThread(res) {
  const id = res && ((res.action && res.action.thread_id) || res.thread_id);
  return Number(id) > 0 ? Number(id) : null;
}

/**
 * What the guide says when the first question is refused: always a sentence of the interface
 * (never the server's raw text), with the gesture to make. The known refusals of a launch
 * (tool to confirm, excluded, no usable model, exhausted account) keep their own wording; a
 * connector that cannot prepare the starter folder says to update it; a model the person's
 * subscriptions do not serve says so; anything else says to check the
 * subscription on the Machines screen.
 * @param {any} err @param {object} body what was sent @param {string} agent
 */
export function launchFailureText(err, body, agent) {
  const known = launchRefusalText(err, body);
  if (known) return known;
  const b = (err && err.body) || {};
  if (b.error === 'starter_unavailable') {
    const machine = (b.details && b.details.machine) || (body && body.machine) || '';
    return tp('guide.fail_starter', { agent, machine });
  }
  const field = Array.isArray(b.fields) ? b.fields.map((f) => f && f.name) : [];
  if (b.error === 'invalid_field' && field.includes('model')) return tp('guide.fail_model', { agent });
  return tp('guide.fail_other', { agent });
}

/**
 * The name shown in "Welcome, …": the display name, else the login.
 * @param {{display_name?: string|null, login?: string|null}|null} user
 */
export function welcomeName(user) {
  return (user && (user.display_name || user.login)) || '';
}
