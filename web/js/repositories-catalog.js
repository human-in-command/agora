/*
 * Agora v2 — repositories-catalog.js:
 * the Projects catalog grid, search/filter toolbar, sheetless repository cards, Spaces
 * manager drawer, and Forge host aliases drawer.
 *
 * Native ES module, no build tool; imported by repositories.js.
 */

import { $, api, clear, h } from './core.js';
import { tn, tp } from './i18n-pure.js';
import {
  FILTERS,
  cardHeading,
  cardShortHeading,
  cardMachines,
  formatActivitySummary,
  repoActivityScore,
  repoBadges,
  sheetlessId,
} from './repositories-pure.js';
import { repoSlot } from './machines-pure.js';
import {
  badgeLabel,
  pill,
  renderHostChip,
  renderMandatePill,
  renderMatchPill,
} from './repositories-shared.js';

/**
 * Creates the catalog & header-drawer renderers bound to the Projects screen controller.
 */
export function createRepositoriesCatalog(ctx) {
  function renderSpacesManager() {
    const msgEl = h('div', { class: 'rp-inline-msg' });
    const labelInput = h('input', {
      class: 'rp-input',
      type: 'text',
      placeholder: tp('repos.space_new_ph'),
      'aria-label': tp('repos.space_new_ph'),
    });

    const createForm = h('form', {
      class: 'rp-alias-form',
      onsubmit: async (ev) => {
        ev.preventDefault();
        msgEl.textContent = '';
        const label = labelInput.value.trim();
        if (!label) return;
        try {
          await api('POST', '/api/v3/ui/spaces', { label });
          labelInput.value = '';
          ctx.setPendingDeleteSpace(null);
          await ctx.reloadAfterSpacesChange();
        } catch (e) {
          msgEl.textContent = (e.body && e.body.why) || e.message;
        }
      },
    },
      labelInput,
      h('button', { class: 'btn primary', type: 'submit', text: tp('repos.add') }),
    );

    const pendingDeleteSpace = ctx.getPendingDeleteSpace();
    const confirmBanner = pendingDeleteSpace ? h('div', { class: 'rp-banner rp-tone-bad', role: 'alert' },
      h('span', { text: pendingDeleteSpace.why }),
      h('div', { class: 'rp-head-actions' },
        h('button', {
          class: 'btn rp-btn-sm',
          type: 'button',
          text: tp('repos.space_delete_confirm'),
          onclick: async () => {
            const targetKey = pendingDeleteSpace.key;
            msgEl.textContent = '';
            try {
              await api('DELETE', `/api/v3/ui/spaces/${encodeURIComponent(targetKey)}?confirm=true`);
              ctx.setPendingDeleteSpace(null);
              await ctx.reloadAfterSpacesChange();
            } catch (e) {
              msgEl.textContent = (e.body && e.body.why) || e.message;
            }
          },
        }),
        h('button', {
          class: 'btn rp-btn-sm',
          type: 'button',
          text: tp('repos.space_cancel'),
          onclick: () => { ctx.setPendingDeleteSpace(null); ctx.render(); },
        }),
      ),
    ) : null;

    const renamingSpaceKey = ctx.getRenamingSpaceKey();
    const list = h('ul', { class: 'rp-alias-list' }, ...ctx.getSpacesList().map((sp) => {
      if (renamingSpaceKey === sp.key) {
        const editIn = h('input', {
          class: 'rp-input',
          type: 'text',
          value: sp.label,
          'aria-label': tp('repos.space_rename'),
        });
        return h('li', { class: 'rp-alias-row' },
          h('form', {
            class: 'rp-alias-form',
            onsubmit: async (ev) => {
              ev.preventDefault();
              msgEl.textContent = '';
              const nextLabel = editIn.value.trim();
              if (!nextLabel) return;
              try {
                await api('PATCH', `/api/v3/ui/spaces/${encodeURIComponent(sp.key)}`, { label: nextLabel });
                ctx.setRenamingSpaceKey(null);
                await ctx.reloadAfterSpacesChange();
              } catch (e) {
                msgEl.textContent = (e.body && e.body.why) || e.message;
              }
            },
          },
            editIn,
            h('button', { class: 'btn primary rp-btn-sm', type: 'submit', text: tp('repos.space_save') }),
            h('button', {
              class: 'btn rp-btn-sm',
              type: 'button',
              text: tp('repos.space_cancel'),
              onclick: () => { ctx.setRenamingSpaceKey(null); ctx.render(); },
            }),
          ),
        );
      }

      return h('li', { class: 'rp-alias-row' },
        h('strong', { text: sp.label }),
        h('span', { class: 'rp-muted', text: tp('repos.space_projects', { n: sp.project_count || 0 }) }),
        sp.is_default ? h('span', { class: 'rp-pill', text: tp('repos.space_default') }) : null,
        h('button', {
          class: 'btn rp-btn-sm',
          type: 'button',
          text: tp('repos.space_rename'),
          onclick: () => { ctx.setRenamingSpaceKey(sp.key); ctx.setPendingDeleteSpace(null); ctx.render(); },
        }),
        sp.is_default ? null : h('button', {
          class: 'btn rp-btn-sm',
          type: 'button',
          text: tp('repos.delete'),
          onclick: async () => {
            msgEl.textContent = '';
            try {
              await api('DELETE', `/api/v3/ui/spaces/${encodeURIComponent(sp.key)}`);
              ctx.setPendingDeleteSpace(null);
              await ctx.reloadAfterSpacesChange();
            } catch (e) {
              if (e && e.status === 409 && e.body && e.body.error === 'space_in_use') {
                ctx.setPendingDeleteSpace({ key: sp.key, label: sp.label, why: e.body.why || e.message });
                ctx.render();
                return;
              }
              msgEl.textContent = (e.body && e.body.why) || e.message;
            }
          },
        }),
      );
    }));

    return h('section', { class: 'rp-card rp-aliases-card rp-spaces-card' },
      h('div', { class: 'rp-card-head' },
        h('h2', { text: tp('repos.spaces') }),
        h('span', { class: 'rp-muted', text: tp('repos.spaces_help') }),
      ),
      confirmBanner,
      list,
      createForm,
      msgEl,
    );
  }

  function renderForgeAliases() {
    const overview = ctx.getOverview();
    const aliases = (overview && overview.forge_aliases) || [];
    const aliasInput = h('input', {
      class: 'rp-input',
      type: 'text',
      placeholder: tp('repos.alias_host_ph'),
      'aria-label': tp('repos.alias_host_ph'),
    });
    const canonInput = h('input', {
      class: 'rp-input',
      type: 'text',
      placeholder: tp('repos.canonical_host_ph'),
      'aria-label': tp('repos.canonical_host_ph'),
    });
    const msgEl = h('div', { class: 'rp-inline-msg' });

    const form = h('form', {
      class: 'rp-alias-form',
      onsubmit: async (ev) => {
        ev.preventDefault();
        msgEl.textContent = '';
        try {
          await api('POST', '/api/v3/ui/forge-aliases', {
            alias_host: aliasInput.value.trim(),
            canonical_host: canonInput.value.trim(),
          });
          aliasInput.value = '';
          canonInput.value = '';
          await ctx.loadRepositories();
        } catch (e) {
          msgEl.textContent = (e.body && e.body.why) || e.message;
        }
      },
    },
      aliasInput,
      h('span', { class: 'rp-arrow', text: '→' }),
      canonInput,
      h('button', { class: 'btn primary', type: 'submit', text: tp('repos.add') }),
    );

    const list = aliases.length === 0
      ? h('p', { class: 'rp-muted', text: tp('repos.no_forge_aliases') })
      : h('ul', { class: 'rp-alias-list' }, ...aliases.map((a) =>
        h('li', { class: 'rp-alias-row' },
          h('code', { text: a.alias_host }),
          h('span', { class: 'rp-arrow', text: '→' }),
          h('code', { text: a.canonical_host }),
          h('button', {
            class: 'btn rp-btn-sm',
            type: 'button',
            text: tp('repos.delete'),
            onclick: async () => {
              await api('DELETE', `/api/v3/ui/forge-aliases/${a.id}`);
              await ctx.loadRepositories();
            },
          }),
        ),
      ));

    return h('section', { class: 'rp-card rp-aliases-card' },
      h('div', { class: 'rp-card-head' },
        h('h2', { text: tp('repos.forge_aliases') }),
        h('span', { class: 'rp-muted', text: tp('repos.forge_aliases_help') }),
      ),
      list,
      form,
      msgEl,
    );
  }

  function renderCatalog(visible, counts) {
    const searchQuery = ctx.getSearchQuery();
    const activeFilter = ctx.getActiveFilter();
    const searchInput = h('input', {
      class: 'rp-search',
      type: 'search',
      value: searchQuery,
      placeholder: tp('repos.search_ph'),
      'aria-label': tp('repos.search_ph'),
      oninput: (ev) => {
        const nextQuery = ev.target.value;
        ctx.setSearchQuery(nextQuery);
        const gridHost = $('#rp-catalog-body');
        if (gridHost) {
          clear(gridHost);
          const overview = ctx.getOverview();
          const filtered = ctx.visibleRepositories((overview && overview.items) || [], ctx.getActiveFilter(), nextQuery);
          renderCatalogBody(gridHost, filtered, nextQuery);
        }
        ctx.scheduleWhoHandlesSearch(nextQuery);
      },
    });

    const chips = h('div', { class: 'rp-chips' }, ...FILTERS.map((f) =>
      h('button', {
        class: `chip${activeFilter === f ? ' on' : ''}`,
        type: 'button',
        text: `${tp(`repos.filter_${f}`)} (${counts[f] || 0})`,
        onclick: () => { ctx.setActiveFilter(f); ctx.render(); },
      }),
    ));

    const toolbar = h('div', { class: 'rp-toolbar' },
      searchInput,
      h('div', { class: 'rp-toolbar-row' },
        chips,
        h('span', { class: 'rp-sort-hint', text: tp('repos.sorted_by_activity') }),
      ),
    );

    const body = h('div', { class: 'rp-catalog-body', id: 'rp-catalog-body' });
    renderCatalogBody(body, visible, searchQuery);

    return h('div', { class: 'rp-catalog' }, toolbar, body);
  }

  function renderCatalogBody(container, visible, query) {
    const grid = h('div', { class: 'rp-grid', id: 'rp-repo-list' });
    renderRepoCards(grid, visible);
    container.appendChild(grid);
    if (visible.length || !query) renderSheetlessCards(container, query);
  }

  /**
   * Under the card grid, the projects the machines declare without a sheet (one
   * per machine and repository): their name, their machine online/offline state,
   * and their path. The search filters them; the chips do not.
   */
  function renderSheetlessCards(container, query) {
    const sheetless = ctx.getSheetless();
    if (!sheetless.length) return;
    const q = String(query || '').trim().toLowerCase();
    const visible = sheetless.filter((d) => !q
      || `${d.name} ${d.machine} ${d.path || d.key}`.toLowerCase().includes(q));
    if (!visible.length) return;
    const selectedKey = ctx.getSelectedKey();
    const section = h('section', { class: 'rp-sheetless-section' },
      h('div', { class: 'rp-side-title', title: tp('repos.sheetless_title'),
        text: tp('repos.sheetless_n', { n: visible.length }) }),
      h('div', { class: 'rp-grid rp-grid-sheetless' }, ...visible.map((d) => {
        const id = sheetlessId(d.machine, d.key);
        const state = repoSlot(d, []);
        const online = Boolean(d.host && d.host.connector && d.host.connector.alive);
        return h('button', {
          class: `rp-project-card rp-item-sheetless${id === selectedKey ? ' on' : ''}`,
          type: 'button',
          title: tp('repos.sheetless_prompt'),
          onclick: () => ctx.selectSheetless(id),
        },
          h('div', { class: 'rp-item-top' },
            h('span', { class: 'rp-item-title', text: d.name }),
            state.etiquette ? pill(state.etiquette[0], state.etiquette[1] === 'nonoff' ? 'warn' : 'muted') : null,
          ),
          h('div', { class: 'rp-card-hosts' }, renderHostChip(d.machine, online, d.path || d.key)),
          h('div', { class: 'rp-item-mission', text: d.path || d.key }),
        );
      })),
    );
    container.appendChild(section);
  }

  function renderRepoCards(gridEl, visible) {
    if (visible.length === 0) {
      const wh = ctx.activeWhoHandlesFor(ctx.getSearchQuery());
      const hintText = wh && wh.hint ? `${tp('repos.empty_list')} ${wh.hint}` : tp('repos.empty_list');
      gridEl.appendChild(h('div', { class: 'empty rp-grid-empty', text: hintText }));
      return;
    }
    const machinesOverview = ctx.getMachinesOverview();
    const machinesList = (machinesOverview && machinesOverview.machines) || [];
    const selectedId = ctx.getSelectedId();
    for (const r of visible) {
      const badges = repoBadges(r);
      const mission = (r.sheet && r.sheet.mission) || tp('repos.no_sheet_short');
      const actScore = repoActivityScore(r);
      const liveCount = (r.activity && r.activity.live_sessions) || 0;
      const actText = formatActivitySummary(r, tn);
      const hosts = cardMachines(r, machinesList);
      const heading = cardHeading(r);
      const shortHeading = cardShortHeading(r);
      const cardClass = [
        'rp-project-card',
        liveCount > 0 ? 'rp-card-live' : (actScore > 0 ? 'rp-card-active' : ''),
        r.id === selectedId ? 'on' : '',
      ].filter(Boolean).join(' ');

      const card = h('article', {
        class: cardClass,
        role: 'button',
        tabindex: '0',
        onclick: () => ctx.selectRepo(r.id),
        onkeydown: (ev) => {
          if (ev.key === 'Enter' || ev.key === ' ') {
            ev.preventDefault();
            ctx.selectRepo(r.id);
          }
        },
      },
        // Header: the short name over the whole width, then one wrapping row of badges
        // (live sessions, context, mandate, ZDR, version) that never squeezes it.
        h('div', { class: 'rp-project-head' },
          h('span', { class: 'rp-item-title', title: heading !== shortHeading ? heading : null, text: shortHeading }),
          h('span', { class: 'rp-card-badges' },
            renderMatchPill(r._match),
            liveCount > 0 ? pill(tn('repos.activity_live', liveCount), 'live') : null,
            ctx.renderContextLabel(r),
            renderMandatePill(r),
            ctx.renderZdrPill(r),
            r.current_version > 0 ? h('span', { class: 'rp-ver', text: `v${r.current_version}` }) : null,
          ),
        ),
        shortHeading !== r.display_name ? h('div', { class: 'rp-item-name', text: r.display_name }) : null,
        h('div', { class: 'rp-item-mission', title: mission, text: mission }),
        h('div', { class: 'rp-card-meta' },
          h('span', { class: 'rp-card-activity', title: actText || null, text: actText || '' }),
          ctx.renderContextTags(r),
        ),
        badges.length > 0 ? h('div', { class: 'rp-item-meta' },
          ...badges.map((b) => pill(badgeLabel(b.kind), b.tone)),
        ) : null,
        h('div', { class: 'rp-card-footer' },
          h('div', { class: 'rp-card-hosts' },
            ...(hosts.length > 0
              ? hosts.map((host) => renderHostChip(host.machine, host.online, host.path))
              : [h('span', { class: 'rp-host-empty', text: tp('repos.no_machine') })]),
          ),
          h('button', {
            class: 'btn rp-card-thread-btn',
            type: 'button',
            text: tp('repos.open_thread'),
            onclick: (ev) => {
              ev.stopPropagation();
              ctx.openThreadForProject(r);
            },
          }),
        ),
      );
      gridEl.appendChild(card);
    }
  }

  return {
    renderSpacesManager,
    renderForgeAliases,
    renderCatalog,
    renderCatalogBody,
  };
}
