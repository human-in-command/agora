/*
 * Agora v2 — repositories-governance.js:
 * Project mandate (grant/edit/revoke/history) and exposed services (draft/publish/withdraw)
 * detail cards on the Projects screen.
 *
 * Native ES module, no build tool; imported by repositories.js.
 */

import { api, h } from './core.js';
import { tp } from './i18n-pure.js';
import {
  activeMandate,
  revokedMandates,
  serviceExposureSummary,
  serviceStateTone,
} from './repositories-pure.js';
import { formatDateShort, pill } from './repositories-shared.js';

/**
 * Creates the mandate and services detail card renderers bound to the Projects controller.
 */
export function createRepositoriesGovernance(ctx) {
  function renderMandateCard(repo) {
    const active = activeMandate(repo);
    const past = revokedMandates(repo);
    const showMandateForm = ctx.getShowMandateForm();

    const formEl = showMandateForm ? (() => {
      const scopeIn = h('textarea', {
        class: 'rp-textarea',
        rows: '3',
        maxlength: '2000',
        required: true,
        placeholder: tp('repos.mandate_scope_ph'),
        value: active ? active.scope : '',
      });
      const excIn = h('textarea', {
        class: 'rp-textarea',
        rows: '3',
        maxlength: '4000',
        placeholder: tp('repos.mandate_exceptions_ph'),
        value: active ? active.exceptions : '',
      });
      return h('form', {
        class: 'rp-mandate-form',
        onsubmit: async (ev) => {
          ev.preventDefault();
          try {
            const updated = await api('POST', `/api/v3/ui/projects/${repo.id}/mandate`, {
              scope: scopeIn.value.trim(),
              exceptions: excIn.value.trim(),
            });
            ctx.setDetail(updated);
            ctx.setShowMandateForm(false);
            ctx.setFeedback(tp('repos.mandate_saved_ok'), 'ok');
            await ctx.loadRepositories();
          } catch (err) {
            ctx.setFeedback((err.body && err.body.why) || err.message || String(err), 'bad');
            ctx.render();
          }
        },
      },
        h('label', { class: 'rp-form-row' },
          h('span', { class: 'rp-field-label', text: tp('repos.mandate_scope') }),
          scopeIn,
        ),
        h('label', { class: 'rp-form-row' },
          h('span', { class: 'rp-field-label', text: tp('repos.mandate_exceptions') }),
          excIn,
        ),
        h('div', { class: 'rp-form-actions' },
          h('button', { type: 'submit', class: 'btn primary', text: tp('repos.mandate_save') }),
          h('button', {
            type: 'button',
            class: 'btn',
            text: tp('repos.mandate_cancel'),
            onclick: () => { ctx.setShowMandateForm(false); ctx.render(); },
          }),
        ),
      );
    })() : null;

    const activeBody = active
      ? h('div', { class: 'rp-mandate-body' },
        h('div', { class: 'rp-field' },
          h('span', { class: 'rp-field-label', text: tp('repos.mandate_scope') }),
          h('p', { class: 'rp-pre', text: active.scope }),
        ),
        active.exceptions ? h('div', { class: 'rp-field' },
          h('span', { class: 'rp-field-label', text: tp('repos.mandate_exceptions') }),
          h('p', { class: 'rp-pre', text: active.exceptions }),
        ) : null,
        h('div', {
          class: 'rp-muted',
          text: tp('repos.mandate_granted', {
            by: active.granted_by || '—',
            at: formatDateShort(active.granted_at),
          }),
        }),
      )
      : h('p', { class: 'rp-muted', text: tp('repos.mandate_empty') });

    const historyEl = past.length > 0
      ? h('details', { class: 'rp-mandate-history' },
        h('summary', {
          class: 'rp-muted',
          text: tp('repos.mandate_history', { n: past.length }),
        }),
        h('ul', { class: 'rp-mandate-history-list' }, ...past.map((item) =>
          h('li', { class: 'rp-mandate-history-item' },
            h('div', { class: 'rp-pre', text: item.scope }),
            item.exceptions ? h('div', { class: 'rp-muted', text: `${tp('repos.mandate_exceptions')}: ${item.exceptions}` }) : null,
            h('div', {
              class: 'rp-muted',
              text: tp('repos.mandate_revoked_meta', {
                by: item.granted_by || '—',
                at: formatDateShort(item.granted_at),
                rby: item.revoked_by || '—',
                rat: formatDateShort(item.revoked_at),
              }),
            }),
          ),
        )),
      )
      : null;

    const actions = [];
    if (!showMandateForm) {
      actions.push(h('button', {
        type: 'button',
        class: active ? 'btn' : 'btn primary',
        text: active ? tp('repos.mandate_edit') : tp('repos.mandate_grant'),
        onclick: () => { ctx.setShowMandateForm(true); ctx.render(); },
      }));
    }
    if (active) {
      actions.push(h('button', {
        type: 'button',
        class: 'btn',
        text: tp('repos.mandate_revoke'),
        onclick: async () => {
          try {
            const updated = await api('DELETE', `/api/v3/ui/projects/${repo.id}/mandate`);
            ctx.setDetail(updated);
            ctx.setShowMandateForm(false);
            ctx.setFeedback(tp('repos.mandate_revoked_ok'), 'ok');
            await ctx.loadRepositories();
          } catch (err) {
            ctx.setFeedback((err.body && err.body.why) || err.message || String(err), 'bad');
            ctx.render();
          }
        },
      }));
    }

    return h('section', { class: 'rp-card rp-internal-card rp-mandate-card' },
      h('div', { class: 'rp-card-head' },
        h('div', { class: 'rp-detail-sub' },
          h('h3', { text: tp('repos.mandate_title') }),
          pill(tp('repos.mandate_internal_tag'), 'muted'),
          active
            ? pill(tp('repos.mandate_active'), 'live')
            : pill(tp('repos.mandate_inactive'), 'muted'),
        ),
        h('div', { class: 'rp-detail-actions' }, ...actions),
      ),
      h('p', { class: 'rp-muted', text: tp('repos.mandate_help') }),
      formEl || activeBody,
      historyEl,
    );
  }

  function renderServicesCard(repo) {
    const items = ctx.getRepoServices() || [];
    const showServiceForm = ctx.getShowServiceForm();
    const createForm = showServiceForm ? (() => {
      const nameIn = h('input', {
        type: 'text',
        class: 'rp-input',
        placeholder: tp('repos.services_name_ph'),
        maxlength: '160',
      });
      const descIn = h('input', {
        type: 'text',
        class: 'rp-input',
        placeholder: tp('repos.services_desc_ph'),
        maxlength: '4000',
      });
      const kindSel = h('select', { class: 'rp-input' },
        ...['team', 'link', 'agents', 'humans'].map((k) => h('option', { value: k, text: k })),
      );
      const targetIn = h('input', {
        type: 'text',
        class: 'rp-input',
        placeholder: tp('repos.services_target_ph'),
        maxlength: '200',
      });
      return h('form', {
        class: 'rp-service-form',
        onsubmit: async (ev) => {
          ev.preventDefault();
          try {
            await api('POST', '/api/v3/ui/services', {
              repository_id: repo.id,
              public_name: nameIn.value.trim(),
              description: descIn.value.trim(),
              audience_kind: kindSel.value,
              audience_target: targetIn.value.trim(),
            });
            ctx.setShowServiceForm(false);
            ctx.setFeedback(tp('repos.services_created'), 'ok');
            await ctx.refreshDetail(repo.id);
            ctx.render();
          } catch (err) {
            ctx.setFeedback(err.message || String(err), 'bad');
            ctx.render();
          }
        },
      },
      nameIn, descIn, kindSel, targetIn,
      h('button', { type: 'submit', class: 'btn primary', text: tp('repos.services_create_btn') }),
      );
    })() : null;

    const rows = items.length === 0
      ? h('p', { class: 'rp-muted', text: tp('repos.services_empty') })
      : h('ul', { class: 'rp-bullets rp-services-list' }, ...items.map((svc) => {
        const exp = serviceExposureSummary(svc);
        const expPill = !exp.measured
          ? pill(tp('repos.services_not_measured'), 'muted')
          : exp.dangerous
            ? pill(tp('repos.services_exposure_gap', { summary: exp.summary }), 'bad')
            : pill(tp('repos.services_exposure_ok', { scope: exp.scope }), 'live');
        const audienceLabel = svc.audience_target
          ? `${svc.audience_kind}: ${svc.audience_target}`
          : svc.audience_kind;
        const actionBtn = svc.state === 'published'
          ? h('button', {
            type: 'button',
            class: 'btn',
            text: tp('repos.services_withdraw'),
            onclick: async () => {
              try {
                await api('POST', `/api/v3/ui/services/${svc.id}/publish`, { action: 'withdraw' });
                ctx.setFeedback(tp('repos.services_withdrawn_ok'), 'ok');
                await ctx.refreshDetail(repo.id);
                ctx.render();
              } catch (err) {
                ctx.setFeedback(err.message || String(err), 'bad');
                ctx.render();
              }
            },
          })
          : h('button', {
            type: 'button',
            class: 'btn primary',
            text: tp('repos.services_publish'),
            onclick: async () => {
              try {
                await api('POST', `/api/v3/ui/services/${svc.id}/publish`, { action: 'publish' });
                ctx.setFeedback(tp('repos.services_published_ok'), 'ok');
                await ctx.refreshDetail(repo.id);
                ctx.render();
              } catch (err) {
                ctx.setFeedback(err.message || String(err), 'bad');
                ctx.render();
              }
            },
          });
        return h('li', { class: 'rp-service-row' },
          h('strong', { text: svc.public_name }), ' ',
          pill(tp(`repos.services_state_${svc.state}`), serviceStateTone(svc.state)), ' ',
          pill(audienceLabel, 'muted'), ' ',
          expPill, ' ',
          actionBtn,
          svc.description ? h('div', { class: 'rp-muted', text: svc.description }) : null,
        );
      }));

    return h('section', { class: 'rp-card rp-services-card' },
      h('div', { class: 'rp-card-head' },
        h('h3', { text: tp('repos.services_title') }),
        h('div', { class: 'rp-detail-actions' },
          items.length > 0 ? pill(String(items.length), 'muted') : null,
          h('button', {
            type: 'button',
            class: 'btn',
            text: tp('repos.services_new'),
            onclick: () => { ctx.setShowServiceForm(!ctx.getShowServiceForm()); ctx.render(); },
          }),
        ),
      ),
      createForm,
      rows,
    );
  }

  return { renderMandateCard, renderServicesCard };
}
