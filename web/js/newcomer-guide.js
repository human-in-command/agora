/*
 * Odea v2 — the user's interface, newcomer-guide.js:
 * the three-step guide that replaces the welcome card of "For You" until an agent has replied:
 * connect a machine, choose an agent, ask a first question. The server decides the states;
 * this file draws them (logic in newcomer-guide-pure.js) and sends the buttons' requests:
 * the existing approval of a tool ("Use") and the existing launch (a new thread and its agent).
 * The enrollment line is the one of the Machines screen (machine-connect.js), held open.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { api, errorBox, h, navigate } from './core.js';
import { tp } from './i18n-pure.js';
import { browserSystem } from './machine-connect-pure.js';
import { connectInline, stopConnect } from './machine-connect.js';
import { approvalBody, askBody, installLine, launchFailureText, launchedThread, stepViews, toolLink } from './newcomer-guide-pure.js';

// What survives a redraw of the screen: the question being typed, a request in flight, the
// error of the last one, the fold of "Other agents".
const draft = { text: '', busy: false, error: null, failure: null, othersOpen: false };

const CHECK = () => {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.setAttribute('width', '14'); svg.setAttribute('height', '14'); svg.setAttribute('viewBox', '0 0 14 14');
  svg.setAttribute('aria-hidden', 'true');
  const path = document.createElementNS('http://www.w3.org/2000/svg', 'path');
  for (const [k, v] of Object.entries({ d: 'M3 7.5l2.6 2.6L11 4.6', fill: 'none', stroke: 'currentColor',
    'stroke-width': '2', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' })) path.setAttribute(k, v);
  svg.appendChild(path);
  return svg;
};

/** A line to copy: the Machines screen draws these; here the guide only needs the text. */
function installBlock(line, view) {
  const pre = h('pre', { class: 'inst-cmd', text: line });
  const status = h('span', { class: 'faint inst-copie', role: 'status' });
  const copy = async () => {
    try { await navigator.clipboard.writeText(line); status.textContent = tp('admin.copied'); }
    catch (e) { status.textContent = tp('admin.selected_copy_manually'); }
  };
  return h('div', { class: 'inst-line' }, h('div', { class: 'inst-os', text: tp('reconnect.terminal') }), pre,
    h('div', { class: 'actions' }, h('button', { class: 'btn small', type: 'button', text: tp('common.copy'), onclick: copy }), status));
}

function otherLink(tool) {
  const l = toolLink(tool);
  return h('li', null, l.external
    ? h('a', { href: l.href, target: '_blank', rel: 'noopener noreferrer', text: tool.name })
    : h('a', { href: l.href, text: tool.name, onclick: (e) => { e.preventDefault(); navigate(l.href); } }));
}

function stepConnect(view) {
  return connectInline(view);
}

function stepAgent(guide, view) {
  const body = [];
  if (guide.agents.length) {
    const machine = guide.agents[0].machine;
    body.push(h('p', null, tp('guide.found_on'), ' ', h('b', { text: machine }), ' :'));
    for (const a of guide.agents) {
      const use = h('button', { class: 'btn small', type: 'button', text: tp('machines.use'),
        'aria-label': `${tp('machines.use')} · ${a.name} · ${a.machine}`, disabled: draft.busy ? true : null });
      use.addEventListener('click', async () => {
        draft.busy = true; draft.error = null; view.redraw();
        try { await api('POST', '/api/v3/ui/machines/choices', approvalBody(a)); }
        catch (e) { if (e.status !== 401) draft.error = e; }
        draft.busy = false;
        view.reload();
      });
      body.push(h('div', { class: 'og-agent' }, h('b', { text: a.name }),
        h('span', { text: a.version || '' }),
        a.state === 'ready' ? h('span', { class: 'og-ready', text: tp('guide.ready') }) : use));
    }
  } else {
    const rec = guide.recommended;
    const system = browserSystem(navigator);
    const line = rec ? installLine(rec, system) : '';
    body.push(h('p', null, tp('guide.none_found', { machine: guide.machine })));
    if (rec) {
      body.push(h('p', null, tp('guide.free_pick')));
      body.push(h('div', { class: 'og-agent' }, h('b', { text: rec.name }), h('span', { text: tp('guide.free_tag') })));
      if (line) body.push(installBlock(line, view));
      else {
        const l = toolLink(rec);
        body.push(h('p', null, h('a', { href: l.href, target: l.external ? '_blank' : null, rel: 'noopener noreferrer', text: tp('guide.install_doc', { agent: rec.name }) })));
      }
    }
    body.push(h('div', { class: 'actions inst-actions' }, h('span', { class: 'faint', text: tp('guide.will_see') }),
      guide.others.length ? h('button', { class: 'btn small og-more', type: 'button', text: tp('guide.other_agents'),
        'aria-expanded': String(draft.othersOpen), onclick: () => { draft.othersOpen = !draft.othersOpen; view.redraw(); } }) : null));
    if (draft.othersOpen) body.push(h('ul', { class: 'og-others' }, guide.others.map(otherLink)));
  }
  if (draft.error) body.push(errorBox(draft.error));
  return body;
}

function stepAsk(guide, view) {
  const text = h('textarea', { placeholder: tp('guide.placeholder'), 'aria-label': tp('guide.step_ask'), rows: 3 });
  text.value = draft.text;
  const send = h('button', { class: 'btn primary', type: 'button', text: tp('guide.send') });
  const sync = () => { draft.text = text.value; send.disabled = draft.busy || !askBody(guide, text.value); };
  text.addEventListener('input', sync);
  sync();
  send.addEventListener('click', async () => {
    const body = askBody(guide, text.value);
    if (!body || draft.busy) return;
    draft.busy = true; draft.failure = null; send.disabled = true;
    try {
      const res = await api('POST', '/api/v3/ui/sessions/launch', body);
      const id = launchedThread(res);
      draft.text = '';
      draft.busy = false;
      if (id) { navigate(`/threads/${id}`); return; }
    } catch (e) { if (e.status !== 401) draft.failure = launchFailureText(e, body, guide.ask.name); }
    draft.busy = false;
    view.redraw();
  });
  return [text, h('div', { class: 'og-row' }, send,
    h('span', { class: 'faint', text: tp('guide.answers_in', { agent: guide.ask ? guide.ask.name : '' }) })),
  draft.failure ? h('div', { class: 'error-line', role: 'alert' }, draft.failure, ' ',
    h('a', { href: '/machines', text: tp('guide.fail_machines'), onclick: (e) => { e.preventDefault(); navigate('/machines'); } })) : null];
}

/**
 * The guide as a card. `guide`: the `guide` of the For You read; `view`: `{redraw, reload}`,
 * what draws the card again and rereads the screen.
 */
export function newcomerGuide(guide, view) {
  const root = h('section', { class: 'card pt-welcome og', 'aria-label': tp('guide.aria') });
  const draw = () => {
    root.replaceChildren();
    const steps = stepViews(guide);
    if (!steps.some((s) => s.id === 'connect' && s.state === 'current')) stopConnect();
    const list = h('ol');
    for (const s of steps) {
      const body = s.state !== 'current' ? null
        : s.id === 'connect' ? stepConnect({ ...view, redraw: draw })
          : s.id === 'agent' ? stepAgent(guide, { ...view, redraw: draw })
            : stepAsk(guide, { ...view, redraw: draw });
      list.appendChild(h('li', { class: s.state === 'current' ? 'on' : s.state },
        h('span', { class: 'og-n', 'aria-hidden': 'true' }, s.state === 'done' ? CHECK() : String(s.n)),
        h('span', { class: 'og-t' }, tp(s.titleKey), s.done ? h('span', { class: 'og-done', text: tp(s.done.key, s.done.params) }) : null),
        body ? h('div', { class: 'og-body' }, body) : null));
    }
    root.appendChild(list);
  };
  draw();
  return root;
}
