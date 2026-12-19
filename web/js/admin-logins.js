/*
 * Odea v2 — admin-logins.js:
 * Connection log (`loadLogins`) and signed-in user sign-in methods / passkey management
 * (`loadMeans`, passkey registration, rename, and code-confirmed withdrawal).
 *
 * Native ES module, no build tool; leaf module re-exported by `admin.js`.
 */

import { $, api, clear, errorBox, h, tag, when } from './core.js';
import { stamp } from './state.js';
import { loginLine } from './logins-pure.js';
import { credentialJson, factorLine, browserMessage, creationOptions } from './passkeys-pure.js';
import { missedTick } from './core-pure.js';
import { tn, tp } from './i18n-pure.js';

// -- connection log -----------------------------------------------------------------------

/**
 * Connections to the interface, most recent first: time, successful or not, account, real
 * IP, origin (local network or Internet), browser. `opts`: the options of `api` (`{delaiMs}`).
 */
export async function loadLogins(opts) {
  const view = $('#view-connexions');
  let means = $('.cx-moyens', view);
  let el = $('.cx-journal-zone', view);
  if (!means || !el) {
    clear(view);
    means = view.appendChild(h('div', { class: 'cx-moyens' }));
    el = view.appendChild(h('div', { class: 'cx-journal-zone' }));
  }
  if (!opts || !means.childNodes.length) loadMeans(means);
  let data;
  try {
    data = await api('GET', '/api/v3/ui/logins?limit=200', undefined, opts);
  } catch (e) {
    if (missedTick(e)) return;
    if (e.status !== 401) clear(el).appendChild(errorBox(e));
    return;
  }
  clear(el);
  const ko = data.items.filter((l) => !l.ok).length;
  el.appendChild(h('div', { class: 'section-title' },
    h('span', { text: tp('admin.connexions_title', { n: tn('admin.n_attempts', data.items.length), echecs: ko ? tp('admin.connexions_failed', { n: tn('admin.n_failures', ko) }) : '' }) }),
    h('span', { class: 'sub', text: stamp() })));
  el.appendChild(h('div', { class: 'faint cx-note', text: tp(data.all ? 'admin.connexions_note_all' : 'admin.connexions_note_mine') }));
  if (!data.items.length) {
    el.appendChild(h('div', { class: 'empty', text: tp('admin.no_connexion') }));
    return;
  }
  const box = h('div', { class: 'card cx-journal' });
  data.items.forEach((l) => {
    const x = loginLine(l);
    box.appendChild(h('div', { class: `decision cx-line${x.ko ? ' ko' : ''}` },
      h('div', { class: 'row' },
        h('span', { class: 'mono cx-time', text: when(l.at) }),
        tag(x.statut, x.ko ? 'warn' : 'frais'),
        h('span', { class: 'cx-who', text: x.qui }),
        tag(x.origine, l.origin === 'public' ? 'equipe' : 'hors'),
        l.method === 'passkey' ? tag('passkey', 'hors') : null,
        x.nouvelle ? tag(tp('admin.new_address'), 'tour') : null),
      h('div', { class: 'meta' },
        h('span', { text: x.ip }),
        h('span', { text: x.navigateur, title: l.browser || '' }))));
  });
  el.appendChild(box);
}

// -- my sign-in methods -------------------------------------------------------------------

async function loadMeans(zone) {
  let d;
  try {
    d = await api('GET', '/api/v3/ui/auth-factors');
  } catch (e) {
    if (e.status !== 401) clear(zone).appendChild(errorBox(e));
    return;
  }
  const msg = h('div', { class: 'pp-msg', role: 'status' });
  const reload = () => loadMeans(zone);
  const say = (e) => { if (e.status !== 401) clear(msg).appendChild(errorBox(e)); };
  const passkeys = d.items.filter((f) => f.kind === 'passkey').length;
  const lines = d.items.map((f) => averageLine(f, reload, say));
  const knows = d.passkeys_available && window.PublicKeyCredential && navigator.credentials;
  clear(zone).appendChild(h('div', { class: 'card cx-means-card' },
    h('div', { class: 'pp-title' }, tp('admin.my_signins'),
      h('span', { class: 'faint', text: passkeys ? tp('admin.my_signins_hint') : '' })),
    lines,
    knows ? addForm(reload, say)
      : h('p', { class: 'faint hint', text: tp('admin.passkey_https_hint', { domaine: d.domain }) }),
    msg));
}

function codeField(id) {
  return h('input', { id, type: 'password', autocomplete: 'current-password', autocapitalize: 'none',
    spellcheck: 'false', maxlength: '160', placeholder: tp('admin.your_code') });
}

function averageLine(f, reload, say) {
  const x = factorLine(f, when);
  if (f.kind !== 'passkey') {
    return h('div', { class: 'pp-line' },
      h('div', { class: 'pp-who' }, h('b', { text: x.titre }), h('span', { class: 'faint', text: x.detail })));
  }
  const strip = h('div', { class: 'pp-full cx-strip', hidden: true });
  const open = (content) => { clear(strip).appendChild(content); strip.hidden = false; };
  const rename = () => {
    const name = h('input', { type: 'text', maxlength: '60', value: f.label || '', 'aria-label': tp('admin.new_name') });
    const ok = h('button', { class: 'btn small primary', type: 'button', text: tp('admin.rename'),
      onclick: async () => {
        ok.disabled = true;
        try { await api('PATCH', `/api/v3/ui/passkeys/${f.id}`, { label: name.value }); reload(); }
        catch (e) { ok.disabled = false; say(e); }
      } });
    open(h('div', { class: 'pp-form' }, h('div', { class: 'field pp-field' }, name), ok,
      h('button', { class: 'btn small', type: 'button', text: tp('common.cancel'), onclick: () => { strip.hidden = true; } })));
    name.focus();
  };
  const withdraw = () => {
    const code = codeField(`cx-ret-${f.id}`);
    const ok = h('button', { class: 'btn small danger', type: 'button', text: tp('admin.remove_passkey'),
      onclick: async () => {
        if (!code.value) { code.focus(); return; }
        ok.disabled = true;
        try { await api('POST', `/api/v3/ui/passkeys/${f.id}/withdraw`, { code: code.value }); reload(); }
        catch (e) { ok.disabled = false; code.value = ''; say(e); }
      } });
    open(h('div', { class: 'pp-form' },
      h('div', { class: 'field pp-field' }, h('label', { for: code.id, text: tp('admin.your_code_to_confirm') }), code), ok,
      h('button', { class: 'btn small', type: 'button', text: tp('common.cancel'), onclick: () => { strip.hidden = true; } })));
    code.focus();
  };
  return h('div', { class: 'pp-line' },
    h('div', { class: 'pp-who' }, h('b', { text: x.titre }), h('span', { class: 'faint', text: x.detail })),
    h('button', { class: 'btn small', type: 'button', text: tp('admin.rename'), onclick: rename }),
    h('button', { class: 'btn small danger', type: 'button', text: tp('admin.retire_dots'), onclick: withdraw }),
    strip);
}

function addForm(reload, say) {
  const name = h('input', { id: 'cx-pk-nom', type: 'text', maxlength: '60', autocomplete: 'off',
    placeholder: tp('admin.passkey_name_ph') });
  const code = codeField('cx-pk-code');
  const state = h('span', { class: 'faint', role: 'status' });
  const go = h('button', { class: 'btn small primary', type: 'button', text: tp('admin.add_passkey') });
  go.onclick = async () => {
    if (!code.value) { code.focus(); return; }
    go.disabled = true;
    state.textContent = tp('admin.checking_code');
    try {
      const o = await api('POST', '/api/v3/ui/passkeys/options', { code: code.value, label: name.value.trim() || null });
      code.value = '';
      state.textContent = tp('admin.follow_browser');
      const PKC = window.PublicKeyCredential;
      const publicKey = /** @type {PublicKeyCredentialCreationOptions} */ (
        typeof PKC.parseCreationOptionsFromJSON === 'function'
          ? PKC.parseCreationOptionsFromJSON(o.options) : creationOptions(o.options)
      );
      const cred = /** @type {PublicKeyCredential & { toJSON?: () => unknown }} */ (
        await navigator.credentials.create({ publicKey })
      );
      const json = typeof cred.toJSON === 'function' ? cred.toJSON()
        : credentialJson(/** @type {import('./passkeys-pure.js').PasskeyCredential} */ (/** @type {unknown} */ (cred)));
      await api('POST', '/api/v3/ui/passkeys/register', { ceremony: o.ceremony, credential: json });
      reload();
    } catch (e) {
      go.disabled = false;
      code.value = '';
      if (e.status) { state.textContent = ''; say(e); }
      else state.textContent = browserMessage(e) || tp('admin.cancelled');
    }
  };
  return h('div', { class: 'pp-form cx-ajout' },
    h('div', { class: 'field pp-field' }, h('label', { for: name.id, text: tp('admin.passkey_name') }), name),
    h('div', { class: 'field pp-field' }, h('label', { for: code.id, text: tp('admin.your_code_to_confirm') }), code),
    go, state);
}
