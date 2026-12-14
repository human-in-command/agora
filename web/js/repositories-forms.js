/*
 * Agora v2 — repositories-forms.js:
 * versioned sheet editor with pre-flight check, version history / restore / unmerge,
 * canonical keys / merge form, and manual project creation form on the Projects screen.
 *
 * Native ES module, no build tool; imported by repositories.js.
 */

import { api, clear, h } from './core.js';
import { tp } from './i18n-pure.js';
import { spacePills, nextProjectSpaces, contextLabels } from './context-filter-pure.js';
import {
  formatPreflightIssue,
  formatReferenceLines,
  joinLines,
  parseLines,
  parseReferenceLines,
} from './repositories-pure.js';
import { formatDateShort, pill } from './repositories-shared.js';

/**
 * Creates the sheet editor, history, keys/merge, and project creation form renderers.
 */
export function createRepositoriesForms(ctx) {
  function renderEditForm(repo) {
    const sh = repo.sheet || {};
    const titleIn = h('input', { class: 'rp-input', type: 'text', value: sh.title || '', maxlength: '160' });
    const missionIn = h('input', { class: 'rp-input', type: 'text', value: sh.mission || '', maxlength: '400' });
    const purposeIn = h('textarea', { class: 'rp-textarea', rows: '4' }, sh.purpose || '');
    const askIn = h('textarea', { class: 'rp-textarea', rows: '4' }, joinLines(sh.what_to_ask));
    const respIn = h('textarea', { class: 'rp-textarea', rows: '4' }, sh.responsibilities || '');
    const oosIn = h('textarea', { class: 'rp-textarea', rows: '4' }, joinLines(sh.out_of_scope));
    const statusIn = h('select', { class: 'rp-select' },
      h('option', { value: 'active', text: tp('repos.status_active'), selected: (sh.status || repo.status) === 'active' }),
      h('option', { value: 'archived', text: tp('repos.status_archived'), selected: (sh.status || repo.status) === 'archived' }),
    );
    const refsIn = h('textarea', { class: 'rp-textarea', rows: '3', placeholder: tp('repos.refs_ph') },
      formatReferenceLines(sh.references));
    const projIn = h('input', { class: 'rp-input', type: 'text', value: sh.project_key || '', maxlength: '40' });
    const reasonIn = h('input', { class: 'rp-input', type: 'text', placeholder: tp('repos.reason_ph'), maxlength: '300' });

    const collect = () => ({
      base_version: repo.current_version || 0,
      title: titleIn.value.trim(),
      mission: missionIn.value.trim(),
      purpose: purposeIn.value.trim(),
      what_to_ask: parseLines(askIn.value),
      responsibilities: respIn.value.trim(),
      out_of_scope: parseLines(oosIn.value),
      status: statusIn.value,
      references: parseReferenceLines(refsIn.value),
      project_key: projIn.value.trim() || null,
      reason: reasonIn.value.trim(),
    });

    const pfHost = h('div', { class: 'rp-pf-box' });
    const paintPreflight = (res) => {
      clear(pfHost);
      if (!res) return;
      if (res.ok) {
        pfHost.appendChild(h('div', { class: 'rp-banner rp-tone-ok', text: tp('repos.preflight_ok') }));
        return;
      }
      pfHost.appendChild(h('div', { class: 'rp-issues' },
        h('div', { class: 'rp-issues-title', text: tp('repos.preflight_issues_count', { n: (res.issues || []).length }) }),
        h('ul', {}, ...(res.issues || []).map((it) => {
          const fmt = formatPreflightIssue(it, tp);
          return h('li', {}, h('code', { text: fmt.field }), ' — ', fmt.message,
            fmt.suggestion ? h('span', { class: 'rp-muted', text: ` (${fmt.suggestion})` }) : null);
        })),
      ));
    };
    paintPreflight(ctx.getPreflightResult());

    const row = (labelKey, control) => h('label', { class: 'rp-form-row' },
      h('span', { class: 'rp-field-label', text: tp(labelKey) }),
      control,
    );

    return h('form', {
      class: 'rp-card rp-edit-form',
      onsubmit: async (ev) => {
        ev.preventDefault();
        try {
          const updated = await api('PUT', `/api/v3/ui/projects/${repo.id}/sheet`, collect());
          ctx.setDetail(updated);
          ctx.setMode('view');
          ctx.setPreflightResult(null);
          ctx.setFeedback(tp('repos.saved_version', { v: updated.current_version }), 'ok');
          await ctx.loadRepositories();
        } catch (e) {
          if (e.body && Array.isArray(e.body.issues)) {
            const fail = { ok: false, issues: e.body.issues };
            ctx.setPreflightResult(fail);
            paintPreflight(fail);
          } else {
            ctx.setFeedback((e.body && e.body.why) || e.message, 'bad');
            ctx.render();
          }
        }
      },
    },
      h('h3', { text: tp('repos.edit_title') }),
      pfHost,
      row('repos.field_title', titleIn),
      row('repos.field_mission', missionIn),
      row('repos.field_purpose', purposeIn),
      row('repos.field_what_to_ask_lines', askIn),
      row('repos.field_responsibilities', respIn),
      row('repos.field_out_of_scope_lines', oosIn),
      row('repos.field_status', statusIn),
      h('hr', { class: 'rp-sep' }),
      h('div', { class: 'rp-sub-label', text: tp('repos.internal_title') }),
      row('repos.field_references_lines', refsIn),
      row('repos.field_project', projIn),
      row('repos.field_reason', reasonIn),
      h('div', { class: 'rp-form-actions' },
        h('button', {
          class: 'btn',
          type: 'button',
          text: tp('repos.btn_check'),
          onclick: async () => {
            try {
              const res = await api('POST', `/api/v3/ui/projects/${repo.id}/sheet/check`, collect());
              ctx.setPreflightResult(res);
              paintPreflight(res);
            } catch (e) {
              clear(pfHost);
              pfHost.appendChild(h('div', { class: 'rp-banner rp-tone-bad', text: (e.body && e.body.why) || e.message }));
            }
          },
        }),
        h('button', { class: 'btn primary', type: 'submit', text: tp('repos.btn_save') }),
        h('button', {
          class: 'btn',
          type: 'button',
          text: tp('repos.btn_cancel'),
          onclick: () => { ctx.setMode('view'); ctx.setPreflightResult(null); ctx.render(); },
        }),
      ),
    );
  }

  function renderHistory(repo) {
    const versions = repo.versions || [];
    if (versions.length === 0) {
      return h('div', { class: 'rp-card empty', text: tp('repos.no_history') });
    }
    const previewVersion = ctx.getPreviewVersion();
    const chosen = versions.find((v) => v.version === previewVersion) || versions[0];

    const list = h('div', { class: 'rp-hist-list' }, ...versions.map((v) =>
      h('button', {
        class: `rp-hist-item${chosen && v.version === chosen.version ? ' on' : ''}`,
        type: 'button',
        onclick: () => { ctx.setPreviewVersion(v.version); ctx.render(); },
      },
        h('div', { class: 'rp-hist-top' },
          h('strong', { text: `v${v.version}` }),
          v.version === repo.current_version ? pill(tp('repos.current_ver'), 'live') : null,
          v.restored_from ? pill(tp('repos.restored_from', { v: v.restored_from }), 'accent') : null,
          !v.preflight_ok ? pill(tp('repos.badge_to_review'), 'bad') : null,
        ),
        h('div', { class: 'rp-muted', text: `${formatDateShort(v.created_at)} · ${v.author_label}` }),
        v.reason ? h('div', { class: 'rp-hist-reason', text: v.reason }) : null,
      ),
    ));

    const preview = chosen ? h('div', { class: 'rp-hist-preview' },
      h('div', { class: 'rp-card-head' },
        h('h3', { text: `v${chosen.version} — ${chosen.title || repo.display_name}` }),
        chosen.version !== repo.current_version
          ? h('button', {
            class: 'btn primary',
            type: 'button',
            text: tp('repos.btn_restore', { v: chosen.version }),
            onclick: async () => {
              try {
                const updated = await api('POST', `/api/v3/ui/projects/${repo.id}/sheet/${chosen.version}/restore`, {});
                ctx.setDetail(updated);
                ctx.setMode('view');
                ctx.setFeedback(tp('repos.restored_ok', { v: chosen.version, newv: updated.current_version }), 'ok');
                await ctx.loadRepositories();
              } catch (e) {
                ctx.setFeedback((e.body && e.body.why) || e.message, 'bad');
                ctx.render();
              }
            },
          })
          : null,
      ),
      h('p', { class: 'rp-mission', text: chosen.mission || '—' }),
      chosen.purpose ? h('p', { class: 'rp-pre', text: chosen.purpose }) : null,
      chosen.responsibilities ? h('p', { class: 'rp-pre', text: chosen.responsibilities }) : null,
    ) : null;

    const merged = repo.merged_repositories || [];
    const mergedCard = merged.length > 0
      ? h('section', { class: 'rp-card' },
        h('div', { class: 'rp-card-head' }, h('h3', { text: tp('repos.merged_title') })),
        h('ul', { class: 'rp-alias-list' }, ...merged.map((m) => h('li', { class: 'rp-alias-row' },
          h('span', { text: tp('repos.merged_from', {
            name: m.display_name,
            key: m.canonical_key,
            date: formatDateShort(m.merged_at),
            by: m.merged_by,
          }) }),
          h('button', {
            class: 'btn rp-btn-sm',
            type: 'button',
            text: tp('repos.btn_unmerge'),
            onclick: async () => {
              try {
                await api('POST', `/api/v3/ui/projects/${m.id}/unmerge`, {});
                ctx.setFeedback(tp('repos.unmerged_ok', { name: m.display_name }), 'ok');
                await ctx.loadRepositories();
              } catch (e) {
                ctx.setFeedback((e.body && e.body.why) || e.message, 'bad');
                ctx.render();
              }
            },
          }),
        ))),
      )
      : null;

    return h('div', { class: 'rp-sections' },
      h('section', { class: 'rp-card rp-hist-wrap' }, list, preview),
      mergedCard,
    );
  }

  function renderKeysForm(repo) {
    const keyIn = h('input', { class: 'rp-input', type: 'text', value: repo.canonical_key || '' });
    const aliasesIn = h('textarea', { class: 'rp-textarea', rows: '4' }, joinLines(repo.key_aliases));

    const keysForm = h('form', {
      class: 'rp-card rp-edit-form',
      onsubmit: async (ev) => {
        ev.preventDefault();
        try {
          const updated = await api('PUT', `/api/v3/ui/projects/${repo.id}/keys`, {
            canonical_key: keyIn.value.trim(),
            key_aliases: parseLines(aliasesIn.value),
          });
          ctx.setDetail(updated);
          ctx.setMode('view');
          ctx.setFeedback(tp('repos.keys_saved'), 'ok');
          await ctx.loadRepositories();
        } catch (e) {
          ctx.setFeedback((e.body && e.body.why) || e.message, 'bad');
          ctx.render();
        }
      },
    },
      h('h3', { text: tp('repos.keys_title') }),
      h('label', { class: 'rp-form-row' },
        h('span', { class: 'rp-field-label', text: tp('repos.field_key') }),
        keyIn,
      ),
      h('label', { class: 'rp-form-row' },
        h('span', { class: 'rp-field-label', text: tp('repos.field_aliases_lines') }),
        aliasesIn,
      ),
      h('div', { class: 'rp-form-actions' },
        h('button', { class: 'btn primary', type: 'submit', text: tp('repos.save') }),
        h('button', { class: 'btn', type: 'button', text: tp('repos.btn_cancel'), onclick: () => { ctx.setMode('view'); ctx.render(); } }),
      ),
    );

    const overview = ctx.getOverview();
    const others = ((overview && overview.items) || []).filter((r) => r.id !== repo.id);
    let mergeCard = null;
    if (others.length > 0) {
      const otherSel = h('select', { class: 'rp-select', 'aria-label': tp('repos.same_select') },
        h('option', { value: '', text: tp('repos.same_select') }),
        ...others.map((o) => h('option', { value: String(o.id), text: `${o.display_name} (${o.canonical_key})` })),
      );
      mergeCard = h('form', {
        class: 'rp-card rp-edit-form',
        onsubmit: async (ev) => {
          ev.preventDefault();
          if (!otherSel.value) return;
          try {
            const res = await api('POST', '/api/v3/ui/projects/same', {
              first_repository_id: repo.id,
              second_repository_id: Number(otherSel.value),
            });
            ctx.setSelectedId(res.kept && res.kept.id ? res.kept.id : repo.id);
            ctx.setMode('view');
            ctx.setFeedback(tp('repos.merged_ok', {
              absorbed: res.absorbed_display_name,
              kept: (res.kept && res.kept.display_name) || '',
            }), 'ok');
            await ctx.loadRepositories();
          } catch (e) {
            ctx.setFeedback((e.body && e.body.why) || e.message, 'bad');
            ctx.render();
          }
        },
      },
        h('h3', { text: tp('repos.same_title') }),
        h('p', { class: 'rp-muted', text: tp('repos.same_help') }),
        otherSel,
        h('div', { class: 'rp-form-actions' },
          h('button', { class: 'btn', type: 'submit', text: tp('repos.btn_merge') }),
        ),
      );
    }

    return h('div', { class: 'rp-sections' }, keysForm, mergeCard);
  }

  function renderCreateForm() {
    // A project without a sheet: the form starts from what the machine declares.
    const draft = ctx.getCreateDraft() || {};
    const nameIn = h('input', { class: 'rp-input', type: 'text', placeholder: tp('repos.create_name_ph'), value: draft.name || '' });
    const remoteIn = h('input', { class: 'rp-input', type: 'text', placeholder: tp('repos.create_remote_ph') });
    const pathIn = h('input', { class: 'rp-input', type: 'text', placeholder: tp('repos.presence_path_ph'), value: draft.path || '' });
    const roleIn = h('input', { class: 'rp-input', type: 'text', placeholder: tp('repos.presence_role_ph') });
    const overview = ctx.getOverview();
    const machines = (overview && overview.machines) || [];
    const machineSel = h('select', { class: 'rp-select' },
      h('option', { value: '', text: '—' }),
      ...machines.map((m) => h('option', { value: m.name, text: m.name, selected: !!draft.machine && m.name === draft.machine })),
    );
    const msg = h('div', { class: 'rp-inline-msg' });
    let createSpaces = { spaces: [], all_spaces: false };
    const tagsGroup = h('span', { class: 'rp-ctx-tags', role: 'group', 'aria-label': contextLabels().tag_group });
    const drawCreateTags = () => {
      clear(tagsGroup);
      const spacesList = ctx.getSpacesList();
      for (const p of spacePills(createSpaces.spaces, createSpaces.all_spaces, spacesList)) {
        tagsGroup.appendChild(h('button', {
          class: 'rp-ctx-pill' + (p.on ? ' on' : ''), type: 'button', 'aria-pressed': p.on ? 'true' : 'false',
          'data-space-key': p.key,
          onclick: () => {
            createSpaces = nextProjectSpaces(createSpaces.spaces, createSpaces.all_spaces, p.key, spacesList);
            drawCreateTags();
          },
        }, h('span', { class: 'rp-ctx-check', 'aria-hidden': 'true', text: p.on ? '✓' : '+' }), p.label));
      }
    };
    drawCreateTags();

    return h('form', {
      class: 'rp-card rp-edit-form',
      onsubmit: async (ev) => {
        ev.preventDefault();
        msg.textContent = '';
        try {
          const body = {
            display_name: nameIn.value.trim(),
            remote: remoteIn.value.trim(),
            path: pathIn.value.trim(),
            role: roleIn.value.trim(),
            machine: machineSel.value,
          };
          if (createSpaces.all_spaces) {
            body.all_spaces = true;
          } else if (createSpaces.spaces.length) {
            body.spaces = createSpaces.spaces;
          }
          const created = await api('POST', '/api/v3/ui/projects', body);
          ctx.setSelectedId(created.id);
          ctx.setSelectedKey(null);
          ctx.setMode('edit');
          ctx.setFeedback(tp('repos.created_ok', { name: created.display_name }), 'ok');
          await ctx.loadRepositories();
        } catch (e) {
          msg.textContent = (e.body && e.body.why) || e.message;
        }
      },
    },
      h('h3', { text: tp('repos.new_repo_manual') }),
      h('p', { class: 'rp-create-help', text: tp('repos.new_repo_help') }),
      msg,
      h('label', { class: 'rp-form-row' }, h('span', { class: 'rp-field-label', text: tp('repos.field_display_name') }), nameIn),
      h('label', { class: 'rp-form-row' }, h('span', { class: 'rp-field-label', text: tp('repos.field_remote') }), remoteIn),
      h('label', { class: 'rp-form-row' }, h('span', { class: 'rp-field-label', text: tp('repos.machine_label') }), machineSel),
      h('label', { class: 'rp-form-row' }, h('span', { class: 'rp-field-label', text: tp('repos.presence_path_ph') }), pathIn),
      h('label', { class: 'rp-form-row' }, h('span', { class: 'rp-field-label', text: tp('repos.presence_role_ph') }), roleIn),
      h('div', { class: 'rp-form-row' }, h('span', { class: 'rp-field-label', text: contextLabels().tag_group }), tagsGroup),
      h('div', { class: 'rp-form-actions' },
        h('button', { class: 'btn primary', type: 'submit', text: tp('repos.create_btn') }),
        h('button', { class: 'btn', type: 'button', text: tp('repos.btn_cancel'), onclick: () => { ctx.setMode('view'); ctx.render(); } }),
      ),
    );
  }

  return { renderEditForm, renderHistory, renderKeysForm, renderCreateForm };
}
