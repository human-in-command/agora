/*
 * Agora v2 — the user's interface, levels-panel.js:
 * the "Levels" panel opened from the subscription ribbon (plans.js): for each cognitive level,
 * the model it gives right now, the subscription and why that one. It only says; the models
 * are set on the Subscriptions screen, which also shows the pressures and what was launched.
 *
 * Data: GET /api/v3/ui/model-selection/panel, read when the panel opens and at each tick of
 * the ribbon while it stays open. The texts come from levels-panel-pure.js.
 */

import { h } from './core.js';
import { tp } from './i18n-pure.js';
import { levelLines } from './levels-panel-pure.js';

/**
 * The panel, from the view of GET /api/v3/ui/model-selection/panel (null while it is being
 * read, or when that read `failed`). `names`: provider → name shown by the ribbon.
 * `onClose` closes it.
 */
export function renderLevelsPanel(view, names, onClose, failed) {
  return h('div', { class: 'pl-pop pl-levels-pop', role: 'dialog', 'aria-label': tp('forfaits.levels_aria') },
    h('div', { class: 'pl-pop-head' },
      h('div', { class: 'pl-pop-title' }, h('b', { text: tp('forfaits.levels_title') })),
      h('button', { class: 'pl-pop-close', type: 'button',
        'aria-label': tp('forfaits.close'), text: '✕', onclick: onClose })),
    !view ? h('p', { class: 'lv-empty', text: tp(failed ? 'levels.failed' : 'levels.loading') })
      : h('dl', { class: 'lv-lines' }, levelLines(view, names).map((l) => h('div', { class: 'lv-line' },
        h('dt', { text: l.label }),
        h('dd', null, h('b', { text: l.model }), h('span', { class: l.warn ? 'warn' : null, text: l.note })),
        h('dd', { class: 'lv-help', text: l.help })))),
    h('a', { class: 'lv-set', href: '/subscriptions', onclick: onClose, text: tp('levels.set') }));
}
