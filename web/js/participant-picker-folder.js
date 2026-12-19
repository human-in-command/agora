/*
 * Odea v2 — participant-picker-folder.js: the remote folder browser ("Other folder…")
 * inside the participant picker modal (see participant-picker.js).
 * Native ES module, no build tool; wired through the shared context object.
 */

/** @template {keyof import('../../tests/front/types/api.generated.js').Routes} R @typedef {import('../../tests/front/types/api.generated.js').Reply<R>} Reply */
import { tp } from './i18n-pure.js';
import { api, clear, h } from './core.js';
import { machineForRepo } from './machines-pure.js';

function buildFolderBrowserDom() {
  const pathNav = h('span', { class: 'lc-nav-path' });
  const listNav = h('div', { class: 'lc-nav-list', role: 'list' });
  const statusNav = h('span', { class: 'ppl-err', role: 'status' });
  const topNav = h('button', { class: 'btn small', type: 'button', text: tp('cp.up') });
  const rereadNav = h('button', {
    class: 'link', type: 'button', text: tp('cp.reread'), title: tp('cp.reread_tip'),
  });
  const chooseNav = h('button', {
    class: 'btn primary small', type: 'button', text: tp('cp.pick_folder'), disabled: true,
  });
  const closeNav = h('button', { class: 'btn small', type: 'button', text: tp('cp.close') });
  const nav = h('div', { class: 'lc-nav fp-nav', hidden: true },
    h('div', { class: 'lc-nav-head' }, topNav, pathNav),
    listNav,
    h('div', { class: 'ppl-add-act' }, rereadNav, h('span', { class: 'pt-fill' }), closeNav, chooseNav),
    statusNav);
  return { pathNav, listNav, statusNav, topNav, rereadNav, chooseNav, closeNav, nav };
}

/**
 * @param {ReturnType<typeof buildFolderBrowserDom>} dom
 * @param {Reply<'POST /api/v3/ui/machines/browse'>} view
 * @param {{ roots?: string[] }} offer
 * @param {(path: string) => void} onOpen
 */
function renderFolderEntries(dom, view, offer, onOpen) {
  dom.pathNav.textContent = view.path || tp('cp.roots_list', { racines: (view.roots || []).join(', ') });
  dom.pathNav.title = dom.pathNav.textContent;
  dom.topNav.disabled = !view.path || (!view.parent && (offer.roots || []).length < 2);
  dom.chooseNav.disabled = !view.path;
  clear(dom.listNav);
  if (!view.entries.length) {
    dom.listNav.appendChild(h('div', { class: 'lc-nav-empty', text: tp('cp.no_subfolder') }));
  }
  for (const e of view.entries) {
    dom.listNav.appendChild(h('button', {
      class: 'lc-nav-entry', type: 'button', role: 'listitem', title: e.path,
      onclick: () => onOpen(e.path),
    },
    h('span', { class: 'lc-nav-name', text: e.name }),
    e.repository ? h('span', { class: 'lc-nav-badge', text: tp('cp.repo') }) : null,
    e.repository && e.to_approve ? h('span', { class: 'lc-nav-badge warn', text: tp('cp.to_approve') }) : null));
  }
  if (view.truncated) {
    dom.listNav.appendChild(h('div', { class: 'lc-nav-empty', text: tp('cp.truncated') }));
  }
}

export function createFolderBrowser(ctx) {
  const { draft, created } = ctx;
  const dom = buildFolderBrowserDom();
  ctx.nav = dom.nav;
  /** @type {Reply<'POST /api/v3/ui/machines/browse'> | null} */ let navView = null;

  function openNav() {
    if (!draft.machine) draft.machine = machineForRepo(ctx.offers, '');
    ctx.ensureToolValid();
    dom.nav.hidden = false;
    navigateFolder(navView && navView.path && draft.dossier ? navView.path : null);
  }

  async function navigateFolder(filePath, reread) {
    const o = ctx.offerOf(draft);
    if (!o) return;
    if (!filePath && (o.roots || []).length === 1) filePath = o.roots[0];
    dom.statusNav.textContent = '';
    clear(dom.listNav).appendChild(h('div', { class: 'lc-nav-empty', text: tp('cp.reading_machine') }));
    dom.chooseNav.disabled = true;
    try {
      navView = /** @type {Reply<'POST /api/v3/ui/machines/browse'>} */ (await api('POST', '/api/v3/ui/machines/browse', {
        machine: o.machine, tool: o.tool, path: filePath || null, reread: !!reread,
      }));
    } catch (e) {
      clear(dom.listNav);
      if (e.status !== 401) dom.statusNav.textContent = (e.body && e.body.why) || tp('cp.no_answer');
      return;
    }
    if (reread) await ctx.rereadOffers(true);
    renderFolderEntries(dom, navView, o, (p) => navigateFolder(p));
  }

  dom.topNav.addEventListener('click', () => navView && navigateFolder(navView.parent || null));
  dom.rereadNav.addEventListener('click', () => navigateFolder(navView ? navView.path : null, true));
  dom.closeNav.addEventListener('click', () => { dom.nav.hidden = true; ctx.updateSteps(); });
  dom.chooseNav.addEventListener('click', () => {
    if (!navView || !navView.path) return;
    draft.dossier = { chemin: navView.path, to_approve: !!navView.to_approve, repository: !!navView.repository };
    draft.depot = '';
    draft.touche = true;
    dom.nav.hidden = true;
    if (!created) ctx.choosePlaceOpen = false;
    ctx.paintAll();
  });

  return { openNav, navigateFolder };
}
