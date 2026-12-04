// The presence of a gateway guest, in words, in place of the details of a session (no
// tokens: it declares none). Without DOM.

import { tp } from './i18n-pure.js';

// The Network view serves the guest presence under English keys and values; a thread view
// serves it as the server stores it. Both read the same way.
const NETWORK_STATE = { listening: 'ecoute', active: 'actif', seen: 'vu', silent: 'muet', never: 'jamais' };

function presenceOf(i) {
  const p = (i && i.presence) || {};
  if (!p.state) return p;
  return { etat: NETWORK_STATE[p.state] || p.state, depuis_s: p.since_s, rythme_s: p.pace_s, lu_jusqu: p.read_up_to };
}

const duration = (s) => {
  const m = Math.round((Number(s) || 0) / 60);
  if (m < 1) return tp('presence.moins_min');
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  return m % 60 ? `${h} h ${String(m % 60).padStart(2, '0')}` : `${h} h`;
};

/** {etat, texte}: "listening · polls every ~50 s · has read up to msg N". */
export function presenceLine(i) {
  const p = presenceOf(i);
  if (i && i.state === 'a_activer') return { etat: 'jamais', texte: tp('presence.code_unused') };
  const chunkList = [];
  if (p.etat === 'ecoute') chunkList.push(tp('presence.ecoute'));
  else if (p.etat === 'actif') chunkList.push(tp('presence.actif'));
  else if (p.etat === 'vu') chunkList.push(tp('presence.vu', { duree: duration(p.depuis_s) }));
  else if (p.etat === 'muet') chunkList.push(tp('presence.muet', { duree: duration(p.depuis_s) }));
  else chunkList.push(tp('presence.jamais'));
  // Two calls close together do not make a rhythm: at least 5 s.
  if (p.rythme_s != null && p.rythme_s >= 5 && p.etat !== 'jamais') {
    chunkList.push(p.rythme_s < 90 ? tp('presence.rythme', { n: Math.max(1, Math.round(p.rythme_s)) })
      : tp('presence.intervalle', { duree: duration(p.rythme_s) }));
  }
  if (p.lu_jusqu) chunkList.push(tp('presence.lu', { n: p.lu_jusqu }));
  return { etat: p.etat || 'jamais', texte: chunkList.join(' · ') };
}

/**
 * Fingerprint of the effective rendering of a thread's guests (`nom`, gateway `etat`,
 * `p.etat` pill and `p.texte` text). Changes as soon as the guest goes from `muet` to
 * `actif`/`ecoute`, their `lu_jusqu` cursor advances or the displayed minute turns, but
 * stays stable between two 5 s ticks when nothing visible changed.
 */
export function guestsSig(guests) {
  const l = Array.isArray(guests) ? guests : [];
  if (!l.length) return '';
  return JSON.stringify(l.map((i) => {
    const p = presenceLine(i);
    return [i && i.name, i && i.state, p.etat, p.texte];
  }));
}
