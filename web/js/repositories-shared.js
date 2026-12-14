/*
 * Agora v2 — repositories-shared.js:
 * shared visual primitives (badges, pills, date formatting, host chips, mandate and
 * who-handles match pills) used across the Projects screen modules.
 *
 * Native ES module, no build tool; imported by repositories.js and its sub-modules.
 */

import { h, when } from './core.js';
import { tp } from './i18n-pure.js';
import { activeMandate } from './repositories-pure.js';

export function badgeLabel(kind) {
  return tp(`repos.badge_${kind}`);
}

export function pill(text, tone = 'muted') {
  return h('span', { class: `rp-pill rp-tone-${tone}`, text });
}

export function formatDateShort(iso) {
  if (!iso) return '—';
  return when(iso) || iso.slice(0, 10);
}

export function renderHostChip(machine, online, path = '') {
  const stateLabel = online ? tp('repos.machine_online') : tp('repos.machine_offline');
  const text = online ? machine : tp('repos.machine_offline_badge', { machine });
  const titleParts = [`${machine} — ${stateLabel}`];
  if (path) titleParts.push(path);
  return h('span', {
    class: `rp-host-chip ${online ? 'rp-host-online' : 'rp-host-offline'}`,
    title: titleParts.join('\n'),
  },
    h('span', { class: 'rp-dot', 'aria-hidden': 'true' }),
    text,
  );
}

export function renderMandatePill(repo) {
  const m = activeMandate(repo);
  if (!m) return null;
  return h('span', {
    class: 'rp-pill rp-tone-accent',
    title: m.scope,
    text: tp('repos.mandate_badge'),
  });
}

export function renderMatchPill(match) {
  if (!match) return null;
  if (match.kind === 'handles') return pill(tp('repos.match_handles'), 'live');
  if (match.kind === 'referred') {
    const by = (match.referred_by || []).join(', ');
    return pill(by ? tp('repos.match_referred', { by }) : tp('repos.match_referred_short'), 'accent');
  }
  if (match.kind === 'out_of_scope') return pill(tp('repos.match_out_of_scope'), 'muted');
  return null;
}
