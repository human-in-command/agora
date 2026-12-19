/*
 * Odea v2 — the user's interface, presets-ui.js: the management panel of message presets,
 * shared by the "For You" card (for-you.js) and the shortcut row of a thread (thread.js). The
 * list (title + edit / delete) and the form, empty to create, prefilled by "Edit"; partial
 * PATCH. Each write rereads the list (cache of composer.js) and warns the bus subscribers.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tp } from './i18n-pure.js';
import { api, clear, errorBox, h } from './core.js';
import { t } from './i18n.js';
import { placeOf, PLACES } from './shortcuts-pure.js';
import { lengthWarning, loadPresets } from './composer.js';

/**
 * A management panel: `{ panel, ouvrir(), fermer() }`. `panel` is hidden until opened; its
 * click does not bubble (the For You card opens the thread on click).
 */
export function presetsPanel() {
  const gList = h('div', { class: 'pt-plist' });
  const gstat = h('div', { role: 'status' });
  const titleG = h('input', { class: 'pt-field', type: 'text', maxlength: '100',
    placeholder: tp('presets.title_ph'), 'aria-label': tp('presets.title_aria') });
  // The content of a preset follows the cap of a message (MESSAGE_MAX of
  // message-length-pure.js): no more maxlength cutting a paste without warning; the warning
  // follows typing and the server refuses the excess.
  const contentG = h('textarea', { class: 'pt-field', rows: '3',
    placeholder: tp('presets.body_ph'), 'aria-label': tp('presets.body_aria') });
  const warningG = lengthWarning(contentG);
  // Where the shortcut has its button, at creation as at editing.
  const placeGValue = h('select', { class: 'pt-field' },
    ...PLACES.map((l) => h('option', { value: l, text: t('presets.where_' + l) })));
  const placeG = h('label', { class: 'pt-pplace' },
    h('span', { text: t('presets.where') }), placeGValue);
  const save = h('button', { class: 'btn small primary', type: 'button', text: tp('presets.save') });
  const closeG = h('button', { class: 'chip pt-gclose', type: 'button', text: tp('visio.close') });
  const panelG = h('div', { class: 'pt-management', hidden: true },
    h('div', { class: 'pt-ghead' }, h('span', { class: 'pt-gtitre', text: tp('presets.heading') }), closeG),
    gList, titleG, contentG, warningG, placeG,
    h('div', { class: 'pt-gact' },
      h('span', { class: 'cmp-hint', text: tp('presets.shared_hint') }),
      h('span', { class: 'pt-fill' }), save),
    gstat);
  panelG.addEventListener('click', (ev) => ev.stopPropagation());
  panelG.addEventListener('keydown', (ev) => { if (ev.key === 'Escape') closeManagement(); });
  let inEdition = null; // the preset being edited, null: creation
  function drawList(items) {
    clear(gList);
    if (!items.length) {
      gList.appendChild(h('div', { class: 'faint', text: tp('presets.empty') }));
      return;
    }
    for (const p of items) {
      const conf = h('div', { class: 'confirm', hidden: true },
        h('div', { class: 'faint', text: tp('presets.confirm_del', { titre: p.title }) }),
        h('div', { class: 'actions' },
          h('button', { class: 'btn danger small', type: 'button', text: tp('presets.delete'),
            onclick: () => deletePreset(p, conf) }),
          h('button', { class: 'btn small', type: 'button', text: tp('presets.cancel'),
            onclick: () => { conf.hidden = true; } })));
      gList.appendChild(h('div', { class: 'pt-prow' },
        h('span', { class: 'pt-prow-t', text: p.title }),
        h('span', { class: 'faint pt-prow-l', text: t('presets.where_' + placeOf(p)) }),
        h('button', { class: 'chip', type: 'button', text: tp('presets.edit'), title: tp('presets.edit_tip'),
          onclick: () => {
            inEdition = p;
            titleG.value = p.title;
            contentG.value = p.content;
            placeGValue.value = placeOf(p);
            clear(gstat);
            titleG.focus();
          } }),
        h('button', { class: 'chip', type: 'button', text: tp('presets.delete'), title: tp('presets.delete_tip'),
          onclick: () => { conf.hidden = false; } }),
        conf));
    }
  }
  function refreshManagement() {
    loadPresets(true).then(drawList,
      (e) => { if (e.status !== 401) clear(gstat).appendChild(errorBox(e)); });
  }
  async function deletePreset(p, conf) {
    conf.hidden = true;
    try {
      await api('DELETE', '/api/v3/admin/presets/' + p.id);
    } catch (e) {
      if (e.status !== 401) clear(gstat).appendChild(errorBox(e));
      return;
    }
    if (inEdition && inEdition.id === p.id) { // the edited one disappeared: back to creation
      inEdition = null;
      titleG.value = '';
      contentG.value = '';
      placeGValue.value = 'thread';
    }
    clear(gstat).appendChild(h('div', { class: 'ok-line', text: tp('presets.deleted') }));
    refreshManagement();
  }
  save.addEventListener('click', async () => {
    const title = titleG.value;
    const content = contentG.value;
    if (!title.trim() || !content.trim()) {
      clear(gstat).appendChild(h('div', { class: 'faint',
        text: tp('presets.required') }));
      return;
    }
    const place = placeGValue.value;
    const body = inEdition ? {} : { title: title, content: content, place: place };
    if (inEdition) {
      if (title !== inEdition.title) body.title = title;
      if (content !== inEdition.content) body.content = content;
      if (place !== placeOf(inEdition)) body.place = place;
      if (!Object.keys(body).length) {
        clear(gstat).appendChild(h('div', { class: 'faint', text: tp('presets.nothing_changed') }));
        return;
      }
    }
    save.disabled = true;
    try {
      if (inEdition) await api('PATCH', '/api/v3/admin/presets/' + inEdition.id, body);
      else await api('POST', '/api/v3/admin/presets', body);
    } catch (e) {
      // 422 (bounds, anti-secrets): the error shows, the input stays
      if (e.status !== 401) clear(gstat).appendChild(errorBox(e));
      save.disabled = false;
      return;
    }
    save.disabled = false;
    inEdition = null;
    titleG.value = '';
    contentG.value = '';
    placeGValue.value = 'thread';
    clear(gstat).appendChild(h('div', { class: 'ok-line', text: tp('presets.saved') }));
    refreshManagement();
  });
  function open() {
    inEdition = null;
    titleG.value = '';
    contentG.value = '';
    placeGValue.value = 'thread';
    clear(gstat);
    panelG.hidden = false;
    refreshManagement(); // the panel shows the real state, not the page cache
    titleG.focus();
  }
  function closeManagement() {
    panelG.hidden = true;
    inEdition = null;
    titleG.value = '';
    contentG.value = '';
    placeGValue.value = 'thread';
    clear(gstat);
  }
  closeG.addEventListener('click', closeManagement);
  return { panel: panelG, ouvrir: open, fermer: closeManagement };
}
