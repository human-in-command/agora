/*
 * Agora v2 — the user's interface, for-you-governance.js:
 * governance, access, and approval cards on "For You": project sheet alerts, security
 * factor changes, new sign-ins, machine enrollments, short-code notices, unapproved
 * repository approvals, pending team agent invites, guest gateway proposals, and thread
 * join requests.
 *
 * Imports `for-you-shared.js`; never imports `for-you.js` or sibling `for-you-*.js` modules.
 */

import { ago, api, appendAll, clear, errorBox, h, navigate, span, now, copyText } from './core.js';
import { displayName } from './sessions-pure.js';
import { alertText } from './logins-pure.js';
import { tn, tp } from './i18n-pure.js';
import {
  requestAuthor, ageMinute, enrollmentReminder, enrollmentText, initials,
  forYouBadgeCount, pendingInviteView, gatewayProposalView, unapprovedRepositoryView,
} from './for-you-pure.js';
import { t } from './i18n.js';
import { formatDiffValue, formatPreflightField, formatProjectAlertSummary } from './repositories-pure.js';
import {
  ptState, ptRemaining, updateForYouBadge, forYouSpaceBadge, forYouCorner,
  showForYouToast, authorHeader, authorSmall,
} from './for-you-shared.js';

export function ptProjectAlerts(list) {
  const box = h('div', { class: 'pt-compactions pt-project-alerts' },
    h('div', { class: 'section-title' },
      h('span', { text: t('pt.project_alerts_title') }),
      h('span', { class: 'sub', text: t(list.length > 1 ? 'pt.project_alert_many' : 'pt.project_alert_one', { n: list.length }) })));
  for (const a of list) {
    const stat = h('div', { class: 'pt-qstat' });
    const buttons = [];
    const resolve = async (action, btn) => {
      for (const b of buttons) b.disabled = true;
      try {
        await api('POST', `/api/v3/ui/projects/alerts/${a.id}/resolve`, { action });
        ptState.callbacks.refreshForYou('geste');
      } catch (e) {
        for (const b of buttons) b.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    const isDispute = a.kind === 'dispute_unanswered';
    const keepBtn = h('button', {
      class: 'btn primary',
      type: 'button',
      text: isDispute ? t('pt.project_alert_keep_sheet') : t('pt.project_alert_keep', { v: a.new_version }),
    });
    keepBtn.onclick = () => resolve('keep', keepBtn);
    buttons.push(keepBtn);

    let restoreBtn = null;
    if (!isDispute && a.base_version != null) {
      restoreBtn = h('button', {
        class: 'btn',
        type: 'button',
        text: t('pt.project_alert_restore', { v: a.base_version }),
      });
      restoreBtn.onclick = () => resolve('restore', restoreBtn);
      buttons.push(restoreBtn);
    }

    const openLink = h('button', {
      class: 'btn',
      type: 'button',
      text: t('pt.project_alert_open'),
      onclick: () => navigate(`/projects/${a.repository_id}`),
    });

    const diffList = Array.isArray(a.diff) && a.diff.length > 0
      ? h('ul', { class: 'pt-alert-diff' }, ...a.diff.map((d) => h('li', {},
        h('code', { text: formatPreflightField(d.field, tp) }), ': ',
        h('span', { class: 'pt-diff-before', text: formatDiffValue(d.before, t('pt.project_alert_empty')) }),
        ' → ',
        h('span', { class: 'pt-diff-after', text: formatDiffValue(d.after, t('pt.project_alert_empty')) }),
      )))
      : null;

    box.appendChild(h('div', { class: 'card pt-compact', dataset: { projectAlert: String(a.id) } },
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name', text: a.display_name || `#${a.repository_id}` }),
        forYouCorner(a, h('span', { class: 'pt-qmeta', text: a.created_at ? ago(a.created_at) : '' })),
      ),
      h('p', { class: 'pt-compact-line', text: formatProjectAlertSummary(a, tp) }),
      (!isDispute && a.reason) ? h('p', { class: 'pt-qmeta', text: a.reason }) : null,
      diffList,
      h('div', { class: 'pt-compact-actions' }, keepBtn, restoreBtn, openLink),
      stat));
  }
  return box;
}

// -- access --------------------------------------------------------------------------------

/** A passkey added or removed: time, where from, browser. */
export function factorText(a) {
  return [a.text, a.at ? ago(a.at) : '', a.origin === 'public' ? tp('pt.enrol_from_ip', { ip: a.ip }) : tp('pt.from_lan')]
    .filter(Boolean).join(' · ');
}

export function ptFactors(list) {
  const box = h('div', { class: 'pt-compactions' },
    h('div', { class: 'section-title' },
      h('span', { text: tp('pt.factors_title') }),
      h('span', { class: 'sub', text: tn('pt.n_changes', list.length) })));
  for (const a of list) {
    const stat = h('div', { class: 'pt-qstat' });
    const seen = h('button', { class: 'btn', type: 'button', text: tp('pt.thats_me') });
    seen.onclick = async () => {
      seen.disabled = true;
      try {
        await api('POST', `/api/v3/ui/auth-factors/alerts/${a.id}/seen`, {});
        ptState.callbacks.refreshForYou('geste');
      } catch (e) {
        seen.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { fid: String(a.id) } },
      h('p', { class: 'pt-compact-line', text: factorText(a) }),
      h('div', { class: 'pt-qmeta', text: tp('pt.factor_reminder') }),
      h('div', { class: 'pt-compact-actions' }, seen,
        h('a', { class: 'link', href: '/logins', text: tp('pt.my_factors') })),
      stat));
  }
  return box;
}

export function ptLogins(list) {
  const box = h('div', { class: 'pt-compactions' },
    h('div', { class: 'section-title' },
      h('span', { text: tp('pt.new_login') }),
      h('span', { class: 'sub', text: tn('pt.n_logins', list.length) })));
  for (const l of list) {
    const stat = h('div', { class: 'pt-qstat' });
    const seen = h('button', { class: 'btn', type: 'button', text: tp('pt.thats_me') });
    seen.onclick = async () => {
      seen.disabled = true;
      try {
        await api('POST', `/api/v3/ui/logins/${l.id}/seen`, {});
        ptState.callbacks.refreshForYou('geste');
      } catch (e) {
        seen.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { cid: String(l.id) } },
      h('p', { class: 'pt-compact-line', text: alertText(l) }),
      h('div', { class: 'pt-qmeta', text: [l.display_name || l.login, l.at ? ago(l.at) : ''].filter(Boolean).join(' · ') }),
      h('div', { class: 'pt-qmeta', text: tp('pt.new_login_server_tip') }),
      h('div', { class: 'pt-compact-actions' }, seen,
        h('a', { class: 'link', href: '/logins', text: tp('pt.see_log') })),
      stat));
  }
  return box;
}

/**
 * A pending enrollment request (announced machine, type, real IP, code, age); the decision
 * is taken on the approval screen, where the reminder is repeated.
 */
export function ptEnrollments(list) {
  const box = h('div', { class: 'pt-compactions' },
    h('div', { class: 'section-title' },
      h('span', { text: list.length > 1 ? tp('pt.enroll_many') : tp('pt.enroll_one') }),
      h('span', { class: 'sub', text: tn('pt.rest_requests', list.length) })));
  for (const e of list) {
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { enr: e.user_code } },
      h('p', { class: 'pt-compact-line', text: enrollmentText(e, now()) }),
      h('div', { class: 'pt-qmeta', text: enrollmentReminder() }),
      h('div', { class: 'pt-compact-actions' },
        h('a', { class: 'btn', href: '/enrollments', text: tp('pt.open_approval') }))));
  }
  return box;
}

export function ptCodeShort(command) {
  return h('div', { class: 'pt-compactions' },
    h('div', { class: 'card pt-compact' },
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name', text: tp('pt.short_code') })),
      h('p', { class: 'pt-compact-line', text: tp('pt.short_code_detail') }),
      command ? h('code', { class: 'pt-qmeta mono pt-command', text: command }) : null));
}

// -- approvals and entry requests ----------------------------------------------------------

/**
 * 1-click Approve / Ignore cards for unapproved repositories on owned machines.
 */
export function ptUnapprovedRepositories(list) {
  const firstView = unapprovedRepositoryView(list[0]);
  const wrap = h('section', { class: 'pt-pinv-list pt-repo-list', 'aria-label': firstView.eyebrow });
  for (const repo of list) {
    const v = unapprovedRepositoryView(repo);
    const stat = h('div', { class: 'pt-qstat' });
    const card = h('article', { class: 'card pt-pinv-card pt-repo-card', dataset: { repoId: v.id } });
    const btns = [];

    const decide = (state, toastMsg) => async () => {
      for (const b of btns) b.disabled = true;
      clear(stat);
      try {
        await api('POST', '/api/v3/ui/machines/choices', {
          machine_id: v.machineId,
          kind: 'repository',
          key: v.key,
          state,
        });
        card.remove();
        if (ptState.data && Array.isArray(ptState.data.unapproved_repositories)) {
          ptState.data.unapproved_repositories = ptState.data.unapproved_repositories.filter(
            (x) => `${x.machine || ''}:${x.key || x.path || ''}` !== v.id,
          );
          if (ptState.data.badge != null && ptState.data.badge > 0) ptState.data.badge -= 1;
          updateForYouBadge(forYouBadgeCount(ptState.data, ptRemaining()));
        }
        if (!wrap.querySelector('.pt-repo-card')) wrap.remove();
        showForYouToast(toastMsg);
        ptState.callbacks.refreshForYou('geste');
      } catch (e) {
        for (const b of btns) b.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };

    const approveBtn = h('button', {
      class: 'btn primary pt-pinv-btn',
      type: 'button',
      text: v.approveLabel,
      onclick: decide('confirmed', v.approvedToast),
    });
    const ignoreBtn = h('button', {
      class: 'btn pt-pinv-btn',
      type: 'button',
      text: v.ignoreLabel,
      onclick: decide('excluded', v.ignoredToast),
    });
    btns.push(approveBtn, ignoreBtn);

    const metaStrip = h('div', { class: 'pt-pinv-ctx' },
      h('code', { class: 'pt-pinv-chip mono', text: v.path }),
      ...v.tools.map((tool) => h('span', { class: 'pt-pinv-team-pill', text: tool })));

    card.append(
      h('div', { class: 'pt-pinv-head' },
        h('span', { class: 'pt-pinv-eyebrow', text: v.eyebrow }),
        forYouCorner(repo, h('span', { class: 'pt-pinv-age', text: v.requestedAt ? ago(v.requestedAt) : '' }))),
      h('h2', { class: 'pt-pinv-title', text: v.title }),
      metaStrip,
      h('div', { class: 'pt-compact-actions' }, approveBtn, ignoreBtn),
      stat);
    wrap.appendChild(card);
  }
  return wrap;
}

/**
 * 1-click owner approval cards for private agents requested inside a team thread.
 */
export function ptPendingInvites(list) {
  const wrap = h('section', { class: 'pt-pinv-list', 'aria-label': tp('pt.pending_invite_eyebrow') });
  for (const inv of list) {
    const v = pendingInviteView(inv);
    const stat = h('div', { class: 'pt-qstat' });
    const btns = [];
    const card = h('article', { class: 'card pt-pinv-card', dataset: { invId: String(inv.id) } });

    const decide = (action, body, toastKey) => async () => {
      for (const b of btns) b.disabled = true;
      clear(stat);
      try {
        await api('POST', `/api/v3/ui/pending-invites/${inv.id}/decide`, body);
        card.remove();
        if (ptState.data && Array.isArray(ptState.data.pending_agent_invites)) {
          ptState.data.pending_agent_invites = ptState.data.pending_agent_invites.filter((x) => x.id !== inv.id);
          if (ptState.data.badge != null && ptState.data.badge > 0) ptState.data.badge -= 1;
          updateForYouBadge(forYouBadgeCount(ptState.data, ptRemaining()));
        }
        if (!wrap.querySelector('.pt-pinv-card')) wrap.remove();
        showForYouToast(tp(toastKey, { agent: v.agentName }));
        ptState.callbacks.refreshForYou('geste');
      } catch (e) {
        for (const b of btns) b.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };

    const btnThread = h('button', {
      class: 'btn primary pt-pinv-btn',
      type: 'button',
      text: tp('pt.pending_invite_thread_btn'),
      onclick: decide('thread_only', { action: 'thread_only' }, 'pt.pending_invite_toast_thread'),
    });
    const btnLend = h('button', {
      class: 'btn pt-pinv-btn',
      type: 'button',
      text: tp('pt.pending_invite_lend_btn'),
      onclick: decide('lend_team', { action: 'lend_team', direction: 'both' }, 'pt.pending_invite_toast_lend'),
    });
    const btnRefuse = h('button', {
      class: 'btn danger pt-pinv-btn',
      type: 'button',
      text: tp('pt.pending_invite_refuse_btn'),
      onclick: decide('refuse', { action: 'refuse' }, 'pt.pending_invite_toast_refuse'),
    });
    btns.push(btnThread, btnLend, btnRefuse);

    const optThread = h('div', { class: 'pt-pinv-opt recommended' },
      h('div', { class: 'pt-pinv-opt-kicker', text: tp('pt.pending_invite_rec_kicker') }),
      h('div', { class: 'pt-pinv-opt-title', text: tp('pt.pending_invite_thread_title') }),
      h('p', { class: 'pt-pinv-opt-desc', text: tp('pt.pending_invite_thread_desc', { agent: v.agentName }) }),
      btnThread);
    const optLend = h('div', { class: 'pt-pinv-opt' },
      h('div', { class: 'pt-pinv-opt-kicker', text: tp('pt.pending_invite_lend_kicker') }),
      h('div', { class: 'pt-pinv-opt-title', text: tp('pt.pending_invite_lend_title') }),
      h('p', { class: 'pt-pinv-opt-desc', text: tp('pt.pending_invite_lend_desc', { agent: v.agentName }) }),
      btnLend);
    const optRefuse = h('div', { class: 'pt-pinv-opt refuse' },
      h('div', { class: 'pt-pinv-opt-kicker', text: tp('pt.pending_invite_refuse_kicker') }),
      h('div', { class: 'pt-pinv-opt-title', text: tp('pt.pending_invite_refuse_title') }),
      h('p', { class: 'pt-pinv-opt-desc', text: tp('pt.pending_invite_refuse_desc', { requester: v.requester }) }),
      btnRefuse);

    const ctxStrip = h('div', { class: 'pt-pinv-ctx' },
      h('span', { class: 'pt-pinv-chip' },
        h('span', { class: 'pt-pinv-av', 'aria-hidden': 'true', text: initials(v.agentName) }),
        h('strong', { text: v.agentName }),
        v.agentMeta ? h('span', { class: 'pt-pinv-chip-meta', text: ` · ${v.agentMeta}` }) : null),
      h('span', { class: 'pt-pinv-arrow', 'aria-hidden': 'true', text: '→' }),
      h('a', { class: 'pt-pinv-chip pt-pinv-thread-link', href: `/threads/${v.threadId}` },
        h('strong', { text: v.threadSubject || `#${v.threadId}` })),
      v.teamMeta ? h('span', { class: 'pt-pinv-team-pill', text: v.teamMeta }) : null);

    appendAll(card, [
      h('div', { class: 'pt-pinv-head' },
        h('span', { class: 'pt-pinv-eyebrow', text: tp('pt.pending_invite_eyebrow') }),
        forYouCorner(inv, h('span', { class: 'pt-pinv-age', text: inv.created_at ? ago(inv.created_at) : '' }))),
      h('h2', { class: 'pt-pinv-title', text: v.title }),
      v.reason ? h('p', { class: 'pt-pinv-reason', text: tp('pt.pending_invite_reason', { reason: v.reason, requester: v.requester }) }) : null,
      ctxStrip,
      h('div', { class: 'pt-pinv-grid' }, optThread, optLend, optRefuse),
      h('div', { class: 'pt-pinv-hints' },
        h('span', { text: tp('pt.pending_invite_hint_ext') }),
        h('span', { text: tp('pt.pending_invite_hint_bill') }),
        h('span', { text: tp('pt.pending_invite_hint_revoke') })),
      stat]);
    wrap.appendChild(card);
  }
  return wrap;
}

/**
 * Approval cards for guest gateways proposed by an agent. Approving creates the real
 * gateway and shows the link and the code once, with a copy button; refusing tells the thread.
 */
export function ptGatewayProposals(list) {
  const wrap = h('section', { class: 'pt-pinv-list pt-gwp-list', 'aria-label': tp('pt.gw_prop_eyebrow') });
  for (const p of list) {
    const v = gatewayProposalView(p);
    const stat = h('div', { class: 'pt-qstat' });
    const card = h('article', { class: 'card pt-pinv-card pt-gwp-card', dataset: { gwpId: String(p.id) } });
    const btns = [];
    const done = () => {
      if (ptState.data && Array.isArray(ptState.data.gateway_proposals)) {
        ptState.data.gateway_proposals = ptState.data.gateway_proposals.filter((x) => x.id !== p.id);
        if (ptState.data.badge != null && ptState.data.badge > 0) ptState.data.badge -= 1;
        updateForYouBadge(forYouBadgeCount(ptState.data, ptRemaining()));
      }
    };
    const call = (path, body) => api('POST', `/api/v3/ui/gateway-proposals/${p.id}/${path}`, body);

    const approve = h('button', { class: 'btn primary pt-pinv-btn', type: 'button', text: tp('pt.gw_prop_approve') });
    const refuse = h('button', { class: 'btn danger pt-pinv-btn', type: 'button', text: tp('pt.gw_prop_refuse') });
    btns.push(approve, refuse);
    const lock = (on) => { for (const b of btns) b.disabled = on; };

    approve.onclick = async () => {
      lock(true);
      clear(stat);
      try {
        const res = await call('approve', {});
        done();
        const gw = (res && res.gateway) || {};
        const text = gw.to_send || [gw.link, gw.code ? `Code: ${gw.code}` : ''].filter(Boolean).join('\n');
        let result;
        if ((v.action === 'extend' || v.action === 'revoke') && !text) {
          result = h('div', { class: 'pt-gwp-result' },
            h('div', { class: 'pt-pinv-opt-title', text: v.approvedTitle }),
            h('p', { class: 'pt-pinv-opt-desc', text: tp(v.action === 'revoke' ? 'pt.gw_prop_revoked_hint' : 'pt.gw_prop_extended_hint') }));
        } else {
          const copy = h('button', { class: 'btn pt-pinv-btn', type: 'button', text: tp('pt.gw_prop_copy') });
          copy.onclick = async () => {
            const ok = await copyText(text);
            copy.textContent = ok ? tp('pt.gw_prop_copied') : tp('pt.gw_prop_copy_denied');
          };
          result = h('div', { class: 'pt-gwp-result' },
            h('div', { class: 'pt-pinv-opt-title', text: v.approvedTitle }),
            h('p', { class: 'pt-pinv-opt-desc', text: tp('pt.gw_prop_share_hint') }),
            gw.link ? h('div', { class: 'pt-gwp-field' }, h('span', { class: 'pt-gwp-label', text: tp('pt.gw_prop_link') }), h('code', { text: gw.link })) : null,
            gw.code ? h('div', { class: 'pt-gwp-field' }, h('span', { class: 'pt-gwp-label', text: tp('pt.gw_prop_code') }), h('code', { text: gw.code })) : null,
            copy);
        }
        clear(card).appendChild(result);
        showForYouToast(tp('pt.gw_prop_toast_approved', { name: v.name }));
      } catch (e) {
        lock(false);
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    refuse.onclick = async () => {
      lock(true);
      clear(stat);
      try {
        await call('reject', {});
        done();
        card.remove();
        if (!wrap.querySelector('.pt-gwp-card')) wrap.remove();
        showForYouToast(tp('pt.gw_prop_toast_refused', { name: v.name }));
        ptState.callbacks.refreshForYou('geste');
      } catch (e) {
        lock(false);
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };

    card.append(
      h('div', { class: 'pt-pinv-head' },
        h('span', { class: 'pt-pinv-eyebrow', text: v.eyebrow }),
        forYouCorner(p, h('span', { class: 'pt-pinv-age', text: p.created_at ? ago(p.created_at) : '' }))),
      h('h2', { class: 'pt-pinv-title', text: v.title }),
      h('div', { class: 'pt-pinv-ctx' },
        h('span', { class: 'pt-pinv-chip', text: tp('pt.gw_prop_thread', { subject: v.threadSubject }) }),
        v.action !== 'revoke' ? h('span', { class: 'pt-pinv-chip', text: tp('pt.gw_prop_duration', { duration: v.duration }) }) : null,
        v.action !== 'revoke' ? h('span', { class: 'pt-pinv-chip', text: v.permissionsLabel }) : null,
        v.action !== 'revoke' ? h('span', { class: 'pt-pinv-chip', text: v.historyLabel }) : null,
        v.readUpToLabel ? h('span', { class: 'pt-pinv-chip', text: v.readUpToLabel }) : null),
      h('div', { class: 'pt-gwp-actions' }, approve, refuse),
      h('div', { class: 'pt-pinv-hints' }, h('span', { text: v.hint })),
      stat);
    wrap.appendChild(card);
  }
  return wrap;
}

export function ptEntries(list) {
  const box = h('div', { class: 'pt-compactions' },
    h('div', { class: 'section-title' },
      h('span', { text: list.length > 1 ? tp('pt.join_many') : tp('pt.join_one') }),
      h('span', { class: 'sub', text: tn('pt.rest_requests', list.length) })));
  const action = (b, stat, call) => async () => {
    b.disabled = true;
    try {
      await call();
    } catch (e) {
      b.disabled = false;
      if (e.status !== 401) clear(stat).appendChild(errorBox(e));
    }
  };
  for (const d of list) {
    const stat = h('div', { class: 'pt-qstat' });
    const name = displayName(d.session_role, d.session_code, d.repository);   // provisional name
    const agent = d.agent || d.who;
    const invite = h('button', { class: 'btn', type: 'button', text: tp('pt.join_invite') });
    invite.onclick = action(invite, stat, () => api('POST',
      `/api/v3/ui/threads/${d.thread_id}/participants`, { participant: d.ref, history: true }));
    const inpReason = h('input', {
      type: 'text',
      maxLength: 80,
      placeholder: tp('pt.join_refuse_ph'),
      style: 'flex:1;min-width:180px',
    });
    const sendRefusal = h('button', { class: 'btn', type: 'button', text: tp('pt.join_send_refuse') });
    sendRefusal.onclick = action(sendRefusal, stat, () => api('POST',
      `/api/v3/ui/join-requests/${d.id}/reject`, { reason: inpReason.value.trim() || null }));
    inpReason.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter') { ev.preventDefault(); sendRefusal.click(); }
    });
    const refusalZone = h('div', {
      class: 'pt-compact-actions',
      hidden: true,
      style: 'margin-top:8px',
    }, inpReason, sendRefusal);
    const refuse = h('button', { class: 'link', type: 'button', text: tp('pt.join_refuse_btn') });
    refuse.onclick = () => {
      refusalZone.hidden = !refusalZone.hidden;
      if (!refusalZone.hidden) inpReason.focus();
    };
    const dismiss = h('button', { class: 'link', type: 'button', text: tp('pt.join_ignore') });
    dismiss.onclick = action(dismiss, stat, () => api('POST',
      `/api/v3/ui/join-requests/${d.id}/dismiss`, {}));
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { eid: String(d.id) } },
      authorHeader(name || agent, requestAuthor(d), d.ref || ''),
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name',
          text: tp('pt.wants_join', { nom: name, agent, id: d.thread_id, sujet: d.thread_subject || '' }) }),
        forYouSpaceBadge(d)),
      authorSmall(requestAuthor(d)),
      h('p', { class: 'pt-compact-line', text: tp('pt.their_reason', { motif: d.reason }) }),
      h('div', { class: 'pt-qmeta', text: tp('time.ago', { span: span(ageMinute(d.requested_on, now()) * 60) }) }),
      h('div', { class: 'pt-qmeta', text: tp('pt.join_help') }),
      h('div', { class: 'pt-compact-actions' }, invite, refuse, dismiss,
        h('a', { class: 'link', href: `/threads/${d.thread_id}`, text: tp('pt.see_thread') })),
      refusalZone,
      stat));
  }
  return box;
}
