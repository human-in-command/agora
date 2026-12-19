/*
 * Odea v2 — participant-picker-dom.js: DOM builders for the participant picker
 * modal (header, place bar/projects block, modal shell, launch stream panel).
 * Native ES module, no build tool; wired through the shared context object.
 */

import { tp } from './i18n-pure.js';
import { h } from './core.js';
import { lengthWarning } from './composer.js';
import { isFirstThread } from './machines-pure.js';

export function buildThreadHeader(created, opts) {
  const title = h('h2', { class: 'fp-h2', text: created ? tp('cp.new_thread') : tp('cp.add_here') });
  const underTitle = h('div', { class: 'fp-under', hidden: !opts.sujet, text: opts.sujet || '' });
  const closeBtnX = h('button', { type: 'button', class: 'fp-close-x', 'aria-label': tp('cp.close'), title: tp('cp.close_esc'), text: '✕' });
  let openThreadOptions = false;

  const subject = created ? h('input', {
    type: 'text', maxlength: '200', class: 'nf-in fp-subject-in',
    value: opts.sujetInitial || '',
    placeholder: tp('cp.subject_ph'),
    'aria-label': tp('cp.subject'),
  }) : null;
  const goal = created ? h('input', {
    type: 'text', maxlength: '300', class: 'nf-in',
    placeholder: tp('cp.goal_ph'),
    'aria-label': tp('cp.goal'),
  }) : null;
  const scope = created ? h('select', { class: 'nf-in', 'aria-label': tp('cp.scope') },
    h('option', { value: '', text: tp('cp.personal') })) : null;
  const scopeBlock = created ? h('label', { class: 'nf-l', hidden: true },
    h('span', { text: tp('cp.for') }), scope) : null;
  const teamVisibilityBadge = created ? h('div', { class: 'fp-team-badge', hidden: true }) : null;
  const threadOptionsZone = created ? h('div', { class: 'fp-options-thread alone', hidden: true },
    h('label', { class: 'nf-l' }, h('span', { text: tp('cp.goal_opt') }), goal)) : null;
  const threadOptionsBtn = created ? h('button', {
    type: 'button', class: 'fp-subject-more',
    text: tp('cp.more'),
    onclick: () => {
      openThreadOptions = !openThreadOptions;
      threadOptionsZone.hidden = !openThreadOptions;
      threadOptionsBtn.textContent = openThreadOptions ? tp('cp.less') : tp('cp.more');
      if (openThreadOptions) goal.focus();
    },
  }) : null;
  const headEl = h('div', { class: 'fp-head' },
    h('div', { class: 'fp-head-top' }, h('div', null, title, underTitle), closeBtnX),
    created ? h('div', { class: 'fp-subject-block' },
      h('div', { class: 'fp-subject-head' },
        h('span', { class: 'nf-l', text: tp('cp.subject') }),
        threadOptionsBtn),
      subject,
      scopeBlock,
      teamVisibilityBadge,
      threadOptionsZone) : null);

  return {
    title, underTitle, closeBtnX, subject, goal, scope, scopeBlock,
    teamVisibilityBadge, threadOptionsZone, threadOptionsBtn, headEl,
  };
}

export function buildPlaceDom(created) {
  const barPlace = h('div', { class: 'fp-place-bar', hidden: true });
  const reposQ = h('input', {
    type: 'search', class: 'ppl-add-sel fp-projects-filter',
    placeholder: tp('cp.filter_repos_ph'), 'aria-label': tp('cp.filter_repos'),
  });
  const reposPills = h('div', { class: 'fp-pills', role: 'listbox', 'aria-label': tp('cp.projects') });
  const machZone = h('div', { class: 'fp-mach-deduced' });
  const projectsBlock = h('div', { class: 'fp-projects' },
    h('div', { class: 'fp-projects-head' },
      h('span', { class: 'fp-projects-title', text: created ? tp('cp.which_project') : tp('cp.which_launch') }),
      machZone),
    reposPills,
    reposQ);
  return { barPlace, reposQ, reposPills, machZone, projectsBlock };
}

export function buildModalShell(created, headEl) {
  const doorL = h('button', { type: 'button', class: 'fp-door', 'aria-pressed': 'true' });
  const doorS = h('button', { type: 'button', class: 'fp-door', 'aria-pressed': 'false' });
  const doorP = h('button', { type: 'button', class: 'fp-door', 'aria-pressed': 'false' });
  const carries = h('div', { class: 'fp-doors three' }, doorL, doorS, doorP);
  const body = h('div', { class: 'fp-body', role: 'region', 'aria-live': 'polite' });

  const chips = h('div', { class: 'fp-chips' });
  const detailed = h('div', { class: 'fp-detailed' });
  const inside = h('div', { class: 'fp-in', hidden: true },
    h('span', { class: 'fp-tag', text: tp('cp.selected') }), chips, detailed);

  const msgInitial = created ? h('textarea', {
    class: 'ppl-add-sel lc-brief', rows: 2,
    placeholder: tp('cp.first_msg_ph'),
    'aria-label': tp('cp.first_msg'),
  }) : null;
  const initialMsgWarning = created ? lengthWarning(msgInitial) : null;
  const initialMsgBlock = created ? h('div', { class: 'fp-msg-initial', hidden: true },
    h('div', { class: 'fp-field-head' },
      h('b', { text: tp('cp.first_msg') }),
      h('span', { class: 'fp-field-opt', text: tp('cp.first_msg_hint') })),
    msgInitial, initialMsgWarning) : null;

  const status = h('div', { class: 'fp-status', role: 'status' });
  const histo = h('input', { type: 'checkbox', checked: true });
  const go = h('button', { class: 'btn primary', type: 'button', text: created ? tp('cp.create') : tp('cp.add_btn'), disabled: true });
  const cancel = h('button', { type: 'button', class: 'btn', text: tp('cp.cancel') });
  const summary = h('span', { class: 'fp-summary' });

  const partsHead = h('div', { class: 'fp-parts-head' }, carries);
  const parts = h('div', { class: 'fp-parts' }, body);
  const footer = h('div', { class: 'fp-footer' }, summary,
    h('span', { class: 'fp-footer-act' },
      created ? null : h('label', { class: 'ppl-histo' }, histo, h('span', { text: tp('cp.with_history') })),
      cancel, go));

  const win = h('form', { class: 'fp-fen', role: 'dialog', 'aria-modal': 'true', novalidate: true },
    headEl, partsHead, parts, inside, initialMsgBlock, status, footer);
  const veil = h('div', { class: 'fp-veil' }, win);

  return {
    doorL, doorS, doorP, carries, body, chips, detailed, inside,
    msgInitial, initialMsgWarning, initialMsgBlock, status, histo, go, cancel,
    summary, partsHead, parts, footer, win, veil,
  };
}

export function buildLaunchPanel(ctx, created, inTeam) {
  const { barPlace, projectsBlock } = ctx;
  // Manual tool + model choice: folded behind its summary when arbitration levels lead the
  // flow (createLaunch opens/closes it as the view arrives); the summary carries the active
  // choice. Without levels, the `.no-levels` class hides the summary and it stands open.
  const manualValue = h('span', { class: 'fp-manual-val' });
  const manualOverride = h('details', { class: 'fp-manual-override', open: true },
    h('summary', null, h('span', { class: 'fp-manual-lbl', text: tp('cp.manual_override') }), manualValue),
    h('div', { class: 'fp-field-block' },
      h('div', { class: 'fp-field-head' }, h('b', { text: tp('cp.tool_to_launch') })),
      ctx.toolsGrid),
    h('div', { class: 'fp-model-strip' },
      h('div', { class: 'fp-model-col' },
        h('span', { class: 'fp-mini-lbl', text: tp('cp.model') }),
        ctx.bModelSel.el),
      ctx.zoneEffortPills,
      ctx.modelDescEl));
  const firstFoldBtn = h('button', {
    class: 'btn small', type: 'button', hidden: true,
    'aria-expanded': 'false', dataset: { key: 'first-fold-toggle' },
    onclick: () => { ctx.firstFolded = !ctx.firstFolded; ctx.updateSteps(); },
  });
  const launchPanel = h('div', { class: 'fp-porte-corp fp-launch-stream' },
    barPlace,
    projectsBlock,
    ctx.nav,
    ctx.arbitrationBlock,
    manualOverride,
    h('div', { class: 'fp-first-bar' }, firstFoldBtn),
    h('div', { class: 'fp-input-grid' },
      h('div', { class: 'fp-field-block fp-role-block' },
        h('div', { class: 'fp-field-head' },
          h('b', { text: tp('cp.name_in_thread') }),
          h('span', { class: 'fp-field-opt', text: tp('cp.optional') })),
        ctx.roleIn,
        ctx.quickRoles),
      h('div', { class: 'fp-field-block' },
        h('div', { class: 'fp-field-head' },
          h('b', { text: created ? tp('cp.first_msg_brief') : tp('cp.brief') }),
          h('span', { class: 'fp-field-opt', text: inTeam ? tp('cp.brief_private') : tp('cp.optional') })),
        ctx.brief,
        ctx.briefWarning)),
    h('div', { class: 'fp-batch-bar' }, ctx.note, ctx.addOther));

  ctx.manualValue = manualValue;
  ctx.manualOverride = manualOverride;
  ctx.firstFoldBtn = firstFoldBtn;
  ctx.launchPanel = launchPanel;
  // First thread (#1039): only project + question stand out; levels, manual
  // tool/model and role fold behind the toggle. Any other creation: full form.
  ctx.updateFirstFold = () => {
    const first = created && isFirstThread(ctx.hasThread);
    const folded = first && ctx.firstFolded !== false;
    launchPanel.classList.toggle('fp-first-thread', folded);
    firstFoldBtn.hidden = !first;
    firstFoldBtn.textContent = tp(folded ? 'cp.more_options' : 'cp.fewer_options');
    firstFoldBtn.setAttribute('aria-expanded', String(!folded));
  };
  return launchPanel;
}
