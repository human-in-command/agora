// The guest page of a gateway: read a thread, write in it, deposit a document, nothing else.
// The code arrives in the link fragment (#agp-…), never sent to the server before the
// "Entrer" click, so a link preview does not consume it. The guest token returned by
// activation is kept in this browser (localStorage); long polling keeps the thread up to
// date.

import { effectiveLanguage, readLanguage, setAppLanguage, tp } from '/static/js/i18n-pure.js';

const API = '/api/v3/gateway';
const HEADER = 'X-Agora-Passerelle';
const KEY = 'agora-passerelle-jeton';
const $ = (id) => document.getElementById(id);

let token = read();
let latest = 0;
let myName = '';
let inWaiting = false;

function read() { try { return localStorage.getItem(KEY) || ''; } catch (e) { return ''; } }
function keep(j) { try { if (j) localStorage.setItem(KEY, j); else localStorage.removeItem(KEY); } catch (e) { /* nothing */ } }

class Refusal extends Error {
  constructor(status, body) { super((body && body.why) || `Erreur ${status}`); this.status = status; this.corps = body; }
}

async function call(methodName, filePath, body) {
  const headers = {};
  if (token) headers[HEADER] = token;
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  const r = await fetch(API + filePath, { method: methodName, headers, cache: 'no-store',
    body: body === undefined ? undefined : JSON.stringify(body) });
  let data = null;
  try { data = await r.json(); } catch (e) { data = null; }
  if (!r.ok) throw new Refusal(r.status, data);
  return data;
}

function el(tag, attrs, ...children) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (k === 'text') n.textContent = v;
    else if (k === 'class') n.className = v;
    else if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
    else n.setAttribute(k, v);
  }
  for (const e of children) if (e != null) n.append(e);
  return n;
}

// A minimal and safe Markdown: **bold**, *italic*, `code`. Plain text only (textContent),
// never HTML coming from the thread.
function online(text) {
  const frag = document.createDocumentFragment();
  const re = /(\*\*[^*\n]+\*\*|`[^`\n]+`|\*[^*\n]+\*)/g;
  let i = 0;
  for (const m of text.matchAll(re)) {
    if (m.index > i) frag.append(text.slice(i, m.index));
    const t = m[0];
    if (t.startsWith('**')) frag.append(el('strong', { text: t.slice(2, -2) }));
    else if (t.startsWith('`')) frag.append(el('code', { text: t.slice(1, -1) }));
    else frag.append(el('em', { text: t.slice(1, -1) }));
    i = m.index + t.length;
  }
  if (i < text.length) frag.append(text.slice(i));
  return frag;
}

let language = 'fr';
let fmt = new Intl.DateTimeFormat('fr-FR', { dateStyle: 'short', timeStyle: 'short' });

// The guest's language: their own choice, otherwise that of the instance and of their
// browser, the same rule as the interface.
async function chooseLanguage() {
  let server = null;
  try { server = (await (await fetch('/api/v3/ui/session', { cache: 'no-store' })).json()).lang; } catch (e) { /* the browser decides */ }
  let storage = null;
  try { storage = window.localStorage; } catch (e) { /* refused */ }
  language = effectiveLanguage(readLanguage(storage), navigator.language, server);
  setAppLanguage(language);
  fmt = new Intl.DateTimeFormat(language === 'fr' ? 'fr-FR' : 'en-GB', { dateStyle: 'short', timeStyle: 'short' });
  document.documentElement.lang = language;
  for (const n of document.querySelectorAll('[data-i18n]')) n.textContent = tp(n.dataset.i18n);
  for (const n of document.querySelectorAll('[data-i18n-ph]')) n.placeholder = tp(n.dataset.i18nPh);
  for (const n of document.querySelectorAll('[data-i18n-aria]')) n.setAttribute('aria-label', tp(n.dataset.i18nAria));
  for (const n of document.querySelectorAll('[data-i18n-title]')) n.title = tp(n.dataset.i18nTitle);
}

/**
 * A line about the life of MY access, said in my language; in French, the server's text.
 */
function systemText(m) {
  const a = m.access;
  if (!a || language === 'fr') return null;
  if (!['code', 'entry', 'soon', 'extended'].includes(a.step)) return null;
  return tp(`guest.line_${a.step}`, { par: a.by || '', dans: a.in || '', quand: a.up_to || a.expires_on || '' });
}

const whenAt = (iso) => { try { return fmt.format(new Date(iso)); } catch (e) { return iso || ''; } };

function show(section) {
  for (const id of ['pg-entree', 'pg-ferme', 'pg-fil']) $(id).hidden = id !== section;
  $('pg-compose').hidden = section !== 'pg-fil';
}

function closed() {
  token = ''; keep('');
  // An old access has ended, but there is a new code in the link: one can enter.
  show(linkCode() ? 'pg-entree' : 'pg-ferme');
  $('pg-depot').hidden = true;
}

function setHeader(f) {
  delete $('pg-sujet').dataset.i18n;
  $('pg-sujet').textContent = f.subject || tp('guest.thread', { n: f.thread });
  myName = f.name;
  $('pg-qui').textContent = tp('guest.you', { nom: f.name, quand: whenAt(f.expires_on) })
    + (f.closed ? tp('guest.read_only') : '');
  $('pg-aide-agent').textContent = f.help || '';
  document.title = tp('guest.window_title', { sujet: f.subject || tp('guest.thread', { n: f.thread }) });
  $('pg-texte').disabled = $('pg-envoyer').disabled = $('pg-ouvrir-depot').disabled = !!f.closed;
}

function messageEl(m) {
  const me = m.kind === 'guest' && m.author.startsWith(myName);
  const cls = ['pg-msg', m.type === 'system' ? 'system' : '', me ? 'mine' : ''].join(' ').trim();
  return el('li', { class: cls, id: `m${m.id}` },
    el('div', { class: 'pg-msg-head' },
      el('b', { text: m.author }),
      m.kind === 'guest' ? el('span', { class: 'pg-tag', text: tp('msg.guest') }) : null,
      el('span', { text: whenAt(m.at) })),
    el('div', { class: 'pg-msg-body' }, m.content == null ? tp('guest.erased') : online(systemText(m) || m.content)),
    m.document ? el('button', { class: 'pg-link', type: 'button', text: tp('guest.doc_ref', { titre: m.document.title || m.document.id }),
      onclick: () => openDoc(m.document.id) }) : null,
    m.attachment ? el('div', { class: 'pg-sous', text: tp('guest.attachment', { nom: m.attachment.name }) }) : null);
}

function setThread(f) {
  setHeader(f);
  const list = $('pg-messages');
  if (f.older && !document.getElementById('pg-anciens')) {
    list.prepend(el('li', { id: 'pg-anciens', class: 'pg-sous', text: tp('guest.older') }));
  }
  const inBottom = window.innerHeight + window.scrollY >= document.body.scrollHeight - 80;
  for (const m of f.messages || []) {
    if (document.getElementById(`m${m.id}`)) continue;
    list.append(messageEl(m));
    latest = Math.max(latest, m.id);
  }
  // Lines the guest does not read still move forward.
  latest = Math.max(latest, f.last || 0);
  const docList = f.documents || [];
  delete $('pg-docs-titre').dataset.i18n;
  $('pg-docs-titre').textContent = tp('guest.documents_n', { n: f.documents_total ?? docList.length });
  $('pg-docs-liste').replaceChildren(...docList.map((d) => el('li', null,
    el('button', { class: 'pg-link', type: 'button', text: d.title, onclick: () => openDoc(d.id) }),
    el('span', { class: 'pg-sous', text: ` — ${d.author || ''}, ${whenAt(d.at)}` }))));
  if (inBottom && (f.messages || []).length) window.scrollTo(0, document.body.scrollHeight);
  return f.more_remaining;
}

async function openDoc(id) {
  try {
    const d = await call('GET', `/documents/${id}`);
    $('pg-docs').open = true;
    $('pg-doc-titre').textContent = d.title;
    $('pg-doc-contenu').textContent = d.content;
    $('pg-doc').hidden = false;
    $('pg-doc').scrollIntoView({ block: 'start' });
  } catch (e) { if (e.status === 401) closed(); }
}

async function load() {
  let remainder = true;
  while (remainder) remainder = setThread(await call('GET', `/thread?after=${latest}`));
}

async function loop() {
  if (inWaiting) return;
  inWaiting = true;
  while (token) {
    try {
      const f = await call('GET', `/wait?after=${latest}`);
      if (setThread(f)) await load();
      $('pg-etat').textContent = '';
    } catch (e) {
      if (e.status === 401) { closed(); break; }
      $('pg-etat').textContent = tp('guest.lost');
      await new Promise((r) => setTimeout(r, 5000));
    }
  }
  inWaiting = false;
}

async function startUp() {
  show('pg-fil');
  try {
    await load();
    window.scrollTo(0, document.body.scrollHeight);
  } catch (e) {
    if (e.status === 401) { closed(); return; }
    $('pg-etat').textContent = (e.corps && e.corps.why) || tp('guest.no_answer');
  }
  loop();
}

function linkCode() {
  const c = decodeURIComponent((location.hash || '').slice(1)).trim();
  return c.startsWith('agp-') ? c : '';
}

$('pg-entrer').addEventListener('click', async () => {
  const code = linkCode();
  const b = $('pg-entrer');
  b.disabled = true;
  try {
    const r = await call('POST', '/activate', { code });
    token = r.token; keep(token);
    history.replaceState(null, '', location.pathname);  // the code has been used: out of the address
    setThread(r);
    await startUp();
  } catch (e) {
    if (e.status === 401) { history.replaceState(null, '', location.pathname); closed(); }
    else $('pg-entree-err').textContent = (e.corps && e.corps.why) || tp('guest.no_answer');
  } finally { b.disabled = false; }
});

$('pg-compose').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  const text = $('pg-texte').value.trim();
  if (!text) return;
  $('pg-envoyer').disabled = true;
  try {
    await call('POST', '/messages', { content: text });
    $('pg-texte').value = '';
    $('pg-compose-err').textContent = '';
    setThread(await call('GET', `/thread?after=${latest}`));
    window.scrollTo(0, document.body.scrollHeight);
  } catch (e) {
    if (e.status === 401) closed();
    else $('pg-compose-err').textContent = (e.corps && e.corps.why) || tp('guest.send_failed');
  } finally { $('pg-envoyer').disabled = false; }
});

$('pg-texte').addEventListener('keydown', (ev) => {
  if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); $('pg-compose').requestSubmit(); }
});

$('pg-ouvrir-depot').addEventListener('click', () => {
  $('pg-depot').hidden = false;
  $('pg-depot-titre').focus();
  $('pg-depot').scrollIntoView({ block: 'start' });
});
$('pg-depot-annuler').addEventListener('click', () => { $('pg-depot').hidden = true; });
$('pg-doc-fermer').addEventListener('click', () => { $('pg-doc').hidden = true; });
$('pg-depot-fichier').addEventListener('change', async (ev) => {
  const f = ev.target.files && ev.target.files[0];
  if (!f) return;
  $('pg-depot-contenu').value = await f.text();
  if (!$('pg-depot-titre').value) $('pg-depot-titre').value = f.name.replace(/\.[^.]+$/, '');
});
$('pg-depot').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  try {
    await call('POST', '/documents', { title: $('pg-depot-titre').value, content: $('pg-depot-contenu').value });
    $('pg-depot').reset();
    $('pg-depot').hidden = true;
    $('pg-depot-err').textContent = '';
    setThread(await call('GET', `/thread?after=${latest}`));
  } catch (e) {
    if (e.status === 401) closed();
    else $('pg-depot-err').textContent = (e.corps && e.corps.why) || tp('guest.deposit_failed');
  }
});

chooseLanguage().then(() => {
  if (token) startUp();
  else if (linkCode()) show('pg-entree');
  else closed();
});
