// Pure unit tests for the /admin "Discipline and guardrails" card
// (admin-conduct-pure.js — no DOM, no network): strict privacy allowlist,
// 7d/30d window view model, follow-rate formatting and tones, sorting,
// agent cap, EN/FR labels + fallback, and sw.js registration.
//
// COMMAND (from the repository root):
//   node tests/front/admin-conduct.test.mjs

import assert from 'node:assert/strict';
import fs from 'node:fs';
import { fileURLToPath } from 'node:url';
import { setAppLanguage } from '../../web/js/i18n-pure.js';

const modPath = fileURLToPath(new URL('../../web/js/admin-conduct-pure.js', import.meta.url));
const swPath = fileURLToPath(new URL('../../web/pwa/sw.js', import.meta.url));
const P = await import(modPath);

let n = 0; let fails = 0;
function cas(name, fn) {
  n += 1;
  try { fn(); } catch (e) { fails += 1; console.error(`FAIL: ${name}\n  ${e.message}`); }
}

cas('sw.js registers admin-conduct-pure.js in MODULES', () => {
  const sw = fs.readFileSync(swPath, 'utf8');
  assert.ok(sw.includes("'admin-conduct-pure.js'"), 'admin-conduct-pure.js must be listed in sw.js MODULES');
});

cas('allowlist drops private or unknown fields from conduct telemetry', () => {
  const out = P.sanitizeConductTelemetry({
    server_time: '2026-12-08T16:00:00Z',
    conduct: {
      secret_banner: 'PRIVATE_BANNER',
      window_7d: {
        days: 7,
        totals: { reminded: 10, followed: 6, ignored: 4, blocked: 2, follow_rate: 0.6, secret: 'LEAK1' },
        by_rule: [
          { rule: 'too_long', reminded: 8, followed: 5, ignored: 3, blocked: 0, follow_rate: 0.625, body: 'PRIVATE_MSG' },
          { rule: 'not_received', reminded: 0, followed: 0, ignored: 0, blocked: 2, follow_rate: null, subject: 'PRIVATE_SUBJ' },
        ],
        by_agent: [
          { agent_id: 7, agent_handle: 'worker@box', reminded: 10, followed: 6, ignored: 4, blocked: 2, follow_rate: 0.6, email: 'private@example.test' },
        ],
      },
      window_30d: {
        days: 30,
        totals: { reminded: 20, followed: 15, ignored: 5, blocked: 3, follow_rate: 0.75 },
        by_rule: [],
        by_agent: [],
      },
    },
  });
  assert.ok(out, 'expected sanitized conduct object');
  const flat = JSON.stringify(out);
  for (const leaked of ['PRIVATE_BANNER', 'LEAK1', 'PRIVATE_MSG', 'PRIVATE_SUBJ', 'private@example.test']) {
    assert.ok(!flat.includes(leaked), `must not retain ${leaked}`);
  }
  assert.deepEqual(Object.keys(out.window_7d.totals).sort(),
    ['blocked', 'follow_rate', 'followed', 'ignored', 'reminded']);
  assert.deepEqual(Object.keys(out.window_7d.by_rule[0]).sort(),
    ['blocked', 'follow_rate', 'followed', 'ignored', 'reminded', 'rule']);
  assert.deepEqual(Object.keys(out.window_7d.by_agent[0]).sort(),
    ['agent_handle', 'agent_id', 'blocked', 'follow_rate', 'followed', 'ignored', 'reminded']);
  assert.equal(out.window_7d.by_rule[1].follow_rate, null);
});

cas('null or absent conduct payload returns null / unavailable card model', () => {
  assert.equal(P.sanitizeConductTelemetry(null), null);
  assert.equal(P.sanitizeConductTelemetry({ endpoints: [] }), null);
  const model = P.buildConductCardModel(null, '7d');
  assert.equal(model.available, false);
  assert.equal(model.empty, true);
  assert.equal(model.days, 7);
});

cas('buildConductCardModel computes 7d/30d views, sorting, tones, rates, and agent cap', () => {
  setAppLanguage('en');
  const sanitized = P.sanitizeConductTelemetry({
    conduct: {
      window_7d: {
        days: 7,
        totals: { reminded: 10, followed: 8, ignored: 2, blocked: 3, follow_rate: 0.8 },
        by_rule: [
          { rule: 'burst', reminded: 2, followed: 0, ignored: 2, blocked: 0, follow_rate: 0 },
          { rule: 'too_long', reminded: 8, followed: 8, ignored: 0, blocked: 0, follow_rate: 1 },
          { rule: 'not_received', reminded: 0, followed: 0, ignored: 0, blocked: 3, follow_rate: null },
        ],
        by_agent: [
          { agent_id: 1, agent_handle: 'a@box', reminded: 1, followed: 1, blocked: 0, follow_rate: 1 },
          { agent_id: 2, agent_handle: 'b@box', reminded: 5, followed: 4, blocked: 2, follow_rate: 0.8 },
          { agent_id: 3, agent_handle: 'c@box', reminded: 4, followed: 3, blocked: 1, follow_rate: 0.75 },
        ],
      },
      window_30d: {
        days: 30,
        totals: { reminded: 0, followed: 0, ignored: 0, blocked: 0, follow_rate: null },
        by_rule: [],
        by_agent: [],
      },
    },
  });

  const m7 = P.buildConductCardModel(sanitized, '7d', { maxAgents: 2 });
  assert.equal(m7.available, true);
  assert.equal(m7.empty, false);
  assert.equal(m7.days, 7);
  assert.deepEqual(m7.rules.map((r) => r.rule), ['too_long', 'not_received', 'burst']);
  assert.equal(m7.rules[0].rateText, '100 %');
  assert.equal(m7.rules[0].rateTone, 'ok');
  assert.equal(m7.rules[1].rateText, '—');
  assert.equal(m7.rules[1].blockedTone, 'warn');
  assert.equal(m7.rules[2].rateText, '0 %');
  assert.equal(m7.rules[2].rateTone, 'bad');
  assert.deepEqual(m7.agents.map((a) => a.handle), ['b@box', 'c@box']);
  assert.equal(m7.extraAgentCount, 1);

  const byKpi = Object.fromEntries(m7.kpis.map((k) => [k.key, k]));
  assert.equal(byKpi.reminded.value, '10');
  assert.equal(byKpi.followed.value, '8 (80 %)');
  assert.equal(byKpi.followed.tone, 'ok');
  assert.equal(byKpi.blocked.value, '3');
  assert.equal(byKpi.blocked.tone, 'warn');

  const m30 = P.buildConductCardModel(sanitized, '30d');
  assert.equal(m30.days, 30);
  assert.equal(m30.empty, true);
});

cas('EN and FR labels cover rules and gracefully fall back for future slugs', () => {
  setAppLanguage('en');
  assert.equal(P.conductT('cond.title'), 'Discipline and guardrails');
  assert.equal(P.conductRuleLabel('goal_stale'), 'Stale thread goal');
  assert.equal(P.conductRuleLabel('future_rule_99'), 'future_rule_99');

  setAppLanguage('fr');
  assert.equal(P.conductT('cond.title'), 'Discipline et garde-fous');
  assert.equal(P.conductRuleLabel('goal_stale'), 'But du fil ancien');
  assert.equal(P.conductRuleLabel('future_rule_99'), 'future_rule_99');
});

console.log(`${n - fails}/${n} cas`);
process.exit(fails ? 1 : 0);
