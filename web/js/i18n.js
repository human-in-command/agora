/*
 * Odea v2 — the user's interface, i18n.js:
 * EN/FR language selector in the "⋯" menu, live application on the shell of the interface
 * (lock screen, first run, tabs, menu, filters) and synchronization across tabs.
 */

import { $, $$, h } from './core.js';
import { KEY, writeLanguage, LANGUAGES, effectiveLanguage, LABELS, readLanguage, normalizeLanguage, setAppLanguage, translate } from './i18n-pure.js';
import { SCREENS } from './screens-pure.js';

function storage() {
  try { return window.localStorage; } catch (e) { return null; }
}

let serverLang = null;
let storedChoice = readLanguage(storage());
let langActive = effectiveLanguage(storedChoice, typeof navigator !== 'undefined' ? navigator.language : null, serverLang);
const groups = [];
setAppLanguage(langActive);

/** Translates `cle` into the active language. */
export function t(key, vars) {
  return translate(langActive, key, vars);
}

function setFirstText(el, text) {
  if (!el) return;
  if (el.childNodes && typeof el.childNodes[Symbol.iterator] === 'function') {
    for (const n of el.childNodes) {
      if (n.nodeType === 3) { n.nodeValue = text; return; }
    }
  }
  if (typeof el.prepend === 'function' && typeof document !== 'undefined' && typeof document.createTextNode === 'function') {
    el.prepend(document.createTextNode(text));
  } else {
    el.textContent = text;
  }
}

function applyNavLanguage() {
  const nav = $('header.top .nav');
  if (nav) nav.setAttribute('aria-label', t('nav.aria'));
  for (const screen of SCREENS) {
    if (screen.shortTitleKey && screen.titleKey) {
      const longEl = $(`.nav .tab[data-view="${screen.id}"] .long`);
      if (longEl) longEl.textContent = t(screen.titleKey);
      const shortEl = $(`.nav .tab[data-view="${screen.id}"] .short`);
      if (shortEl) shortEl.textContent = t(screen.shortTitleKey);
      const moreEl = $(`#plus-pop .more-item[data-view="${screen.id}"]`);
      if (moreEl) setFirstText(moreEl, t(screen.titleKey));
    } else if (screen.titleKey) {
      if (screen.nav) {
        const btn = $(`.nav .tab[data-view="${screen.id}"]`);
        if (btn) setFirstText(btn, t(screen.titleKey));
      }
      if (screen.more) {
        const pItem = $(`#plus-pop .more-item[data-view="${screen.id}"]`);
        if (pItem) setFirstText(pItem, t(screen.titleKey));
      }
    }
    if (screen.ariaKey) {
      const viewEl = $(`#view-${screen.id}`);
      if (viewEl) viewEl.setAttribute('aria-label', t(screen.ariaKey));
    }
  }
  const moreBtn = $('#plus-btn');
  if (moreBtn) setFirstText(moreBtn, t('nav.plus'));
  const popMore = $('#plus-pop');
  if (popMore) popMore.setAttribute('aria-label', t('nav.plus_aria'));
  const menuBtnBottom = $('#menu-btn-bottom');
  if (menuBtnBottom) {
    setFirstText(menuBtnBottom, t('nav.menu'));
    menuBtnBottom.title = t('nav.options_title');
  }
}

/** Applies the active language to the static elements of the DOM shell. */
export function applyLanguageDom() {
  document.documentElement.lang = langActive;

  // Lock screen
  const lockTitle = $('#lock-form .lock-title');
  if (lockTitle) lockTitle.textContent = t('lock.title');
  const lockPk = $('#lock-passkey');
  if (lockPk) lockPk.textContent = t('lock.passkey');
  const lockLogin = $('#lock-login');
  if (lockLogin) {
    lockLogin.placeholder = t('lock.email_placeholder');
    lockLogin.setAttribute('aria-label', t('lock.email_aria'));
  }
  const lockCode = $('#lock-code');
  if (lockCode) {
    lockCode.placeholder = t('lock.code_placeholder');
    lockCode.setAttribute('aria-label', t('lock.code_aria'));
  }
  const lockGo = $('#lock-go');
  if (lockGo) lockGo.textContent = t('lock.submit');
  const lockInv = $('.lock-invitation');
  if (lockInv) lockInv.textContent = t('lock.have_invitation');

  // First run
  const setupTitle = $('#setup-form .lock-title');
  if (setupTitle) setupTitle.textContent = t('setup.title');
  const setupFields = [
    ['#setup-name', 'setup.name'], ['#setup-org', 'setup.org'],
    ['#setup-email', 'setup.email'], ['#setup-login', 'setup.login'],
    ['#setup-code', 'setup.code'], ['#setup-code2', 'setup.code2'],
  ];
  for (const [sel, key] of setupFields) {
    const el = $(sel);
    if (el) { el.placeholder = t(key); el.setAttribute('aria-label', t(key)); }
  }
  const setupGo = $('#setup-go');
  if (setupGo) setupGo.textContent = t('setup.submit');

  // Main navigation + More (derived from the screen registry)
  applyNavLanguage();

  // Options ⋯ menu
  const menuBtn = $('#menu-btn');
  if (menuBtn) menuBtn.title = t('nav.options_title');
  const nameBtnMenu = $('#menu-btn .menu-btn-name');
  if (nameBtnMenu) nameBtnMenu.textContent = t('nav.options');
  const entryList = [
    ['.menu-item[data-view="personnes"]', 'menu.personnes', 'menu.personnes_aide'],
    ...SCREENS.filter((s) => s.menu && s.titleKey && s.helpKey).map((s) => [`.menu-item[data-view="${s.id}"]`, s.titleKey, s.helpKey]),
    ['.menu-item[data-view="telemetrie"]', 'menu.telemetrie', 'menu.telemetrie_aide'],
    ['#lock-btn', 'menu.lock', 'menu.lock_aide'],
  ];
  for (const [sel, nameK, helpK] of entryList) {
    const item = $(sel, $('#menu-pop'));
    if (!item) continue;
    const name = $('.menu-name', item);
    const help = $('.menu-help', item);
    if (name) name.textContent = t(nameK);
    if (help) help.textContent = t(helpK);
  }
  const lockBtn = $('#lock-btn');
  if (lockBtn) lockBtn.title = t('menu.lock_title');
  const footer = $('#menu-pop .menu-footer');
  if (footer) {
    const kbd = $('kbd', footer);
    if (kbd) kbd.textContent = t('menu.esc');
    if (footer.childNodes && typeof footer.childNodes[Symbol.iterator] === 'function') {
      for (const n of footer.childNodes) {
        if (n.nodeType === 3) { n.nodeValue = t('menu.close'); break; }
      }
    }
  }

  // Threads view: header, filters, New thread button
  const fTitle = $('#view-threads .section-title');
  if (fTitle) fTitle.textContent = t('threads.title');
  const fMap = { ouverts: 'threads.open', clos: 'threads.closed', tous: 'threads.all' };
  for (const [k, key] of Object.entries(fMap)) {
    const b = $(`#thread-filters .chip[data-filter="${k}"]`);
    if (b) b.textContent = t(key);
  }
  const sMap = { tous: 'threads.scope_all', perso: 'threads.scope_personal', partages: 'threads.scope_shared' };
  for (const [k, key] of Object.entries(sMap)) {
    const b = $(`#thread-scope .chip[data-scope="${k}"]`);
    if (b) b.textContent = t(key);
  }
  const nfBtn = $('#view-threads .nf-button');
  if (nfBtn) { nfBtn.textContent = t('threads.new_btn'); nfBtn.title = t('threads.new_title'); }

  // Network view: static headers
  const ovSess = $('#ov-sessions .panel-title');
  if (ovSess) setFirstText(ovSess, t('network.sessions') + ' ');
  const ovDrawer = $('#ov-drawer .panel-title');
  if (ovDrawer) setFirstText(ovDrawer, t('network.drawer_title') + ' ');
  const ovClose = $('#ov-drawer-close');
  if (ovClose) ovClose.setAttribute('aria-label', t('network.close'));
  // The static prompt of the thread column, before any chosen thread.
  const emptyThread = $('#thread-vide');
  if (emptyThread) emptyThread.textContent = t('threads.choose');

  // aria-label and static texts of the index.html shell.
  const arias = [
    ['#activite-pop', 'shell.activity_now'], ['#releve-auto-pop', 'shell.auto_handoff'],
    ['#ov-periods', 'shell.period_shown'], ['#forfaits-conso', 'shell.quotas'],
  ];
  for (const [sel, key] of arias) {
    const el = $(sel);
    if (el) el.setAttribute('aria-label', t(key));
  }
  const emptyClean = $('#net-sessions-body .empty');
  if (emptyClean) emptyClean.textContent = t('shell.drawer_empty');

  // Language selector groups
  for (const g of groups) {
    const title = $('.menu-theme-t', g);
    if (title) title.textContent = t('menu.language');
    g.setAttribute('aria-label', t('menu.language'));
    for (const b of g.querySelectorAll('[data-lang-choix]')) {
      const on = b.dataset.langChoix === langActive;
      b.classList.toggle('on', on);
      b.setAttribute('aria-checked', on ? 'true' : 'false');
    }
  }
}

function refresh(emit) {
  const before = langActive;
  langActive = effectiveLanguage(storedChoice, typeof navigator !== 'undefined' ? navigator.language : null, serverLang);
  setAppLanguage(langActive);
  applyLanguageDom();
  if (emit && langActive !== before) {
    dispatchEvent(new CustomEvent('odea:lang', { detail: { lang: langActive } }));
  }
}

/** Provides the default language announced by the server (`GET /api/v3/ui/session`). */
export function setLanguageServer(languageCode) {
  const n = normalizeLanguage(languageCode);
  if (n === serverLang) return;
  serverLang = n;
  refresh(true);
}

/** Chooses and stores the interface language (`'en'` | `'fr'`). */
export function chooseLanguage(languageCode) {
  const n = normalizeLanguage(languageCode);
  if (!n) return;
  storedChoice = n;
  writeLanguage(storage(), n);
  refresh(true);
}

/** "Langue / Language" group of the ⋯ menu (EN | FR), just under Appearance. */
export function languageGroup() {
  const g = h('div', { class: 'menu-theme menu-lang', role: 'group', 'aria-label': t('menu.language') },
    h('span', { class: 'menu-theme-t', text: t('menu.language') }),
    h('div', { class: 'seg' }, ...LANGUAGES.map((l) => h('button', {
      type: 'button', role: 'menuitemradio', dataset: { langChoix: l }, text: LABELS[l],
    }))));
  g.addEventListener('click', (ev) => {
    const b = ev.target.closest('[data-lang-choix]');
    if (!b) return;
    ev.stopPropagation();
    chooseLanguage(b.dataset.langChoix);
  });
  g.addEventListener('keydown', (ev) => {
    if (ev.key !== 'ArrowLeft' && ev.key !== 'ArrowRight') return;
    const btns = [...g.querySelectorAll('[data-lang-choix]')];
    const i = btns.indexOf(document.activeElement);
    if (i < 0) return;
    ev.preventDefault();
    ev.stopPropagation();
    const j = ev.key === 'ArrowRight' ? (i + 1) % btns.length : (i - 1 + btns.length) % btns.length;
    chooseLanguage(btns[j].dataset.langChoix);
    btns[j].focus();
  });
  groups.push(g);
  applyLanguageDom();
  return g;
}

addEventListener('storage', (ev) => {
  if (ev.key !== null && ev.key !== KEY) return;
  storedChoice = readLanguage(storage());
  refresh(true);
});
