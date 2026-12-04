// "Invite by code" in the ⋯ menu of a thread: create a single-use code for a guest without
// an account, find it again each time while unused, revoke it, or make another one for the
// same guest.

import { api, clear, copyText, errorBox, h } from './core.js';
import { tp } from './i18n-pure.js';
import { formatShortDateTime } from './formats-pure.js';
import { DEFAULT_DURATION, DURATIONS, actionsList, stateLabel, datesLine, validName } from './gateway-pure.js';

const whenAt = (iso) => { try { return formatShortDateTime(new Date(iso)); } catch (e) { return iso; } };

function card(t, p, reread, status, chosenDuration) {
  const g = actionsList(p);
  const act = async (filePath, body) => {
    try { await api('POST', `/api/v3/threads/${t.id}/gateways/${p.id}/${filePath}`, body); reread(); }
    catch (e) { if (e.status !== 401) clear(status).appendChild(errorBox(e)); }
  };
  return h('li', { class: `pass-card pass-${p.state}` },
    h('div', { class: 'pass-head' },
      h('strong', { text: p.name }), h('span', { class: 'pass-tag', text: tp('msg.guest') }),
      h('span', { class: `pass-state`, text: stateLabel(p) }),
      h('span', { class: `pass-histo-tag pass-histo-${p.history_scope}`,
        text: p.history_scope === 'all' ? tp('pass.hist_all_low') : tp('pass.hist_since_low') })),
    h('div', { class: 'pass-dates', text: datesLine(p, whenAt) }),
    p.to_send ? h('div', { class: 'pass-sending' },
      h('div', { class: 'pass-k', text: tp('pass.send_to_guest') }),
      h('pre', { class: 'pass-sending-t', text: p.to_send })) : null,
    h('div', { class: 'pass-act' },
      g.includes('copier_envoi') ? labelCopyButton(tp('pass.copy_msg'), () => p.to_send, 'btn small primary') : null,
      g.includes('copier_code') ? labelCopyButton(tp('pass.copy_code'), () => p.code) : null,
      g.includes('prolonger') ? h('button', { class: 'btn small', type: 'button', text: tp('pass.extend'),
        title: tp('pass.extend_tip'),
        onclick: () => act('extend', { duration_h: chosenDuration() }) }) : null,
      g.includes('rearmer') ? h('button', { class: 'btn small', type: 'button', text: tp('pass.new_code'),
        title: tp('pass.new_code_tip'),
        onclick: () => act('rearm', {}) }) : null,
      g.includes('revoquer') ? h('button', { class: 'btn small danger', type: 'button', text: tp('pass.revoke'),
        onclick: () => act('revoke') }) : null),
    p.doc ? h('details', { class: 'pass-doc' }, h('summary', { text: tp('pass.more_doc') }),
      p.doc_link ? h('p', {}, h('a', { href: p.doc_link, target: '_blank', rel: 'noopener noreferrer',
        text: tp('pass.guide_link') })) : null,
      h('div', { class: 'pass-act' }, labelCopyButton(tp('pass.copy_doc'), () => p.doc)),
      h('pre', { text: p.doc })) : null);
}

function labelCopyButton(label, text, cssClass = 'btn small') {
  const b = h('button', { class: cssClass, type: 'button', text: label });
  let timer = null;
  b.addEventListener('click', async () => {
    const ok = await copyText(text());
    clearTimeout(timer);
    b.textContent = ok ? tp('common.copied') : tp('common.copy_denied');
    timer = setTimeout(() => { b.textContent = label; }, ok ? 1500 : 3000);
  });
  return b;
}

/** The ⋯ menu button and its panel, on the pattern of "Rename". */
export function panelGateway(t) {
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const name = h('input', { class: 'close-text', type: 'text', maxlength: '40',
    placeholder: tp('pass.name_ph'), 'aria-label': tp('pass.name_aria') });
  const duration = h('select', { class: 'pass-duration', 'aria-label': tp('pass.dur_aria') },
    DURATIONS.map((d) => h('option', { value: String(d.h), text: d.libelle,
      ...(d.h === DEFAULT_DURATION ? { selected: 'selected' } : {}) })));
  // History is chosen at each invitation: no default choice, "Create the code" waits for the
  // answer.
  const histo = h('select', { class: 'pass-histo', 'aria-label': tp('pass.hist_aria'), required: 'required' },
    h('option', { value: '', text: tp('pass.hist_q'), disabled: 'disabled', selected: 'selected' }),
    h('option', { value: 'since', text: tp('pass.hist_since') }),
    h('option', { value: 'all', text: tp('pass.hist_all') }));
  const create = h('button', { class: 'btn primary', type: 'button', text: tp('pass.create_btn') });
  const close = h('button', { class: 'btn', type: 'button', text: tp('common.close') });
  const list = h('ul', { class: 'pass-list' });
  const panel = h('div', { class: 'close-panel card pass-panel', hidden: true },
    h('div', { class: 'section-title' }, h('span', { text: tp('pass.invite_btn') }),
      h('span', { class: 'sub', text: tp('pass.invite_sub') })),
    h('div', { class: 'pass-form' }, name, duration, histo, create),
    list,
    h('div', { class: 'cmp-act' },
      h('span', { class: 'cmp-hint', text: tp('pass.hint') }),
      h('span', { class: 'pt-fill' }), close),
    status);
  const reread = async () => {
    try {
      const r = await api('GET', `/api/v3/threads/${t.id}/gateways`);
      const ps = r.gateways || [];
      list.replaceChildren(...ps.map((p) => card(t, p, reread, status, () => Number(duration.value))));
      if (!ps.length) list.append(h('li', { class: 'pass-empty', text: tp('pass.none') }));
    } catch (e) { if (e.status !== 401) clear(status).appendChild(errorBox(e)); }
  };
  const button = h('button', { class: 'chip passerelle', type: 'button', text: tp('pass.invite_btn'),
    title: tp('pass.invite_tip') });
  button.addEventListener('click', () => {
    if (panel.hidden) { panel.hidden = false; clear(status); reread(); name.focus(); }
    else close.click();
  });
  close.addEventListener('click', () => { panel.hidden = true; clear(status); });
  name.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); create.click(); }
    if (ev.key === 'Escape') close.click();
  });
  create.addEventListener('click', async () => {
    if (!validName(name.value)) { name.focus(); return; }
    if (!histo.value) { histo.focus(); clear(status).append(h('span', { class: 'pass-err', text: tp('pass.err_hist') })); return; }
    create.disabled = true;
    try {
      await api('POST', `/api/v3/threads/${t.id}/gateways`, { name: name.value.trim(), duration_h: Number(duration.value),
        history: histo.value === 'all' });
      histo.value = '';
      name.value = '';
      clear(status);
      await reread();
    } catch (e) {
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
    } finally { create.disabled = false; }
  });
  return { bouton: button, panneau: panel };
}
