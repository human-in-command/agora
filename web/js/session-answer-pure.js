// @ts-check
/*
 * Odea v2 — session-answer-pure.js:
 * the one sentence a session shows when it will not answer for now (#895). The server
 * decided the state and the reason — one rule, server/internal/domain — and this puts
 * the reason in words with the moment the readings carry: the end of the pause that
 * stops the subscription.
 *
 * Pure logic, no DOM: unit tests in tests/front/session-answer.test.mjs.
 */

import { tp } from './i18n-pure.js';
import { formatDateTime, formatHourMinute, parisDayKey } from './formats-pure.js';

/**
 * A moment an answer carries, at a glance: the hour the same Paris day, the day and the
 * hour otherwise. null when absent or unreadable — never a guessed time.
 * @param {unknown} iso
 * @param {number} nowMs
 * @returns {string|null}
 */
export function answerMoment(iso, nowMs) {
  const ms = typeof iso === 'string' ? Date.parse(iso) : NaN;
  if (!Number.isFinite(ms)) return null;
  const at = new Date(ms);
  return parisDayKey(at) === parisDayKey(new Date(nowMs)) ? formatHourMinute(at) : formatDateTime(at);
}

/**
 * The state a session shows in its row when it will not answer for now ("Subscription
 * suspended", not "Available"); null when it will answer or the server gave no reason.
 * @param {{reason?: string}|null|undefined} answer
 * @returns {string|null}
 */
export function sessionAnswerState(answer) {
  if (!answer || typeof answer !== 'object') return null;
  switch (String(answer.reason || '')) {
    case 'subscription_suspended':
      return tp('ss.answer_suspended');
    case 'subscription_paused':
      return tp('ss.answer_paused');
    default:
      return null;
  }
}

/**
 * Why a session will not answer for now, in one sentence; null when it will answer or when
 * the server gave no reason (unknown is never "will not answer").
 * @param {{reason?: string, until?: string|null}|null|undefined} answer
 * @param {number} [nowMs]
 * @returns {string|null}
 */
export function sessionAnswerLine(answer, nowMs = Date.now()) {
  if (!answer || typeof answer !== 'object') return null;
  switch (String(answer.reason || '')) {
    case 'subscription_suspended':
      return tp('core.why_suspended');
    case 'subscription_paused': {
      const until = answerMoment(answer.until, nowMs);
      return until ? tp('core.why_paused', { quand: until }) : tp('core.why_paused_open');
    }
    default:
      return null;
  }
}
