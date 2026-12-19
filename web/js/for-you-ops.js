/*
 * Odea v2 — the user's interface, for-you-ops.js:
 * operational session/tool cards on "For You" and Sessions: silent-session follow-up panel
 * (`sessionsSilent`), compaction requests, pending tool permissions, tool disconnections
 * with interactive reconnect flow, pending review decks, abandoned handoffs, and context
 * threshold alerts.
 *
 * Imports `for-you-shared.js`; never imports `for-you.js` or sibling `for-you-*.js` modules.
 */

import { $, $$, sessionAddress, ago, api, appendAll, clear, errorBox, fmtHM, h, navigate,
  humanAgent, doSessionName, statePill, span } from './core.js';
import { PROGRESS_CHECK } from './shortcuts-pure.js';
import { gauge } from './participants.js';
import { ALERT_THRESHOLD } from './sessions-pure.js';
import { tn, tp } from './i18n-pure.js';
import { handoffDate, abandonLine, handoffTitle, handoffMetaLine } from './handoff-pure.js';
import { reconnectState, reconnectPaintKey } from './for-you-pure.js';
import { isRequest, minutesLeft, threadInstruction } from './permission-pure.js';
import { requestActions } from './thread-permission.js';
import { t } from './i18n.js';
import { ptState, forYouSpaceBadge, forYouCorner, measuredSessionName } from './for-you-shared.js';

// -- follow up on silent sessions ----------------------------------------------------------

/**
 * The button and its panel live in the Sessions screen (sessions.js); the sending logic
 * stays here, with `ptPost`.
 */
export function sessionsSilent() {
  const button = h('button', { class: 'btn small pt-silent-b', type: 'button',
    text: tp('pt.silent_btn'),
    title: tp('pt.silent_btn_tip') });
  const panel = h('div', { class: 'card pt-silent confirm', hidden: true, role: 'region',
    'aria-label': tp('pt.silent_aria') });
  const close = () => { panel.hidden = true; clear(panel); button.disabled = false; };
  const threadLine = (f) => {
    const state = h('span', { class: 'pt-mu-state' });
    const el = h('li', { class: 'pt-mu-thread', dataset: { tid: String(f.thread_id) } },
      h('div', { class: 'pt-mu-head' },
        h('a', { class: 'pt-mu-subject', href: `/threads/${f.thread_id}`,
          text: f.subject || tp('pt.thread_num', { id: f.thread_id }) }),
        state),
      h('div', { class: 'pt-mu-sess' }, f.sessions.map((x) => h('span', { class: 'pt-mu-s',
        title: x.address },
        tp('pt.silent_since', { nom: doSessionName(x), span: span(x.silent_min * 60) }),
        x.in_turn ? statePill('occupee') : null))));
    el.etat = state;
    return el;
  };
  async function send(threads, go, summary) {
    ptState.sends.add('muettes');
    go.disabled = true;
    let ok = 0;
    for (const f of threads) {
      const li = $(`.pt-mu-thread[data-tid="${f.thread_id}"]`, panel);
      const st = h('div');
      const forWhom = f.sessions.length === 1 ? f.sessions[0].address : null;
      li.etat.textContent = tp('pt.silent_sending');
      if (await ptState.callbacks.ptPost(f.thread_id, PROGRESS_CHECK, st, null, forWhom)) {
        ok += 1;
        li.etat.textContent = tp('pt.silent_asked');
        li.classList.add('ok');
      } else {
        li.etat.textContent = tp('pt.silent_failed');
        li.classList.add('err');
        li.appendChild(st);
      }
    }
    ptState.sends.delete('muettes');
    clear(summary).appendChild(h('div', { class: ok === threads.length ? 'ok-line' : 'error-line',
      text: ok === threads.length
        ? tp('pt.silent_sent_all', { fils: tn('pt.rest_threads', ok) })
        : tp('pt.silent_sent_partial', { ok, total: threads.length }) }));
    $$('.pt-mu-act .btn:not(.primary)', panel).forEach((b) => b.remove());
    go.replaceWith(h('button', { class: 'btn', type: 'button', text: tp('common.close'),
      onclick: close }));
  }
  async function open() {
    button.disabled = true;
    panel.hidden = false;
    clear(panel).appendChild(h('div', { class: 'faint', text: tp('pt.silent_searching') }));
    let r;
    try {
      r = await api('GET', '/api/v3/ui/silent-sessions');
    } catch (e) {
      clear(panel);
      if (e.status !== 401) panel.appendChild(errorBox(e));
      panel.appendChild(h('div', { class: 'actions' },
        h('button', { class: 'btn', type: 'button', text: tp('common.close'), onclick: close })));
      return;
    }
    clear(panel);
    const filtered = r || {};
    const threads = filtered.threads || [];
    if (!threads.length) {
      panel.appendChild(h('p', { class: 'pt-mu-title',
        text: tp('pt.silent_none', { min: filtered.threshold_min }) }));
      panel.appendChild(h('div', { class: 'actions' },
        h('button', { class: 'btn', type: 'button', text: tp('common.close'), onclick: close })));
      return;
    }
    const summary = h('div', { role: 'status' });
    const go = h('button', { class: 'btn primary', type: 'button',
      text: tp('pt.silent_go', { send: t('pt.send'), prompt: t('threads.status_prompt'), msgs: tn('pt.n_messages', threads.length) }) });
    go.addEventListener('click', () => send(threads, go, summary));
    panel.appendChild(h('p', { class: 'pt-mu-title',
      text: tp('pt.silent_found', { sessions: tn('pt.n_silent_sessions', filtered.sessions), min: filtered.threshold_min, fils: tn('pt.rest_threads', threads.length) }) }));
    panel.appendChild(h('ul', { class: 'pt-mu-list' }, threads.map(threadLine)));
    panel.appendChild(h('div', { class: 'faint pt-mu-note',
      text: tp('pt.silent_note') }));
    panel.appendChild(h('div', { class: 'actions pt-mu-act' },
      h('button', { class: 'btn', type: 'button', text: tp('common.cancel'), onclick: close }), go));
    panel.appendChild(summary);
    go.focus();
  }
  button.addEventListener('click', open);
  return { bouton: button, panneau: panel };
}

// -- compaction ----------------------------------------------------------------------------

export function ptCompactions(list) {
  const box = h('div', { class: 'pt-compactions' },
    h('div', { class: 'section-title' }, h('span', { text: tp('pt.compact_title') }),
      h('span', { class: 'sub', text: tn('pt.n_sessions', list.length) })));
  for (const a of list) {
    const stat = h('div', { class: 'pt-qstat' });
    const close = (state) => async (ev) => {
      const b = ev.currentTarget;
      b.disabled = true;
      try {
        await api('POST', `/api/v3/ui/actions/${a.id}/close`, { state });
      } catch (e) {
        b.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { aid: String(a.id) } },
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name', text: measuredSessionName(a), title: sessionAddress(a) }),
        forYouCorner(a, a.metrics && a.metrics.context_used != null ? gauge(a.metrics) : null)),
      h('p', { class: 'pt-compact-line', text: a.human_line || tp('pt.compact_hint') }),
      h('div', { class: 'pt-qmeta', text: tp('pt.requested_by', { qui: humanAgent(a.requester), ago: ago(a.requested_on) })
        + (a.why ? ` · ${a.why}` : '') }),
      h('div', { class: 'pt-compact-actions' },
        h('button', { class: 'btn', type: 'button', text: tp('pt.compact_done'), onclick: close('done') }),
        h('button', { class: 'link', type: 'button', text: tp('pt.compact_cancel'), onclick: close('cancelled') })),
      stat));
  }
  return box;
}

// -- pending permissions -------------------------------------------------------------------

const ptPermExpanded = new Set();   // ids of the requests whose input is unfolded
const ptPermDone = new Map();       // id -> accepted decision (the card says "transmitted" until it leaves)

function ptRequestPermission(p) {
  // The actions are those of the thread banner (thread-permission.js).
  const remainder = minutesLeft(p, Date.now());
  const desc = p.description && p.description !== p.command ? p.description : '';
  const instruction = p.instruction || threadInstruction(p);
  const ageText = tp('perm.waiting_since', { ago: ago(p.since) })
    + (remainder === null ? '' : tp('perm.timeout_terminal', { min: remainder }));
  const el = h('div', { class: 'card pt-compact pt-permission', dataset: { aid: String(p.id) } });
  const g = requestActions(p, ptPermExpanded, ptPermDone, {
    shownDesc: desc,
    onToggle: (open) => el.classList.toggle('is-expanded', open),
  });
  if (g.details.open) el.classList.add('is-expanded');
  appendAll(el, [
    h('div', { class: 'pt-permission-head' },
      h('span', { class: 'pt-permission-who' },
        h('span', { class: 'pt-compact-name', text: doSessionName(p), title: sessionAddress(p) }),
        p.tool ? h('span', { class: 'pt-permission-tool', text: p.tool }) : null),
      forYouCorner(p, h('span', { class: 'pt-permission-age', text: ageText }))),
    desc ? h('p', { class: 'pt-permission-desc', text: desc }) : null,
    p.command ? h('pre', { class: 'pt-permission-cmd pt-permission-preview', text: p.command }) : null,
    g.details,
    g.gestes,
    g.avis,
    instruction ? h('p', { class: 'pt-compact-line faint', text: instruction }) : null,
    g.stat]);
  return el;
}

export function ptPermissions(list) {
  const box = h('div', { class: 'pt-compactions pt-permissions' },
    h('div', { class: 'section-title' }, h('span', { text: tp('pt.perm_title') }),
      h('span', { class: 'sub', text: tn('pt.n_sessions', list.length) })));
  for (const p of list) {
    if (isRequest(p)) {
      box.appendChild(ptRequestPermission(p));
      continue;
    }
    const stat = h('div', { class: 'pt-qstat' });
    const seen = async (ev) => {
      const b = ev.currentTarget;
      b.disabled = true;
      try {
        await api('POST', `/api/v3/ui/actions/${p.id}/close`, { state: 'cancelled' });
      } catch (e) {
        b.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    const request = p.description || p.tool;
    box.appendChild(h('div', { class: 'card pt-compact pt-permission', dataset: { aid: String(p.id) } },
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name', text: doSessionName(p), title: sessionAddress(p) }),
        forYouSpaceBadge(p)),
      h('p', { class: 'pt-compact-line', text: p.tool && p.description
        ? tp('perm.waits_tool', { outil: p.tool }) : tp('perm.waits_plain') }),
      request ? h('pre', { class: 'pt-permission-cmd', text: request }) : null,
      h('p', { class: 'pt-compact-line', text: p.instruction || '' }),
      h('div', { class: 'pt-qmeta', text: tp('perm.waiting_since', { ago: ago(p.since) }) }),
      h('div', { class: 'pt-compact-actions' },
        h('button', { class: 'link', type: 'button', text: tp('pt.seen'), onclick: seen })),
      stat));
  }
  return box;
}

// -- tool disconnected on a machine --------------------------------------------------------

const ptReco = new Map(); // card -> { d, flux, code, minuteur, enVol, erreur }

function stateReco(d) {
  let s = ptReco.get(d.id);
  if (!s) {
    s = { d, flux: d.reconnect || null, code: '', minuteur: null, enVol: false, erreur: null };
    ptReco.set(d.id, s);
  }
  s.d = d;
  if (d.reconnect && (!s.flux || s.flux.id === d.reconnect.id)) s.flux = d.reconnect;
  return s;
}

function paintReco(s) {
  const z = /** @type {HTMLElement|null} */ (document.querySelector(`.pt-deconnexion[data-aid="${s.d.id}"] .pt-reco`));
  if (!z) return;
  const key = reconnectPaintKey(s.flux, s.enVol, s.erreur);
  if (z.dataset.paint === key) return;
  z.dataset.paint = key;
  clear(z).appendChild(contentReco(s));
}

function followReco(s) {
  const e = reconnectState(s.flux, s.d.machine);
  if (!e.suivre) {
    clearInterval(s.minuteur);
    s.minuteur = null;
    return;
  }
  if (s.minuteur) return;
  s.minuteur = setInterval(async () => {
    if (!document.querySelector(`.pt-deconnexion[data-aid="${s.d.id}"]`)) {
      // The card is gone (connection back, other page): stop.
      clearInterval(s.minuteur);
      s.minuteur = null;
      return;
    }
    try {
      s.flux = await api('GET', `/api/v3/ui/reconnects/${encodeURIComponent(s.flux.id)}`);
      s.erreur = null;
    } catch (err) {
      if (err.status === 404) s.flux = null;
      else s.erreur = err;
    }
    followReco(s);
    paintReco(s);
  }, 2000);
}

async function actionReco(s, run) {
  if (s.enVol) return;
  s.enVol = true;
  s.erreur = null;
  paintReco(s);
  try {
    s.flux = await run();
  } catch (err) {
    s.erreur = err;
  }
  s.enVol = false;
  followReco(s);
  paintReco(s);
}

function contentReco(s) {
  const e = reconnectState(s.flux, s.d.machine);
  const z = h('div', { class: 'pt-reco-corps' });
  if (e.vue === 'bouton') {
    if (e.ligne) z.appendChild(h('p', { class: 'pt-compact-line' + (e.erreur ? ' pt-reco-echec' : ''),
      text: e.ligne }));
    z.appendChild(h('div', { class: 'pt-compact-actions' },
      h('button', { class: 'btn primary', type: 'button', text: e.bouton, disabled: s.enVol,
        onclick: () => actionReco(s, () => api('POST', '/api/v3/ui/reconnects', { card: s.d.id })) })));
  } else if (e.vue === 'lien') {
    z.appendChild(h('p', { class: 'pt-compact-line' },
      e.code ? '1. ' : '', tp('pt.reco_open_intro'),
      h('a', { href: s.flux.url, target: '_blank', rel: 'noopener noreferrer', class: 'pt-reco-link',
        text: tp('pt.reco_open_link') })));
    if (s.flux.user_code) {
      z.appendChild(h('p', { class: 'pt-compact-line' }, tp('pt.reco_type_code'),
        h('code', { text: s.flux.user_code })));
    }
    if (e.code) {
      const field = h('input', { type: 'text', class: 'pt-reco-code', autocomplete: 'off',
        spellcheck: 'false', autocapitalize: 'off', 'aria-label': tp('pt.reco_code_aria'),
        placeholder: tp('pt.reco_code_ph'), maxlength: '600' });
      field.value = s.code;
      const send = () => {
        const code = field.value;
        s.code = '';
        field.value = '';
        if (!code.trim()) return;
        actionReco(s, () => api('POST', `/api/v3/ui/reconnects/${encodeURIComponent(s.flux.id)}/code`,
          { code }));
      };
      field.addEventListener('input', () => { s.code = field.value; });
      field.addEventListener('keydown', (ev) => { if (ev.key === 'Enter') send(); });
      z.appendChild(h('div', { class: 'pt-compact-actions pt-reco-saisie' },
        h('span', { text: tp('pt.reco_step2') }), field,
        h('button', { class: 'btn primary', type: 'button', text: s.enVol ? tp('pt.reco_sending') : tp('pt.reco_submit'), disabled: s.enVol,
          onclick: send })));
    } else if (e.ligne) {
      z.appendChild(h('p', { class: 'pt-compact-line', text: e.ligne }));
    }
  } else {
    z.appendChild(h('p', { class: 'pt-compact-line' + (e.vue === 'fait' ? ' pt-reco-ok' : ''),
      text: e.ligne }));
  }
  if (e.annuler) {
    z.appendChild(h('div', { class: 'pt-compact-actions' },
      h('button', { class: 'link', type: 'button', text: tp('common.cancel'), disabled: s.enVol,
        onclick: () => actionReco(s, () => api('POST',
          `/api/v3/ui/reconnects/${encodeURIComponent(s.flux.id)}/cancel`, {})) })));
  }
  if (s.flux && s.flux.expires_on && e.vue === 'lien') {
    z.appendChild(h('div', { class: 'pt-qmeta', text: tp('pt.reco_link_until', { heure: fmtHM.format(new Date(s.flux.expires_on)) }) }));
  }
  if (s.erreur && s.erreur.status !== 401) z.appendChild(errorBox(s.erreur));
  return z;
}

export function ptDisconnections(list) {
  const box = h('div', { class: 'pt-compactions pt-deconnexions' },
    h('div', { class: 'section-title' }, h('span', { text: tp('pt.deco_title') }),
      h('span', { class: 'sub', text: tn('pt.n_machines', list.length) })));
  for (const d of list) {
    const s = d.reconnectable ? stateReco(d) : null;
    box.appendChild(h('div', { class: 'card pt-compact pt-deconnexion', dataset: { aid: String(d.id) } },
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name', text: tp('pt.tool_on_machine', { outil: d.tool_name, machine: d.machine }) })),
      h('p', { class: 'pt-compact-line', text: tp('pt.deco_one', { outil: d.tool_name, machine: d.machine }) }),
      s ? h('div', { class: 'pt-reco', dataset: { paint: reconnectPaintKey(s.flux, s.enVol, s.erreur) } },
        contentReco(s))
        : h('p', { class: 'pt-compact-line', text: d.instruction || '' }),
      h('div', { class: 'pt-qmeta', text: [d.since ? tp('pt.disconnected_ago', { ago: ago(d.since) }) : '', d.reason || '']
        .filter(Boolean).join(' · ') })));
    if (s) followReco(s);
  }
  return box;
}

// -- decks, abandoned handoffs and context alerts ------------------------------------------

/**
 * A review deck with blocks awaiting their decision. The decision is made block by block in
 * the document: the card leads there.
 */
export function ptAssemblages(list) {
  const box = h('div', { class: 'pt-compactions pt-assemblages' },
    h('div', { class: 'section-title' }, h('span', { text: t('pt.decks_title') }),
      h('span', { class: 'sub', text: t(list.length > 1 ? 'pt.deck_many' : 'pt.deck_one', { n: list.length }) })));
  for (const d of list) {
    const open = h('button', { class: 'btn primary', type: 'button', text: t('pt.deck_btn'),
      onclick: () => navigate(`/threads/${d.thread_id}/doc/t${d.id}`) });
    const remainder = t(d.to_review === 1 ? 'pt.deck_blocks_one' : 'pt.deck_blocks_many', { n: d.to_review });
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { doc: String(d.id) } },
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-qmeta', text: [t('pt.deck_label'), d.author ? t('pt.deck_by', { auteur: d.author }) : null]
          .filter(Boolean).join(' · ') }),
        forYouCorner(d, d.activity_at ? h('span', { class: 'pt-qmeta', text: ago(d.activity_at) }) : null)),
      h('p', { class: 'pt-compact-line' }, h('b', { text: d.title || `Deck #${d.id}` })),
      d.excerpt ? h('p', { class: 'pt-compact-line', text: d.excerpt }) : null,
      h('div', { class: 'pt-qmeta', text: [d.blocks ? `${remainder} / ${d.blocks}` : remainder,
        d.thread_subject || `#${d.thread_id}`]
        .filter(Boolean).join(' · ') }),
      h('div', { class: 'pt-compact-actions' }, open)));
  }
  return box;
}

export function ptHandoff(list) {
  const box = h('div', { class: 'pt-compactions' },
    h('div', { class: 'section-title' }, h('span', { text: handoffTitle(list) }),
      h('span', { class: 'sub', text: tn('pt.n_sessions', list.length) })));
  for (const r of list) {
    const stat = h('div', { class: 'pt-qstat' });
    const seen = h('button', { class: 'btn', type: 'button', text: tp('pt.seen') });
    seen.onclick = async () => {
      seen.disabled = true;
      try {
        await api('POST', `/api/v3/ui/handoffs/${r.id}/seen`, {});
        ptState.callbacks.refreshForYou('geste');
      } catch (e) {
        seen.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    const badge = forYouSpaceBadge(r);
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { relais: String(r.id) } },
      badge ? h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name', text: abandonLine(r) }), badge)
        : h('p', { class: 'pt-compact-line', text: abandonLine(r) }),
      h('div', { class: 'pt-qmeta', text: handoffMetaLine(r, humanAgent(r.requester || ''), ago(handoffDate(r))) }),
      h('div', { class: 'pt-compact-actions' }, seen,
        h('a', { class: 'link', href: '/sessions', text: tp('pt.see_sessions') })),
      stat));
  }
  return box;
}

/**
 * Decision: one line per session beyond the threshold, with the link to Sessions, where the
 * Context column lives. "Ask to compact" has left the interface (handoff replaces it, "Hand
 * off…" in the session's ⋯ menu).
 */
export function ptAlertsContext(list) {
  const box = h('div', { class: 'pt-alerts', role: 'status' });
  for (const x of list) {
    box.appendChild(h('div', { class: 'pt-alert-ctx', dataset: { sid: String(x.session_id) } },
      h('span', { class: 'pt-alert-txt' },
        h('b', { text: measuredSessionName(x), title: sessionAddress(x) }),
        tp('pt.ctx_over_inline', { seuil: ALERT_THRESHOLD })),
      gauge(x.metrics),
      h('a', { class: 'link', href: '/sessions', text: tp('pt.sessions_link') })));
  }
  return box;
}
