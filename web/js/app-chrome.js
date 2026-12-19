/*
 * Odea v2 — app-chrome.js:
 * Header secondary `...` menu (appearance, language, attachments display, logins, lock),
 * mobile "Plus" overflow menu + badge relay, and Machines / Teams / Logins tab & container
 * bootstrap.
 *
 * Native ES module, no build tool; leaf module initialized by app.js.
 */

import { $, $$, clear, h } from './core.js';
import { displayGroup } from './attachments.js';
import { applyLanguageDom, languageGroup } from './i18n.js';
import { tp } from './i18n-pure.js';
import { themeGroup } from './theme.js';

const MORE_VIEWS = ['reseau', 'personnes', 'consommation', 'depots', 'abonnements', 'postes'];

const MENU_ICONS = {
  personnes: [['circle', { cx: '9', cy: '9', r: '3.2' }],
    ['path', { d: 'M3 19c.9-3 3.2-4.5 6-4.5s5.1 1.5 6 4.5M16 6.5a3 3 0 0 1 0 5.6M18 14.8c1.4.6 2.4 2 3 4.2' }]],
  enroll: [['path', { d: 'M12 3 4 7v5c0 4.5 3.4 8 8 9 4.6-1 8-4.5 8-9V7z' }],
    ['path', { d: 'm9 12 2 2 4-4' }]],
  connexions: [['path', { d: 'M4 6h16M4 12h16M4 18h10' }]],
  verrou: [['rect', { x: '5', y: '11', width: '14', height: '9', rx: '2' }],
    ['path', { d: 'M8 11V8a4 4 0 0 1 8 0v3' }]],
};

const MENU_HELPS = {
  personnes: ['menu.personnes', 'menu.personnes_aide'],
  connexions: ['menu.connexions', 'menu.connexions_aide'],
  verrou: ['menu.lock', 'menu.lock_aide'],
};

function svgMenu(key) {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('aria-hidden', 'true');
  for (const [tag, attrs] of MENU_ICONS[key]) {
    const el = document.createElementNS('http://www.w3.org/2000/svg', tag);
    for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
    svg.appendChild(el);
  }
  return svg;
}

/** Sets icon and help line if the entry is still a bare label. */
function dressEntry(btn, key) {
  if (!btn) return;
  if (key === 'verrou') btn.classList.add('menu-lock');
  if ($('.menu-help', btn)) return;
  const badge = $('[data-badge]', btn);
  const [name, help] = MENU_HELPS[key].map((k) => tp(k));
  clear(btn);
  btn.append(
    h('span', { class: 'menu-ic', 'aria-hidden': 'true' }, svgMenu(key)),
    h('span', { class: 'menu-txt' },
      h('span', { class: 'menu-name', text: name }),
      h('span', { class: 'menu-help', text: help })),
  );
  if (badge) { badge.classList.add('menu-bd'); btn.append(badge); }
}

function createEntry(key, attrs) {
  const btn = h('button', { class: 'menu-item', type: 'button', role: 'menuitem', ...attrs });
  dressEntry(btn, key);
  return btn;
}

/**
 * Bootstraps header secondary menu, mobile "Plus" overflow bar, and tab/view containers.
 */
export function initChrome({ lock, onGuestArrival }) {
  const menuBtn = $('#menu-btn');
  const menuBtnBottom = $('#menu-btn-bottom');
  const menuPop = $('#menu-pop');
  let menuOpener = menuBtn;

  function setMenuExpanded(expanded) {
    if (menuBtn) menuBtn.setAttribute('aria-expanded', String(expanded));
    if (menuBtnBottom) menuBtnBottom.setAttribute('aria-expanded', String(expanded));
  }

  function closeMenu() {
    if (!menuPop || menuPop.hidden) return;
    menuPop.hidden = true;
    menuPop.classList.remove('from-bottom');
    setMenuExpanded(false);
  }

  function openMenu(fromBottom) {
    menuPop.hidden = false;
    menuPop.classList.toggle('from-bottom', Boolean(fromBottom));
    menuOpener = fromBottom && menuBtnBottom ? menuBtnBottom : menuBtn;
    setMenuExpanded(true);
    const target = $('[data-theme-choix].on', menuPop) || $('button:not([hidden])', menuPop);
    if (target) target.focus({ preventScroll: true });
  }

  function menuEntries() {
    return $$('button', menuPop).filter((b) => !b.hidden && !b.hasAttribute('data-theme-choix'));
  }

  if (menuBtn && menuPop) {
    menuBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      closeMore();
      if (menuPop.hidden) openMenu(false); else closeMenu();
    });
    if (menuBtnBottom) {
      menuBtnBottom.addEventListener('click', (ev) => {
        ev.stopPropagation();
        closeMore();
        if (menuPop.hidden) openMenu(true); else closeMenu();
      });
    }
    menuPop.addEventListener('click', (ev) => { if (ev.target.closest('button')) closeMenu(); });
    document.addEventListener('click', (ev) => {
      if (!menuPop.hidden && !/** @type {Element} */ (ev.target).closest('.menu-wrap')) closeMenu();
    });
    document.addEventListener('keydown', (ev) => {
      if (menuPop.hidden) return;
      if (ev.key === 'Escape') {
        closeMenu();
        if (menuOpener) menuOpener.focus();
        return;
      }
      if (ev.key !== 'ArrowDown' && ev.key !== 'ArrowUp') return;
      const onOpener = document.activeElement === menuBtn || document.activeElement === menuBtnBottom;
      const inside = menuPop.contains(document.activeElement) || onOpener;
      if (!inside) return;
      const entryList = menuEntries();
      const theme = $('[data-theme-choix].on', menuPop) || $('[data-theme-choix]', menuPop);
      const onTheme = document.activeElement && document.activeElement.hasAttribute('data-theme-choix');
      const i = entryList.indexOf(document.activeElement);
      if (!onTheme && i < 0 && !onOpener) return;
      ev.preventDefault();
      ev.stopPropagation();
      if (ev.key === 'ArrowDown') {
        if (onTheme || onOpener) (entryList[0] || theme).focus();
        else if (i < entryList.length - 1) entryList[i + 1].focus();
        else if (theme) theme.focus();
      } else if (onTheme || onOpener) (entryList[entryList.length - 1] || theme).focus();
      else if (i > 0) entryList[i - 1].focus();
      else if (theme) theme.focus();
    });
  }

  // Machines tab and view container — inserted just before Admin (falling back to the
  // "Plus" button when absent) so Admin stays the rightmost tab of the desktop nav.
  const nav = $('.nav');
  if (nav && !$('.tab[data-view="postes"]', nav)) {
    nav.insertBefore(h('button', { class: 'tab', type: 'button', dataset: { view: 'postes' } },
      'Machines', h('span', { class: 'badge', 'data-badge': '', hidden: true })),
    $('.tab[data-view="admin"]', nav) || $('#plus-btn', nav));
  }
  const main = $('main');
  if (main && !$('#view-postes')) {
    main.append(h('section', { class: 'view', id: 'view-postes', 'aria-label': 'Machines' }));
  }

  // Mobile bottom bar "Plus" overflow menu + badge relay
  const moreBtn = $('#plus-btn');
  const popMore = $('#plus-pop');

  function closeMore() {
    if (!popMore || popMore.hidden) return;
    popMore.hidden = true;
    moreBtn.setAttribute('aria-expanded', 'false');
  }

  function markMore(view) {
    if (moreBtn) moreBtn.classList.toggle('on', MORE_VIEWS.includes(view));
  }

  function relayPillsMore() {
    if (!moreBtn || !popMore) return;
    let total = 0;
    for (const v of MORE_VIEWS) {
      const b = $('.nav .tab[data-view="' + v + '"] .badge:not([hidden])');
      const txt = b ? b.textContent.trim() : '';
      const n = txt ? (parseInt(txt, 10) || 1) : 0;
      const line = $('.more-item[data-view="' + v + '"] [data-plus-ligne]', popMore);
      if (line) { line.textContent = txt; line.hidden = !n; }
      total += n;
    }
    const pt = $('[data-plus-badge]', moreBtn);
    if (pt) { pt.textContent = total ? String(total) : ''; pt.hidden = !total; }
  }

  if (moreBtn && popMore) {
    moreBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      if (!popMore.hidden) { closeMore(); return; }
      closeMenu();
      relayPillsMore();
      popMore.hidden = false;
      moreBtn.setAttribute('aria-expanded', 'true');
    });
    popMore.addEventListener('click', (ev) => { if (ev.target.closest('button')) closeMore(); });
    document.addEventListener('click', (ev) => {
      if (!popMore.hidden && !/** @type {Element} */ (ev.target).closest('#plus-pop')) closeMore();
    });
    document.addEventListener('keydown', (ev) => {
      if (ev.key === 'Escape' && !popMore.hidden) { closeMore(); moreBtn.focus(); }
    });
    const tabs = MORE_VIEWS.map((v) => $('.nav .tab[data-view="' + v + '"]')).filter(Boolean);
    const obs = typeof MutationObserver === 'function' ? new MutationObserver(relayPillsMore) : null;
    if (obs) for (const o of tabs) obs.observe(o, { subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ['hidden'] });
  }

  // Teams tab, view container, and guest arrival link on the lock screen
  const headerNav = $('header.top .nav');
  if (headerNav && !$('.tab[data-view="personnes"]', headerNav)) {
    const after = $('.tab[data-view="reseau"]', headerNav);
    const btn = h('button', { class: 'tab', type: 'button', dataset: { view: 'personnes' }, text: tp('nav.personnes') });
    if (after && after.nextSibling) headerNav.insertBefore(btn, after.nextSibling);
    else headerNav.insertBefore(btn, $('#plus-btn', headerNav));
  }
  if (main && !$('#view-personnes')) {
    main.append(h('section', { class: 'view', id: 'view-personnes', 'aria-label': tp('nav.personnes') }));
  }
  const box = $('.lock-box', lock);
  if (box && !$('.lock-invitation', box)) {
    box.appendChild(h('button', { class: 'link lock-invitation', type: 'button', text: tp('lock.have_invitation'),
      onclick: () => onGuestArrival('', null) }));
  }

  // Connections entry in the "..." menu and view container
  const lockBtn = $('#lock-btn');
  if (menuPop && lockBtn && !$('.menu-item[data-view="connexions"]', menuPop)) {
    menuPop.insertBefore(createEntry('connexions', { dataset: { view: 'connexions' } }), lockBtn);
  }
  if (main && !$('#view-connexions')) {
    main.append(h('section', { class: 'view', id: 'view-connexions', 'aria-label': tp('menu.connexions') }));
  }

  // Appearance and Language groups at the top of the "..." menu
  if (menuPop && !$('.menu-theme', menuPop)) menuPop.insertBefore(themeGroup(), menuPop.firstChild);
  const theme = menuPop && $('.menu-theme', menuPop);
  if (theme && !$('.menu-lang', menuPop)) theme.after(languageGroup());

  // Separators, Escape footer, and dressing of bare entries
  if (menuPop) {
    dressEntry($('.menu-item[data-view="personnes"]', menuPop), 'personnes');
    dressEntry($('.menu-item[data-view="connexions"]', menuPop), 'connexions');
    dressEntry($('#lock-btn'), 'verrou');
    if (theme && !(theme.nextElementSibling && theme.nextElementSibling.classList.contains('menu-sep'))) {
      theme.after(h('div', { class: 'menu-sep', role: 'separator' }));
    }
    if (lockBtn && !(lockBtn.previousElementSibling && lockBtn.previousElementSibling.classList.contains('menu-sep'))) {
      lockBtn.before(h('div', { class: 'menu-sep', role: 'separator' }));
    }
    if (!$('.menu-footer', menuPop)) {
      menuPop.appendChild(h('div', { class: 'menu-footer' }, h('kbd', { text: tp('menu.esc') }), tp('menu.close')));
    }
  }

  // "Attachments in the thread" under Language / Appearance
  const anchor = $('#menu-pop .menu-lang') || $('#menu-pop .menu-theme');
  if (anchor && !$('#menu-pop .menu-affichage')) anchor.after(displayGroup());
  applyLanguageDom();

  return { closeMenu, closeMore, markMore };
}
