/*
 * Odea v2 — all-documents.js: the rendering of the Documents view of all threads. Five
 * exclusive chips with their count, the shared filter bar (search, period, content type,
 * project, author, thread: filter-bar.js), three groupings (by thread, by date, by author); file in one click, per group or in batch, with
 * "Annuler" for a few seconds; keyboard j/k/x/e/Enter; on a phone, swiping left files, a
 * long press checks. The logic is in all-documents-pure.js.
 *
 * The module does not talk to the network: `monter` receives `lire(chemin, opts)` (the GET)
 * and `envoyer(chemin, corps)` (the POST of an action). Opening a line is a link to the
 * screen already in place (/threads/<id>/doc/t<id>). Updates happen in place: an unchanged line
 * keeps its node, a reread never goes back through "Chargement…".
 */

import { tn, tp } from './i18n-pure.js';
import {
  UNDO_MS, GROUPS, PERIODS, VIEWS, lineHelp, cancellation, actionTargets, documentDims,
  viewPath, viewCount, nextCursor, moveItem, viewState, filterBy, fileAllLabel, activeFilter, batchActions, swiped,
  groupUp, checkedLabel, doneItemLabel, emptyLabel, line, lineMeta,
  range as filed, archiveQuestion, shortcut, fileable, regroupCopiedVersions, actionRequests,
  unfiltered, pruneDocumentFilters, lineSignature, nextAfter, batchPath,
} from './all-documents-pure.js';
import { missedTick } from './core-pure.js';
import { buildDocumentCard, cardIcon } from './document-card.js';
import { choiceChips, createFilterBar } from './filter-bar.js';
import { t } from './i18n.js';

const MEMORY_KEY = 'odea.documents.vue';
const PAGES_MAX = 20;
const LONG_PRESS_MS = 500;

function el(tag, attrs, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === 'class') node.className = v;
    else if (k === 'text') node.textContent = v;
    else if (v === true) node.setAttribute(k, '');
    else node.setAttribute(k, String(v));
  }
  for (const c of children) {
    if (c == null || c === false) continue;
    node.appendChild(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return node;
}

/** Replaces the children of `node`; a missing child (null, false) is skipped. */
function fill(node, ...children) {
  node.replaceChildren(...children.filter((c) => c != null && c !== false));
}

// Chip and grouping are found again from one visit to the next (this browser only); what
// narrows the list is not: a forgotten filtered list would hide what is waiting.
function readMemory() {
  try {
    const { vue, groupe } = JSON.parse(localStorage.getItem(MEMORY_KEY) || 'null') || {};
    return { vue, groupe };
  } catch (e) { return {}; }
}
function writeMemory(e) {
  try { localStorage.setItem(MEMORY_KEY, JSON.stringify({ vue: e.vue, groupe: e.groupe })); } catch (err) { /* no memory */ }
}

/**
 * Mounts the view in `racine`. `lire(chemin, opts)` returns the page `{items, has_more,
 * next_cursor, counts}`; `envoyer(chemin, corps)` does the POST of an action;
 * `surComptes(counts)` receives the counts at each read (the tab badge). `maintenant`
 * freezes the clock (tests).
 * @param {Element} root
 * @param {{ lire?: Function, envoyer?: Function, surComptes?: Function, maintenant?: () => Date }} [opts]
 */
export function mount(root, { lire: read, envoyer: send, surComptes: onAccounts, maintenant: now } = {}) {
  const clock = now || (() => new Date());
  let e = viewState(readMemory());
  let items = [];
  let accounts = null;
  let loadValue = false;
  let error = false;
  let generation = 0;
  const checkedList = new Set();
  const leaving = new Set(); // just filed: hidden before the reread
  const expandedSeries = new Set(); // unfolded historical series
  let cursor = null;
  let anchor = null;
  let confirmation = null; // { cle, cibles }: "Archive for everyone…"
  let banner = null; // { texte, annuler?, erreur? }
  let bannerMinute = null;
  const lines = new Map(); // id -> { sig, node }

  const column = el('div', { class: 'docs-all' });
  const head = el('div', { class: 'docs-tete' });
  const chips = el('div', { class: 'docs-views' });
  const bar = createFilterBar({
    onChange: (filters) => choose({ ...e, filters }),
    onFind: (query) => choose({ ...e, query }),
    onClear: () => choose(unfiltered(e)),
  });
  const sortEl = el('div', { class: 'docs-sort' });
  const batch = el('div', { class: 'docs-batch', role: 'toolbar', 'aria-label': tp('dt.aria_batch'), hidden: true });
  const body = el('div', { class: 'docs-corps' });
  const toast = el('div', { class: 'docs-toast', role: 'status', 'aria-live': 'polite', hidden: true });
  head.append(el('h1', { class: 'pt-h1 docs-all-h', text: t('docs.title') }), chips, bar.el, sortEl);
  column.append(head, batch, body, toast);
  root.appendChild(column);

  const byId = () => new Map(items.map((i) => [i.id, i]));
  // The Work / Personal filter applies on the server (`context` parameter, sent by `api()`).
  function contextItems() {
    return items.filter((i) => !leaving.has(i.id));
  }
  function visible() {
    return filterBy(contextItems(), e, clock());
  }

  // -- drawing ----------------------------------------------------------------------------

  /** Redraws a zone only when what it shows changed: a poll leaves the focus where it is. */
  function redraw(zone, sig, build) {
    if (zone.dataset.sig === sig) return;
    zone.dataset.sig = sig;
    fill(zone, ...build());
  }

  function drawChips() {
    const list = VIEWS.map((v) => [v.cle, t('docs.vue_' + v.cle) || v.libelle, viewCount(accounts, v.cle)]);
    redraw(chips, JSON.stringify([e.vue, list]), () => [
      choiceChips(list, e.vue, (vue) => choose({ ...e, vue }), tp('dt.aria_tabs'))]);
    // On a phone the chips scroll: the chosen one stays in sight.
    const seg = chips.firstChild;
    const on = seg && seg.querySelector('.on');
    if (on && on.offsetLeft + on.offsetWidth > seg.clientWidth) seg.scrollLeft = on.offsetLeft;
  }

  function drawFilters() {
    // Which controls show depends on the chip, not on what is typed: they do not move.
    const every = filterBy(contextItems(), { vue: e.vue }, clock());
    bar.update({
      find: e.query,
      lead: every.length ? choiceChips(PERIODS.map((p) => [p.cle, t('docs.periode_' + p.cle)]), e.periode,
        (periode) => choose({ ...e, periode }), tp('dt.flt_period')) : null,
      dims: documentDims(every), every, rows: filterBy(contextItems(), { ...e, filters: {} }, clock()), state: e.filters,
      narrowed: activeFilter(e),
    });
    bar.el.hidden = loadValue && !every.length && !activeFilter(e);
  }

  function drawSort(n) {
    sortEl.hidden = !n;
    if (!n) return;
    redraw(sortEl, JSON.stringify([n, e.groupe, tp('dt.flt_group')]), () => [
      el('span', { class: 'docs-sort-n', text: tn('docs.n_documents', n) }),
      choiceChips(GROUPS.map((g) => [g.cle, t('docs.groupe_' + g.cle)]), e.groupe,
        (groupe) => choose({ ...e, groupe }), tp('dt.flt_group'))]);
  }

  function drawBatch() {
    const m = byId();
    const chosenList = [...checkedList].map((id) => m.get(id)).filter(Boolean);
    batch.hidden = !chosenList.length && !confirmation;
    if (batch.hidden) { fill(batch); return; }
    if (confirmation) {
      fill(batch, el('div', { class: 'confirm docs-confirm' },
        el('span', { text: archiveQuestion(confirmation.cibles.length) }),
        el('button', { class: 'chip danger', type: 'button', 'data-confirmer': '1', text: t('docs.archive_all') }),
        el('button', { class: 'chip ghost', type: 'button', 'data-renoncer': '1', text: t('common.cancel') })));
      return;
    }
    fill(batch, 
      el('span', { class: 'docs-batch-n', text: checkedLabel(chosenList.length) }),
      ...batchActions(e.vue, chosenList).map((g) => el('button', {
        class: `chip${g.danger ? ' danger' : ''}${g.cle === 'ranger' ? ' docs-batch-file' : ''}`,
        type: 'button', 'data-geste': g.cle, text: g.libelle,
      })),
      el('button', { class: 'chip ghost', type: 'button', 'data-decocher': '1', text: t('docs.uncheck') }));
  }

function docSignTrad(l) {
  if (!l || !l.signe) return '';
  const map = { nouveau: 'docs.state_nouveau', ouvert: 'docs.state_ouvert', fermé: 'docs.state_ferme',
    modifié: 'docs.state_modifie', lu: 'docs.state_lu', rangé: 'docs.state_range', note: 'docs.state_note' };
  if (map[l.signe]) return t(map[l.signe]);
  const m = /^(\d+) à trancher$/.exec(l.signe);
  if (m) return t('docs.state_a_trancher', { n: m[1] });
  return l.signe;
}

function tradUnderDoc(under) {
  if (!under) return under;
  return under.replace(/ · ouvert\b/, ` · ${t('docs.state_ouvert')}`).replace(/ · fermé\b/, ` · ${t('docs.state_ferme')}`);
}

  function lineNode(item, l, underCopy = false) {
    const checked = checkedList.has(item.id);
    const slotEl = el('input', { type: 'checkbox', class: 'docs-r-case', 'aria-label': tp('dt.check_aria', { titre: l.titre }) });
    slotEl.checked = checked;
    const fileAction = l.rangeable
      ? el('button', { class: 'docs-r-file', type: 'button', title: tp('dt.file_tip'), 'aria-label': t('docs.dismiss'), 'data-ranger': item.id },
        cardIcon('check', 14), el('span', { class: 'docs-r-file-l', text: t('docs.dismiss') }))
      : el('span', { class: 'docs-r-file-empty' });
    return buildDocumentCard({
      id: item.id,
      threadId: l.filId,
      title: l.titre,
      tooltip: lineHelp(l),
      href: l.chemin,
      isNew: l.nouveau,
      showDot: false,          // the NEW badge and the bold title say it
      isSingleDoc: l.genre === 'document',
      checked,
      cursor: cursor === item.id,
      underCopy,
      versionMax: l.versionMax,
      round: l.round,
      draft: l.draft,
      signLabel: docSignTrad(l),
      signClass: l.classe,
      extraBadges: l.attachedBadge ? [l.attachedBadge] : [],
      excerpt: l.excerpt,
      previewIds: l.previewIds || [],
      metaParts: lineMeta(l, e.groupe),
      whatsNew: l.nouveautes,
      progress: l.progress,
      leading: el('label', { class: 'docs-r-cc' }, slotEl),
      actions: [fileAction],
    });
  }

  function drawList() {
    const moment = clock();
    if (!loadValue && !error) {
      drawSort(0);
      fill(body, el('p', { class: 'docs-all-empty', text: t('docs.loading') }));
      lines.clear();
      return;
    }
    const xs = visible();
    drawSort(xs.length);
    if (!xs.length) {
      fill(body,
        error ? el('p', { class: 'docs-all-err', role: 'alert', text: t('docs.error') })
          : el('p', { class: 'docs-all-empty', text: emptyLabel(e.vue, activeFilter(e)) }));
      lines.clear();
      return;
    }
    const views = new Set();
    const groups = groupUp(xs, e.groupe, moment).map((g) => {
      const fileableValue = g.items.filter(fileable);
      const checkedAll = g.items.every((i) => checkedList.has(i.id));
      const gSlot = el('input', { type: 'checkbox', class: 'docs-g-case', 'aria-label': tp('dt.check_all_aria', { titre: g.titre }) });
      gSlot.checked = checkedAll;
      gSlot.indeterminate = !checkedAll && g.items.some((i) => checkedList.has(i.id));
      const title = g.filId
        ? el('a', { class: 'docs-g-t', href: `/threads/${g.filId}`, text: g.titre })
        : el('span', { class: 'docs-g-t', text: g.titre });
      const everyOne = fileAllLabel(fileableValue.length);
      const section = el('section', { class: 'docs-g', 'data-groupe': g.cle },
        el('div', { class: 'docs-g-h' },
          el('label', { class: 'docs-r-cc' }, gSlot),
          title,
          g.sous ? el('span', { class: `docs-g-s${/fermé|closed/i.test(g.sous) ? ' ferme' : ''}`, text: tradUnderDoc(g.sous) }) : null,
          el('span', { class: 'docs-g-n', text: String(g.items.length) }),
          everyOne ? el('button', { class: 'chip ghost docs-g-file', type: 'button', 'data-tout': g.cle, text: everyOne }) : null));
      const list = el('div', { class: 'docs-g-l', role: 'list' });
      const renderItem = (item, underCopy = false) => {
        const l = line(item, moment);
        const progSig = l.progress ? `${l.progress.decided}/${l.progress.total}` : '';
        const sig = `${lineSignature(l, e.groupe, checkedList.has(item.id), cursor === item.id)}|${l.versionMax || ''}|${l.round || ''}|${l.draft ? 1 : 0}|${progSig}|${underCopy ? 1 : 0}|${(l.previewIds || []).join(',')}|${l.excerpt || ''}`;
        const already = lines.get(item.id);
        let node;
        if (already && already.sig === sig) node = already.node;
        else {
          node = lineNode(item, l, underCopy);
          lines.set(item.id, { sig, node });
        }
        views.add(item.id);
        list.appendChild(node);
      };
      for (const { principal: main, precedents: previousValue } of regroupCopiedVersions(g.items)) {
        renderItem(main, false);
        if (previousValue.length) {
          const keyS = `${e.vue}|${main.id}`;
          const opened = expandedSeries.has(keyS);
          const btnS = el('button', {
            class: `docs-serie-b${opened ? ' on' : ''}`, type: 'button', 'data-serie': keyS,
            'aria-expanded': opened ? 'true' : 'false',
            text: tn(opened ? 'dt.hide_prev_ver' : 'dt.show_prev_ver', previousValue.length),
          });
          list.appendChild(btnS);
          if (opened) for (const previous of previousValue) renderItem(previous, true);
        }
      }
      section.appendChild(list);
      return section;
    });
    for (const id of [...lines.keys()]) if (!views.has(id)) lines.delete(id);
    const end = [];
    if (error) end.push(el('p', { class: 'docs-all-err', role: 'alert', text: t('docs.error') }));
    fill(body, ...groups, ...end);
  }

  function drawToast() {
    toast.hidden = !banner;
    if (!banner) { fill(toast); return; }
    toast.classList.toggle('erreur', !!banner.erreur);
    fill(toast, el('span', { text: banner.texte }),
      banner.annuler ? el('button', { class: 'docs-toast-undo', type: 'button', text: t('common.cancel') }) : null);
  }

  function draw() {
    if (loadValue) e = pruneDocumentFilters(e, contextItems());
    drawChips();
    drawFilters();
    drawBatch();
    drawList();
    drawToast();
  }

  // -- reading ----------------------------------------------------------------------------

  async function load(opts, silent) {
    const g = ++generation;
    if (!silent) {
      loadValue = false;
      error = false;
      draw();
    }
    const received = [];
    let page;
    let after = null;
    try {
      for (let n = 0; n < PAGES_MAX; n++) {
        page = await read(viewPath(e.vue, after ? { after: after } : {}), opts);
        if (g !== generation) return;
        if (Array.isArray(page && page.items)) received.push(...page.items);
        after = nextCursor(page);
        if (!after) break;
      }
    } catch (err) {
      if (g !== generation) return;
      // A missed tick is not reported as an error: the list stays.
      if (!missedTick(err)) error = true;
      loadValue = loadValue || !silent;
      draw();
      return;
    }
    items = received;
    accounts = (page && page.counts) || accounts;
    loadValue = true;
    error = false;
    leaving.clear();
    const ids = new Set(items.map((i) => i.id));
    for (const id of [...checkedList]) if (!ids.has(id)) checkedList.delete(id);
    if (cursor != null && !ids.has(cursor)) cursor = null;
    if (onAccounts && accounts) onAccounts(accounts);
    draw();
  }

  // -- actions ----------------------------------------------------------------------------

  function announce(b) {
    clearTimeout(bannerMinute);
    banner = b;
    drawToast();
    if (b) bannerMinute = setTimeout(() => { banner = null; drawToast(); }, b.annuler ? UNDO_MS : UNDO_MS / 2);
  }

  async function action(key, chosenList) {
    const targets = actionTargets(key, chosenList);
    if (!targets.length || !send) return;
    const requests = actionRequests(key, targets);
    const ids = targets.map((i) => i.id);
    const cache = key === 'ranger' || (key === 'deranger' && e.vue === 'ranges')
      || (key === 'archiver' || key === 'restaurer')
      || (key === 'note' && e.vue === 'pour_moi') || (key === 'pour_moi' && e.vue === 'notes');
    if (cache) for (const id of ids) leaving.add(id);
    for (const id of ids) checkedList.delete(id);
    confirmation = null;
    drawBatch();
    drawList();
    let ok = 0;
    for (const r of requests) {
      try {
        const rep = await send(r.chemin, r.corps);
        // In batch: everything except unknown ones (already filed counts as done).
        ok += r.corps && r.corps.ids ? r.corps.ids.length - ((rep && rep.unknown) || []).length : 1;
      } catch (err) { /* counted further down */ }
    }
    const rate = ids.length - Math.min(ok, ids.length);
    const done = Math.min(ok, ids.length);
    const inverse = cancellation(key);
    announce(rate
      ? { texte: `${done ? `${doneItemLabel(key, done)} ; ` : ''}${tp('dt.batch_failed_n', { n: rate })}`, erreur: true }
      : { texte: doneItemLabel(key, done), annuler: inverse ? () => cancel(inverse, ids) : null });
    await load(undefined, true);
  }

  async function cancel(key, ids) {
    announce(null);
    try { await send(batchPath(key), { ids }); } catch (err) {
      announce({ texte: tp('dt.undo_failed'), erreur: true });
    }
    await load(undefined, true);
  }

  function shownOrder() {
    return [...body.querySelectorAll('.docs-r[data-id]')].map((n) => Number(n.getAttribute('data-id')));
  }

  function toggleChecked(id, withUpdate) {
    if (withUpdate && anchor != null) {
      const wants = !checkedList.has(id);
      for (const x of filed(shownOrder(), anchor, id)) (wants ? checkedList.add(x) : checkedList.delete(x));
    } else if (checkedList.has(id)) checkedList.delete(id);
    else checkedList.add(id);
    anchor = id;
    drawBatch();
    drawList();
  }

  function setCursor(id) {
    cursor = id;
    drawList();
    const n = body.querySelector(`.docs-r[data-id="${id}"]`);
    if (n && n.scrollIntoView) n.scrollIntoView({ block: 'nearest' });
  }

  function choose(newItem) {
    const before = e.vue;
    e = viewState(newItem);
    writeMemory(e);
    if (e.vue !== before) {
      checkedList.clear();
      cursor = null;
      anchor = null;
      confirmation = null;
      items = [];
      load();
      return;
    }
    draw();
  }

  // -- events -----------------------------------------------------------------------------

  column.addEventListener('click', (ev) => {
    const t = ev.target;
    const of = (s) => t.closest && t.closest(s);
    const m = byId();
    let b;
    if ((b = of('[data-serie]'))) {
      const k = b.getAttribute('data-serie');
      if (expandedSeries.has(k)) expandedSeries.delete(k); else expandedSeries.add(k);
      return drawList();
    }
    if ((b = of('[data-ranger]'))) {
      const it = m.get(Number(b.getAttribute('data-ranger')));
      return it && action('ranger', [it]);
    }
    if ((b = of('[data-tout]'))) {
      const g = groupUp(visible(), e.groupe, clock()).find((x) => x.cle === b.getAttribute('data-tout'));
      return g && action('ranger', g.items);
    }
    if ((b = of('[data-geste]'))) {
      const key = b.getAttribute('data-geste');
      const chosenList = [...checkedList].map((id) => m.get(id)).filter(Boolean);
      if (key === 'archiver') {
        confirmation = { cle: key, cibles: actionTargets(key, chosenList) };
        return drawBatch();
      }
      return action(key, chosenList);
    }
    if (of('[data-confirmer]') && confirmation) {
      return action(confirmation.cle, confirmation.cibles);
    }
    if (of('[data-renoncer]')) { confirmation = null; return drawBatch(); }
    if (of('[data-decocher]')) { checkedList.clear(); drawBatch(); return drawList(); }
    if (of('.docs-toast-undo') && banner && banner.annuler) return banner.annuler();
    if (t.classList && t.classList.contains('docs-g-case')) {
      const sec = of('.docs-g');
      const g = sec && groupUp(visible(), e.groupe, clock()).find((x) => x.cle === sec.getAttribute('data-groupe'));
      if (!g) return;
      const all = g.items.every((i) => checkedList.has(i.id));
      for (const i of g.items) (all ? checkedList.delete(i.id) : checkedList.add(i.id));
      drawBatch();
      return drawList();
    }
    if (t.classList && t.classList.contains('docs-r-case')) {
      const r = of('.docs-r');
      return r && toggleChecked(Number(r.getAttribute('data-id')), ev.shiftKey);
    }
    // Shift+click on a line: a range of checkboxes, not an opened link.
    const r = of('.docs-r');
    if (r && ev.shiftKey && anchor != null) {
      ev.preventDefault();
      return toggleChecked(Number(r.getAttribute('data-id')), true);
    }
    if (r) cursor = Number(r.getAttribute('data-id'));
  });

  function active() {
    // The displayed screen (`.view.on`, app.js), outside the locked screen.
    return column.isConnected && root.classList.contains('on') && !root.closest('[hidden]');
  }

  document.addEventListener('keydown', (ev) => {
    if (!active()) return;
    const k = shortcut(ev);
    if (!k) return;
    const ids = shownOrder();
    const m = byId();
    if (k === 'bas' || k === 'haut') {
      const id = moveItem(ids, cursor, k === 'bas' ? 1 : -1);
      if (id != null) { ev.preventDefault(); setCursor(id); }
      return;
    }
    if (k === 'vider') {
      if (confirmation) { confirmation = null; return drawBatch(); }
      if (checkedList.size) { checkedList.clear(); drawBatch(); drawList(); }
      return;
    }
    if (cursor == null || !ids.includes(cursor)) return;
    if (k === 'cocher') { ev.preventDefault(); return toggleChecked(cursor, false); }
    if (k === 'ranger') {
      ev.preventDefault();
      const chosenList = checkedList.size ? [...checkedList].map((id) => m.get(id)).filter(Boolean) : [m.get(cursor)];
      cursor = nextAfter(ids, cursor, chosenList.filter(fileable).map((i) => i.id));
      return action('ranger', chosenList);
    }
    if (k === 'ouvrir' && /** @type {Element} */ (ev.target).tagName !== 'A' && /** @type {Element} */ (ev.target).tagName !== 'BUTTON') {
      const link = body.querySelector(`.docs-r[data-id="${cursor}"] a.docs-r-link`);
      if (link) { ev.preventDefault(); link.click(); }
    }
  });

  // On a phone: swiping a line left files it, a long press checks it. Vertical scrolling
  // stays with the browser.
  let finger = /** @type {{ r: HTMLElement, id: number, x: number, y: number, dx: number, dy: number, long: boolean, minute?: ReturnType<typeof setTimeout> }|null} */ (null);
  body.addEventListener('touchstart', (ev) => {
    const r = /** @type {HTMLElement|null} */ (ev.target instanceof Element ? ev.target.closest('.docs-r') : null);
    if (!r || ev.touches.length !== 1) return;
    const t = ev.touches[0];
    const id = Number(r.getAttribute('data-id'));
    finger = { r, id, x: t.clientX, y: t.clientY, dx: 0, dy: 0, long: false };
    finger.minute = setTimeout(() => {
      if (!finger || Math.abs(finger.dx) > 8 || Math.abs(finger.dy) > 8) return;
      finger.long = true;
      toggleChecked(id, false);
    }, LONG_PRESS_MS);
  }, { passive: true });
  body.addEventListener('touchmove', (ev) => {
    if (!finger) return;
    const t = ev.touches[0];
    finger.dx = t.clientX - finger.x;
    finger.dy = t.clientY - finger.y;
    if (finger.dx < 0 && Math.abs(finger.dy) < Math.abs(finger.dx) / 2) {
      finger.r.style.transform = `translateX(${Math.max(finger.dx, -140)}px)`;
      finger.r.classList.toggle('swipe', swiped(finger.dx, finger.dy));
    }
  }, { passive: true });
  const release = (ev) => {
    if (!finger) return;
    clearTimeout(finger.minute);
    const d = finger;
    finger = null;
    d.r.style.transform = '';
    d.r.classList.remove('swipe');
    if (d.long) { if (ev.cancelable) ev.preventDefault(); return; }
    if (ev.type === 'touchend' && swiped(d.dx, d.dy)) {
      const it = byId().get(d.id);
      if (it && fileable(it)) action('ranger', [it]);
    }
  };
  body.addEventListener('touchend', release);
  body.addEventListener('touchcancel', release);

  load();
  addEventListener('odea:context-filter', () => load(undefined, true));
  return { relire: (opts) => load(opts, true) };
}
