/*
 * Agora v2 — the user's interface, admin.js:
 * administration: the administration token (its own screen, opened from the Options menu),
 * the connection log, and what the Machines screen shows to administer a machine
 * (machines.js draws the screen): the enrollment desk of the platform admin (the codes
 * waiting for a decision), the installation of a machine (a single-use code and the lines
 * to paste), and on the card of each machine its token, its identities, "Revoke…",
 * "Remove…" and "Merge…".
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, ago, all, api, byRepo, clear, ENROLL_STATE, errorBox, h, hasRepo, ident,
  ageS, machineLabel, repoHead, span, tag, when } from './core.js';
import { stamp } from './state.js';
import { loginLine } from './logins-pure.js';
import { credentialJson, factorLine, browserMessage, creationOptions } from './passkeys-pure.js';
import { missedTick } from './core-pure.js';
import { mergeCandidates, mergeSummary, reasonCounter, refusalLabel,
  withdrawalCause, withdrawalSummary } from './machines-pure.js';
import { enrollmentReminder } from './for-you-pure.js';
import { t } from './i18n.js';
import { tn, tp } from './i18n-pure.js';

// -- enrollments
// ----------------------------------------------------------------------------

/**
 * The codes waiting for a decision and the last ones decided. `opts`: the options of
 * `api` (`{delaiMs}`, the timeout of a poll).
 */
export async function readEnrollments(opts) {
  const [pending, recent] = await Promise.all([all('/api/v3/admin/enrollments', opts),
    api('GET', '/api/v3/admin/enrollments?state=all&limit=15', undefined, opts)]);
  return { pending, recent };
}

/**
 * The enrollment desk, on the Machines screen (the platform admin alone sees it): a card
 * per code waiting for a decision, then the guide and the last decisions, folded.
 * `reload`: what rereads the screen after a decision.
 */
export function enrollDesk({ pending, recent }, reload) {
  const decided = recent.items.filter((e) => e.state !== 'pending');
  const box = h('section', { class: 'machines-enroll', 'aria-label': tp('menu.enroll') });
  if (pending.items.length) {
    box.appendChild(h('div', { class: 'section-title' },
      h('span', { text: `${tp('menu.enroll')} · ${tp('admin.pending_codes')}` }),
      h('span', { class: 'sub', text: stamp() })));
    pending.items.forEach((e) => box.appendChild(enrollCard(e, reload)));
  }
  const guide = enrollGuide();
  if (decided.length) {
    const last = h('div', { class: 'card' });
    decided.forEach((e) => last.appendChild(h('div', { class: 'decision' },
      h('div', { class: 'row' },
        h('span', { class: 'mono', text: e.user_code }),
        machineLabel(e.machine),
        tag(ENROLL_STATE[e.state] || e.state, e.state === 'rejected' ? 'warn' : '')),
      h('div', { class: 'meta', text: [e.decided_by, e.decided_at ? when(e.decided_at) : when(e.requested_at),
        e.requested_ip, e.decision_note].filter(Boolean).join(' · ') }))));
    guide.append(h('div', { class: 'section-title' }, h('span', { text: t('admin.decided_recent') })), last);
  }
  box.appendChild(guide);
  return box;
}

/**
 * Enrolling a new machine (Go client). Installation goes through the "Install this machine"
 * button of the Machines screen; what arrives here are the short codes of a machine that
 * runs `agora installer` without a code, or `agora enroler`. Nothing opens any access
 * until the user has approved the code.
 */
function enrollGuide() {
  return h('details', { class: 'card enr-guide', dataset: { key: 'enroll-guide' } },
    h('summary', { text: t('admin.enroll_guide') }),
    h('ol', { class: 'enr-steps' },
      h('li', null, tp('admin.guide_easy')),
      h('li', null, tp('admin.guide_without_pre'),
        h('code', { class: 'mono', text: tp('admin.enroll_cmd') }),
        tp('admin.guide_without_mid', { codes: t('admin.pending_codes') }),
        tp('admin.guide_without_post')),
      h('li', null, tp('admin.guide_check')),
      h('li', null, tp('admin.guide_open'))));
}

/**
 * The card of one pending enrollment code: its machine name (editable), "Approve", "Deny"
 * with a required reason, and "Replace the token" when the machine is already active. Also
 * unfolded in place from the "To decide" banner of the Machines screen (GH #3).
 */
export function enrollCard(e, reload) {
  const msg = h('div', { role: 'status' });
  const name = h('input', { id: `m-${e.user_code}`, type: 'text', value: e.machine, autocomplete: 'off',
    autocapitalize: 'none', spellcheck: 'false', maxlength: '63' });
  const reason = h('input', { id: `r-${e.user_code}`, type: 'text', autocomplete: 'off', maxlength: '300',
    placeholder: tp('admin.why_required') });
  const denyBox = h('div', { class: 'confirm', hidden: true, dataset: { key: `enroll-deny|${e.user_code}`, keepHidden: '' } },
    h('div', { class: 'field' }, h('label', { for: `r-${e.user_code}`, text: tp('admin.deny_reason') }), reason),
    h('div', { class: 'actions' },
      h('button', { class: 'btn danger', type: 'button', text: tp('admin.confirm_deny'), onclick: deny }),
      h('button', { class: 'btn', type: 'button', text: tp('common.cancel'),
        onclick: () => { denyBox.hidden = true; clear(msg); } })));
  const replaceBox = h('div', { class: 'confirm', hidden: true });
  const buttons = [];

  function lockButtons(v) { buttons.forEach((b) => { b.disabled = v; }); }

  async function approve(replace) {
    lockButtons(true);
    clear(msg);
    try {
      const r = await api('POST', `/api/v3/admin/enrollments/${encodeURIComponent(e.user_code)}/approve`,
        { machine: name.value.trim(), replace: !!replace });
      replaceBox.hidden = true;
      msg.appendChild(h('div', { class: 'ok-line',
        text: tp('admin.approved_msg', { machine: r.machine, note: r.replace ? tp('admin.approved_replace_note') : '' }) }));
      setTimeout(reload, 2500);
    } catch (err) {
      lockButtons(false);
      if (err.status === 401) return;
      if (err.body.error === 'machine_active') {
        clear(replaceBox).append(
          h('div', { class: 'error-line', text: err.body.why }),
          h('div', { class: 'faint', text: tp('admin.replace_tip') }),
          h('div', { class: 'actions' },
            h('button', { class: 'btn primary', type: 'button', text: tp('admin.replace_token'), onclick: () => approve(true) }),
            h('button', { class: 'btn', type: 'button', text: tp('common.cancel'), onclick: () => { replaceBox.hidden = true; } })));
        replaceBox.hidden = false;
      } else {
        msg.appendChild(errorBox(err));
      }
    }
  }

  async function deny() {
    if (!reason.value.trim()) { reason.focus(); return; }
    lockButtons(true);
    clear(msg);
    try {
      await api('POST', `/api/v3/admin/enrollments/${encodeURIComponent(e.user_code)}/deny`,
        { reason: reason.value.trim() });
      denyBox.hidden = true;
      msg.appendChild(h('div', { class: 'ok-line', text: tp('admin.denied') }));
      setTimeout(reload, 1500);
    } catch (err) {
      lockButtons(false);
      if (err.status !== 401) msg.appendChild(errorBox(err));
    }
  }

  // The machine already has an active token (the machine chose "Replace machine X"):
  // approval is a replacement, presented as such, in one action. Typing another name goes
  // back to "Approve" (and to the `machine_active` refusal if that name is taken too).
  const remplace = () => !!e.machine_active && name.value.trim() === e.machine;
  const approveBtn = h('button', { class: 'btn primary', type: 'button', text: tp('admin.approve'),
    onclick: () => approve(remplace()) });
  const remplaceNote = h('div', { class: 'error-line', hidden: true,
    text: tp('admin.has_active_token', { machine: e.machine, depuis: e.machine_active ? tp('admin.since', { quand: when(e.machine_active) }) : '' }) });
  const updateApprove = () => {
    approveBtn.textContent = remplace() ? tp('admin.replace_machine', { machine: e.machine }) : tp('admin.approve');
    approveBtn.classList.toggle('danger', remplace());
    remplaceNote.hidden = !remplace();
  };
  name.addEventListener('input', updateApprove);
  updateApprove();
  const denyBtn = h('button', { class: 'btn danger', type: 'button', text: tp('admin.deny'),
    onclick: () => { denyBox.hidden = false; replaceBox.hidden = true; reason.focus(); } });
  buttons.push(approveBtn, denyBtn);

  return h('div', { class: 'card enr-card' },
    h('div', { class: 'row' }, h('span', { class: 'code-big', text: e.user_code }),
      e.kind !== 'machine' ? tag(e.kind) : null,
      e.replace ? tag(tp('admin.replacement'), 'warn') : null),
    h('dl', { class: 'kv enroll-kv' },
      h('dt', { text: tp('admin.dt_machine') }), h('dd', { class: 'mono', text: e.machine }),
      // The account that will own the machine (only that account approves it).
      h('dt', { text: tp('admin.dt_account') }), h('dd', { class: 'mono', text: e.account || tp('admin.old_client') }),
      h('dt', { text: tp('admin.dt_address') }), h('dd', { class: 'mono', text: e.requested_ip || '—' }),
      h('dt', { text: tp('admin.dt_requested') }), h('dd', { text: `${when(e.requested_at)} (${ago(e.requested_at)})` }),
      h('dt', { text: tp('admin.dt_expires') }), h('dd', { text: tp('machines.due_in', { duree: span(e.expires_in_s) }) }),
      h('dt', { text: tp('admin.dt_polls') }), h('dd', { text: String(e.polls_count) })),
    h('p', { class: 'faint hint', text: `${enrollmentReminder()} ${tp('admin.check_address')}` }),
    h('div', { class: 'field' }, h('label', { for: `m-${e.user_code}`, text: tp('admin.machine_name') }), name),
    remplaceNote,
    h('div', { class: 'actions' }, approveBtn, denyBtn),
    replaceBox, denyBox, msg);
}

// -- installing a machine ------------------------------------------------------------------

/*
 * The button only prepares the command: a web page installs nothing. `POST
 * /api/v3/ui/installations` creates a single-use code (10 min) and returns the two lines to
 * paste; the code is passed as an argument of the script, never in the URL. The state lives
 * at module level: the view refresh (20 s) redraws the screen without losing the code or the
 * countdown.
 */
let inst = null;        // { data, fin }: the response and the deadline (local clock)
let instTimer = null;
let instBusy = false;
let instExpired = false; // a code existed and ran out: said once, beside the button

function restS() { return inst ? Math.max(0, Math.round((inst.fin - Date.now()) / 1000)) : 0; }

function mmss(s) { return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`; }

function instTick() {
  const s = restS();
  const el = $('#inst-reste');
  if (el) el.textContent = s ? tp('admin.valid_for', { duree: mmss(s) }) : tp('admin.expired');
  if (!s) {
    clearInterval(instTimer); instTimer = null;
    inst = null;
    instExpired = true;
    // The panel of the expired code leaves the screen; a new one is asked from the button.
    const panel = $('#inst-card');
    if (panel) panel.remove();
  }
}

/** Asks a single-use code to the server (and starts its countdown); throws if it refuses. */
async function createCode() {
  if (instBusy) return;
  instBusy = true;
  try {
    const data = await api('POST', '/api/v3/ui/installations', {});
    inst = { data, fin: Date.now() + data.expires_in * 1000 };
    instExpired = false;
    clearInterval(instTimer);
    instTimer = setInterval(instTick, 1000);
  } finally {
    instBusy = false;
  }
}

function closeCode() { inst = null; clearInterval(instTimer); instTimer = null; }

/**
 * Copying a line: clipboard if the context is secure, else selection + execCommand (http on
 * the LAN), and failing that the selection alone.
 */
async function copy(pre, status) {
  const text = pre.textContent;
  try {
    await navigator.clipboard.writeText(text);
    status.textContent = tp('admin.copied');
    return;
  } catch (e) { /* not a secure context: fallback below */ }
  const r = document.createRange(); r.selectNodeContents(pre);
  const sel = window.getSelection(); sel.removeAllRanges(); sel.addRange(r);
  let ok = false;
  try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
  status.textContent = ok ? tp('admin.copied') : tp('admin.selected_copy_manually');
}

function commandLine(title, text) {
  const pre = h('pre', { class: 'inst-cmd', text: text });
  const status = h('span', { class: 'faint inst-copie', role: 'status' });
  return h('div', { class: 'inst-line' },
    h('div', { class: 'inst-os', text: title }),
    pre,
    h('div', { class: 'actions' },
      h('button', { class: 'btn small', type: 'button', text: tp('common.copy'),
        onclick: () => copy(pre, status) }),
      status));
}

/**
 * The button "Install this machine", at the top of the Machines screen, and what it has
 * to say: the refusal of the server, or that the previous code ran out. `reload`: what
 * rereads the screen once the code arrived (its panel shows it).
 */
export function installControl(reload) {
  const note = h('div', { class: 'inv-msg', role: 'status' });
  if (instExpired && !inst) note.appendChild(h('div', { class: 'faint', text: tp('admin.code_expired_new') }));
  const b = h('button', { class: 'btn primary', type: 'button', text: tp('admin.install_this') });
  b.addEventListener('click', async () => {
    b.disabled = true;
    clear(note);
    try { await createCode(); } catch (err) { if (err.status !== 401) note.appendChild(errorBox(err)); }
    await reload();
  });
  return h('div', { class: 'machines-install' }, b, note);
}

/**
 * The single-use code and the two lines to paste, once asked; null before, and once it
 * ran out or was closed. `reload`: what rereads the screen after a new code, or the closing.
 */
export function installPanel(reload) {
  if (!inst || !restS()) return null;
  const d = inst.data;
  const again = async (button) => {
    button.disabled = true;
    try { await createCode(); } catch (err) { if (err.status !== 401) note.appendChild(errorBox(err)); }
    await reload();
  };
  const note = h('div', { class: 'inst-msg' });
  return h('div', { class: 'card inst-card', id: 'inst-card' },
    h('div', { class: 'inst-title' },
      h('span', { class: 'inst-name', text: tp('admin.install_this') }),
      h('span', { class: 'inst-rest', id: 'inst-reste', text: tp('admin.valid_for', { duree: mmss(restS()) }) })),
    h('div', { class: 'row inst-code' },
      h('span', { class: 'code-big', text: d.code }),
      d.machine ? tag(tp('admin.reinstalls', { machine: d.machine }), 'warn') : null),
    h('p', { class: 'faint hint', text: tp('admin.paste_hint') }),
    commandLine('Linux, macOS', d.commands.unix),
    commandLine('Windows (PowerShell)', d.commands.windows),
    h('div', { class: 'actions inst-actions' },
      h('button', { class: 'btn small', type: 'button', text: tp('admin.new_code'), onclick: (ev) => again(ev.currentTarget) }),
      h('button', { class: 'btn small', type: 'button', text: tp('common.close'),
        onclick: () => { closeCode(); reload(); } })),
    h('div', { class: 'faint inst-note', text: tp('admin.new_code_note') }),
    note);
}

// -- administering each machine
// -------------------------------------------------------------------------------
//
// Drawn on the card of its machine, on the Machines screen (machines.js): the state of
// its token, its identities, and the actions with their confirmation.

// The success line of a removal or a merge survives the reread (polling reads the view
// again): the card is already gone, the text stays long enough to be read.
let announcement = null;

/** The success line of the last removal or merge, for 12 s; null before and after. */
export function freshAnnouncement() {
  if (!announcement) return null;
  if (Date.now() > announcement.jusqua) { announcement = null; return null; }
  return announcement.texte;
}

/**
 * All the pages of `GET /api/v3/admin/machines`: `actives` (the machines of the user and
 * their token), `withRetired` (the same, with the removed ones, which carry `retired_at`),
 * and `operator` (the administration token, read on the first page: `all()` does not keep
 * it).
 */
export async function readAdminMachines(opts) {
  const [actives, withRetired] = await Promise.all([pageMachines(false, opts), pageMachines(true, opts)]);
  return { actives: actives.items, withRetired: withRetired.items, operator: actives.operator ?? null };
}

async function pageMachines(retired, opts) {
  const items = [];
  let operator;
  let cursor = null;
  for (let i = 0; i < 10; i++) {
    const page = await api('GET', `/api/v3/admin/machines?kind=machine&retired=${retired ? 'true' : 'false'}&limit=200`
      + (cursor ? `&after=${encodeURIComponent(cursor)}` : ''), undefined, opts);
    if (i === 0) operator = page.operator ?? null;
    items.push(...(page.items || []));
    if (!page.has_more || !page.next_cursor) return { items, operator };
    cursor = page.next_cursor;
  }
  return { items, operator };
}

/** How a token was issued, in words; an unknown value is shown as served. */
function tokenOrigin(v) {
  return v === 'enrollment' || v === 'bootstrap' ? tp(`admin.via_${v}`) : v;
}

/** The administration token, at the top: not a machine, no "Retirer". */
function operatorCard(op) {
  const tok = op.active_token;
  return h('div', { class: 'card mop', dataset: { operateur: '1' } },
    h('div', { class: 'machine-head' },
      h('span', { class: 'mop-k', text: tp('admin.admin_token') }),
      h('span', { class: 'count', text: tok ? tp('admin.token_active') : tp('admin.no_active_token') })),
    h('p', { class: 'mop-what', text: tp('admin.not_a_machine') }),
    h('div', { class: 'mop-file' },
      h('span', { class: 'mop-tag', text: tp('admin.file') }),
      h('code', { text: op.token_file || '' })),
    op.lan_only ? h('div', { class: 'mop-lan', text: tp('admin.lan_only') }) : null,
    h('p', { class: 'mop-allows', text: op.allows || '' }),
    tok ? h('div', { class: 'agent-meta mop-token' },
      tp('admin.token_meta', { quand: when(tok.issued_at), via: tokenOrigin(tok.issued_via), ago: ago(tok.last_used_at),
        usages: tn('admin.n_uses', tok.uses_count), ip: tok.last_ip || '—' }))
      : h('div', { class: 'agent-meta', text: tp('admin.no_active_token') }));
}

/**
 * The screen of the administration token (Options menu): what it allows, its file, when it
 * was issued and last used. `opts`: the options of `api` (`{delaiMs}`), carried by the
 * 20 s tick only.
 */
export async function loadAdminToken(opts) {
  const el = $('#view-jeton');
  let page;
  try {
    page = await pageMachines(false, opts);
  } catch (e) {
    if (missedTick(e)) return; // a missed tick: the view stays, the next one starts again
    if (e.status !== 401) clear(el).appendChild(errorBox(e));
    return;
  }
  const operator = page.operator;
  clear(el).appendChild(h('div', { class: 'machines-page' },
    h('div', { class: 'machines-title' },
      h('div', null, h('h1', { text: tp('menu.jeton') })),
      h('span', { class: 'machines-update', text: stamp() })),
    operator ? operatorCard(operator) : h('div', { class: 'empty', text: tp('admin.no_active_token') })));
}

function mergeControl(m, activeMachines, reload) {
  const candidates = mergeCandidates(m, activeMachines);
  if (!candidates.length) return { button: null, form: null };
  const msg = h('div', { role: 'status' });
  const selId = `mg-to-${m.id}`;
  const sel = h('select', { id: selId },
    candidates.map((t) => h('option', { value: t.id, text: t.name })));
  const reasonId = `mg-rs-${m.id}`;
  const reason = h('input', { id: reasonId, type: 'text', autocomplete: 'off', maxlength: '300',
    placeholder: tp('admin.merge_reason_placeholder') });
  const confirmBtn = h('button', { class: 'btn danger', type: 'button', text: tp('admin.merge_confirm'),
    onclick: submitMerge });
  const form = h('div', { class: 'confirm mmerge', hidden: true, id: `mgf-${m.id}`,
    dataset: { key: `merge|${m.id}`, keepHidden: '' } },
    h('p', { text: tp('admin.merge_hint') }),
    h('div', { class: 'field' },
      h('label', { for: selId, text: tp('admin.merge_into_label') }),
      sel),
    h('div', { class: 'field' },
      h('label', { for: reasonId, text: tp('admin.reason') }),
      reason),
    h('div', { class: 'actions' }, confirmBtn,
      h('button', { class: 'btn', type: 'button', text: tp('common.cancel'), onclick: () => {
        form.hidden = true;
        openBtn.setAttribute('aria-expanded', 'false');
        reason.value = '';
        clear(msg);
      } })),
    msg);
  const openBtn = h('button', { class: 'btn mmerge-btn', type: 'button', text: tp('admin.merge_dots'),
    'aria-expanded': 'false', 'aria-controls': form.id,
    onclick: () => {
      form.hidden = false;
      openBtn.setAttribute('aria-expanded', 'true');
      sel.focus();
    } });

  async function submitMerge() {
    const target = candidates.find((t) => String(t.id) === sel.value);
    if (!target) return;
    confirmBtn.disabled = true;
    clear(msg);
    try {
      const r = await api('POST', `/api/v3/admin/machines/${m.id}/merge`,
        { into_id: target.id, reason: reason.value.trim() });
      announcement = {
        texte: mergeSummary(r.source || m.name, r.target || target.name, r),
        jusqua: Date.now() + 12000,
      };
      await reload();
    } catch (err) {
      confirmBtn.disabled = false;
      if (err.status !== 401) msg.appendChild(errorBox(err));
    }
  }
  return { button: openBtn, form };
}

/**
 * The removed machines, folded at the foot of the Machines screen: when each one was
 * removed, and "Merge…" for the ones that are another machine (`activeMachines`).
 */
export function removedBlock(items, activeMachines, reload) {
  if (!items.length) return null;
  const body = h('div', { class: 'mretirees-corps' });
  items.forEach((m) => {
    const mc = mergeControl(m, activeMachines, reload);
    body.appendChild(h('div', { class: 'mwithdrawn' },
      machineLabel(m.name),
      m.kind && m.kind !== 'machine' ? tag(m.kind) : null,
      m.merged_into ? tag(tp('admin.merged_into', { target: m.merged_into }), 'faint') : null,
      h('span', { class: 'when', text: tp('admin.retired_on', { quand: when(m.retired_at) }) }),
      mc.button,
      mc.form));
  });
  return h('details', { class: 'mwithdrawn-list', dataset: { key: 'removed-list' } },
    h('summary', { text: tp('admin.retired_n', { n: items.length }) }),
    body);
}

function refusalBox(err) {
  const body = (err && err.body) || {};
  const lib = refusalLabel(body.error);
  const why = body.why && body.why !== lib ? body.why : null;
  return h('div', { class: 'error-line', role: 'alert' },
    lib,
    why ? h('div', { class: 'faint', text: why }) : null,
    body.what_to_do ? h('div', { class: 'faint', text: body.what_to_do }) : null);
}

/**
 * The identities a machine declares (its agents, per project): the active ones (an open
 * session listening, or seen within the hour) shown, the others folded; null without any.
 */
function identityBlock(m) {
  if (!m.identities.length) return null;
  const groups = byRepo(m.identities);
  const isActive = (i) => i.sessions_listening > 0 || ((ageS(i.last_seen_at) ?? 1e9) < 3600);
  const vivid = groups.filter((g) => g.agents.some(isActive));
  const quiet = groups.filter((g) => !g.agents.some(isActive));
  const blockRepo = (g) => h('div', { class: 'repo-group' },
    repoHead(g.repo, tn('admin.n_tools', g.agents.length)),
    g.agents.map((i) => h('div', { class: 'agent-row' },
      ident({ ...i, machine: m.name, handle: `${i.name}@${m.name}` }, { omit: ['repo', 'machine'],
        meta: i.sessions_listening
          ? h('span', { class: 'fact ecoute', text: tn('admin.n_listening', i.sessions_listening) })
          : h('span', { class: 'fact', text: i.sessions_open ? tn('admin.n_not_receiving', i.sessions_open) : tp('machines.no_session_short') }) }),
      h('span', { class: 'agent-meta right', text: tp('admin.sign_of_life', { ago: ago(i.last_seen_at) }) }))));
  return h('details', { class: 'mquiet mc-identites', dataset: { key: `identities|${m.id}` } },
    h('summary', { text: `${tp('admin.identities')} — ${tn('admin.n_repos', groups.length)} · ${tn('admin.n_agents', m.identities.length)}` }),
    vivid.length ? h('div', { class: 'idents' }, vivid.map(blockRepo)) : null,
    quiet.length ? h('details', { class: 'mquiet', dataset: { key: `identities-idle|${m.id}` } },
      h('summary', { text: `${tn('admin.n_idle_repos', quiet.length)} — ${quiet.map((g) => hasRepo(g.repo) ? g.repo : tp('machines.no_depot')).join(', ')}` }),
      h('div', { class: 'idents' }, quiet.map(blockRepo))) : null);
}

/**
 * The administration of a machine, at the foot of its card on the Machines screen: the
 * state of its token and a summary of its identities, the actions "Merge…" and "Remove…",
 * and the fold "Token and revocation" (the detail of the token, "Revoke…"). `m`: a machine
 * of `GET /api/v3/admin/machines`; `activeMachines`: the machines it can be merged into;
 * `reload`: what rereads the screen after an action.
 */
export function machineAdmin(m, activeMachines = [], reload) {
  const tok = m.active_token;
  const msg = h('div', { role: 'status' });
  const reason = h('input', { id: `rv-${m.id}`, type: 'text', autocomplete: 'off', maxlength: '300',
    placeholder: tp('admin.why_required') });
  const confirmBtn = h('button', { class: 'btn danger', type: 'button', text: tp('admin.revoke_machine', { machine: m.name }), onclick: revoke });
  const box = h('div', { class: 'confirm', hidden: true, dataset: { key: `revoke|${m.id}`, keepHidden: '' } },
    m.is_operator ? h('div', { class: 'error-line',
      text: tp('admin.operator_warning') }) : null,
    h('div', { class: 'faint', text: tp('admin.revoke_hint', { installer: tp('admin.install_this') }) }),
    h('div', { class: 'field' }, h('label', { for: `rv-${m.id}`, text: tp('admin.reason') }), reason),
    h('div', { class: 'actions' }, confirmBtn,
      h('button', { class: 'btn', type: 'button', text: tp('common.cancel'), onclick: () => { box.hidden = true; clear(msg); } })));

  async function revoke() {
    if (!reason.value.trim()) { reason.focus(); return; }
    confirmBtn.disabled = true;
    clear(msg);
    try {
      const r = await api('POST', `/api/v3/admin/machines/${m.id}/revoke`,
        { reason: reason.value.trim() });
      box.hidden = true;
      msg.appendChild(h('div', { class: 'ok-line',
        text: tp('admin.revoked_msg', { quand: when(r.revoked_at), fin: tn('machines.retire_sessions', r.sessions_ended) }) }));
      setTimeout(reload, 2500);
    } catch (err) {
      confirmBtn.disabled = false;
      if (err.status !== 401) msg.appendChild(errorBox(err));
    }
  }

  // "Remove…" stays on the card, apart from the fold of the token. The operator does not have
  // this action (separate screen, and a guard here in case an is_operator row still arrived).
  const causeId = `rt-${m.id}`;
  const withdrawalMsg = h('div', { role: 'status' });
  const cause = h('input', { id: causeId, type: 'text', autocomplete: 'off', maxlength: '300',
    'aria-describedby': `rtc-${m.id}`, placeholder: tp('admin.why_required') });
  const counter = h('span', { class: 'mcounter', id: `rtc-${m.id}`, text: reasonCounter('') });
  const withdrawBtn = h('button', { class: 'btn danger', type: 'button', text: tp('admin.retire'), disabled: true, onclick: withdraw });
  const withdrawalForm = h('div', { class: 'confirm mwithdrawal', hidden: true,
    dataset: { key: `withdraw|${m.id}`, keepHidden: '' } },
    h('p', { text: tp('admin.retire_hint') }),
    h('div', { class: 'field' },
      h('label', { for: causeId, text: tp('admin.reason') }),
      cause,
      counter),
    h('div', { class: 'actions' }, withdrawBtn,
      h('button', { class: 'btn', type: 'button', text: tp('common.cancel'), onclick: () => {
        withdrawalForm.hidden = true;
        openWithdrawal.setAttribute('aria-expanded', 'false');
        cause.value = '';
        updateCounter();
        clear(withdrawalMsg);
      } })),
    withdrawalMsg);
  function updateCounter() {
    const v = withdrawalCause(cause.value);
    counter.textContent = reasonCounter(cause.value);
    counter.classList.toggle('full', v.longueur >= 300);
    withdrawBtn.disabled = !v.ok;
  }
  cause.addEventListener('input', updateCounter);
  const openWithdrawal = h('button', { class: 'btn danger mwithdrawal-btn', type: 'button', text: tp('admin.retire_dots'),
    'aria-expanded': 'false', 'aria-controls': `rtf-${m.id}`,
    onclick: () => {
      withdrawalForm.hidden = false;
      openWithdrawal.setAttribute('aria-expanded', 'true');
      cause.focus();
    } });
  withdrawalForm.id = `rtf-${m.id}`;

  async function withdraw() {
    const v = withdrawalCause(cause.value);
    if (!v.ok) { cause.focus(); return; }
    withdrawBtn.disabled = true;
    clear(withdrawalMsg);
    try {
      const r = await api('POST', `/api/v3/admin/machines/${m.id}/withdraw`,
        { reason: v.texte });
      announcement = { texte: withdrawalSummary(r.machine || m.name, r.sessions_ended), jusqua: Date.now() + 12000 };
      await reload();
    } catch (err) {
      updateCounter();
      if (err.status !== 401) withdrawalMsg.appendChild(refusalBox(err));
    }
  }

  // The actions belong to the owner of the machine.
  const manageable = !m.is_operator && m.mine !== false;
  const mc = m.is_operator ? { button: null, form: null } : mergeControl(m, activeMachines, reload);
  const groups = byRepo(m.identities);
  const nSess = m.identities.reduce((n, i) => n + (i.sessions_listening || 0), 0);

  return h('div', { class: 'mc-admin' },
    h('div', { class: 'mc-admin-bar' },
      h('div', { class: 'mc-admin-state' },
        tag(tok ? tp('admin.token_active') : tp('admin.no_token'), tok ? 'op' : 'faint'),
        m.identities.length
          ? [h('span', null, h('b', { text: String(groups.length) }), tn('admin.n_repos_suffix', groups.length)),
            h('span', null, h('b', { text: String(m.identities.length) }), tn('admin.n_agents_suffix', m.identities.length)),
            h('span', { class: nSess ? 'on' : '' }, h('b', { text: String(nSess) }), tn('admin.listening_suffix', nSess))]
          : null,
        tok ? h('span', { class: 'faint', text: tp('admin.sign_of_life', { ago: ago(tok.last_used_at) }) }) : null),
      h('div', { class: 'mc-admin-actions' }, mc.button,
        manageable ? openWithdrawal : null)),
    mc.form,
    manageable ? withdrawalForm : null,
    tok ? h('details', { class: 'mtoken', dataset: { key: `token|${m.id}` } },
      h('summary', { text: tp('admin.token_and_revoke') }),
      h('div', { class: 'agent-meta' },
        tp('admin.token_detail', { quand: when(tok.issued_at), via: tokenOrigin(tok.issued_via),
          renouvele: tok.rotated_at ? tp('admin.rotated_on', { quand: when(tok.rotated_at) }) : '',
          ago: ago(tok.last_used_at), usages: tn('admin.n_uses', tok.uses_count) })),
      m.mine === false ? null : h('div', { class: 'actions' }, h('button', { class: 'btn small danger', type: 'button', text: tp('admin.revoke_dots'),
        onclick: () => { box.hidden = false; reason.focus(); } })),
      box)
      : h('div', { class: 'agent-meta', text: tp('admin.no_active_token_hint') }),
    m.identities.length ? identityBlock(m)
      : h('div', { class: 'agent-meta', text: tp('admin.no_identity') }),
    msg);
}

// -- connection log
// -------------------------------------------------------------------------

/**
 * Connections to the interface, most recent first: time, successful or not, account, real
 * IP, origin (local network or Internet), browser. The platform admin reads everything;
 * another user, their own lines.
 */
/**
 * `opts`: the options of `api` (`{delaiMs}`, the timeout of a poll), carried by the 20 s
 * tick only.
 */
export async function loadLogins(opts) {
  const view = $('#view-connexions');
  // "Mes moyens de connexion" above the log. The 20 s tick only rereads the log: a form in
  // progress (name, code) stays.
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
    if (missedTick(e)) return; // a missed tick: the view stays, the next one starts again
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

// -- my sign-in methods
// ---------------------------------------------------------------------

/**
 * The code and the passkeys of the signed-in user: list, name, add and remove a passkey.
 * Adding and removing ask for the code again (the owner's decision), once, for that action.
 */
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
      const publicKey = typeof PKC.parseCreationOptionsFromJSON === 'function'
        ? PKC.parseCreationOptionsFromJSON(o.options) : creationOptions(o.options);
      const cred = await navigator.credentials.create({ publicKey });
      const json = typeof cred.toJSON === 'function' ? cred.toJSON() : credentialJson(cred);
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
