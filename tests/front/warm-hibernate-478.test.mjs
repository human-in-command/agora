// Pure unit tests: warm hibernation operator settings & distinct Hibernated session state (#478).
//
// COMMAND (from the repository root):
//   node --test tests/front/warm-hibernate-478.test.mjs

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const web = (rel) => fileURLToPath(new URL(`../../web/${rel}`, import.meta.url));
const WH = await import(web('js/warm-hibernate-pure.js'));
const S = await import(web('js/sessions-pure.js'));
const H = await import(web('js/handoff-pure.js'));
const I = await import(web('js/i18n-pure.js'));

test('WARM_HIBERNATE_BOUNDS matches server domain bounds and defaults', () => {
  assert.deepEqual(WH.WARM_HIBERNATE_BOUNDS.idleMinutes, { min: 10, max: 240, default: 45 });
  assert.deepEqual(WH.WARM_HIBERNATE_BOUNDS.contextMin, { min: 10000, max: 500000, default: 50000 });
  assert.deepEqual(WH.WARM_HIBERNATE_BOUNDS.fallbackRequests, { min: 1, max: 10000, default: 15 });
  assert.deepEqual(WH.WARM_HIBERNATE_BOUNDS.fallbackTokens, { min: 1000, max: 100000000, default: 150000 });
});

test('warmHibernateState normalizes defaults and populated server settings', () => {
  const def = WH.warmHibernateState(null);
  assert.equal(def.enabled, false);
  assert.equal(def.idleMinutes, 45);
  assert.equal(def.contextMin, 50000);
  assert.equal(def.fallbackRequests, null);
  assert.equal(def.fallbackTokens, null);
  assert.equal(def.effectiveFallbackRequests, 15);
  assert.equal(def.effectiveFallbackTokens, 150000);

  const custom = WH.warmHibernateState({
    warm_hibernate_enabled: true,
    warm_hibernate_idle_minutes: 30,
    warm_hibernate_context_min: 75000,
    warm_hibernate_fallback_requests: 20,
    warm_hibernate_fallback_tokens: 200000,
  });
  assert.equal(custom.enabled, true);
  assert.equal(custom.idleMinutes, 30);
  assert.equal(custom.contextMin, 75000);
  assert.equal(custom.fallbackRequests, 20);
  assert.equal(custom.fallbackTokens, 200000);
  assert.equal(custom.effectiveFallbackRequests, 20);
  assert.equal(custom.effectiveFallbackTokens, 200000);
});

test('validateWarmHibernateForm enforces exact server bounds and optional fallbacks', () => {
  const prev = I.currentAppLanguage();
  try {
    I.setAppLanguage('en');

    // Exact min bounds pass, blank fallbacks omitted
    const minOk = WH.validateWarmHibernateForm({
      idleMinutes: '10',
      contextMin: '10000',
      fallbackRequests: '',
      fallbackTokens: '',
    });
    assert.equal(minOk.ok, true);
    assert.deepEqual(minOk.payload, {
      warm_hibernate_idle_minutes: 10,
      warm_hibernate_context_min: 10000,
    });

    // Exact max bounds pass with fallbacks
    const maxOk = WH.validateWarmHibernateForm({
      idleMinutes: '240',
      contextMin: '500000',
      fallbackRequests: '10000',
      fallbackTokens: '100000000',
    });
    assert.equal(maxOk.ok, true);
    assert.deepEqual(maxOk.payload, {
      warm_hibernate_idle_minutes: 240,
      warm_hibernate_context_min: 500000,
      warm_hibernate_fallback_requests: 10000,
      warm_hibernate_fallback_tokens: 100000000,
    });

    // Out-of-range idle delay
    const idleLow = WH.validateWarmHibernateForm({ idleMinutes: '9', contextMin: '50000' });
    assert.equal(idleLow.ok, false);
    assert.equal(idleLow.field, 'idleMinutes');
    assert.match(idleLow.error, /10.*240/);

    const idleHigh = WH.validateWarmHibernateForm({ idleMinutes: '241', contextMin: '50000' });
    assert.equal(idleHigh.ok, false);
    assert.equal(idleHigh.field, 'idleMinutes');

    // Out-of-range context floor
    const ctxLow = WH.validateWarmHibernateForm({ idleMinutes: '45', contextMin: '9999' });
    assert.equal(ctxLow.ok, false);
    assert.equal(ctxLow.field, 'contextMin');

    const ctxHigh = WH.validateWarmHibernateForm({ idleMinutes: '45', contextMin: '500001' });
    assert.equal(ctxHigh.ok, false);
    assert.equal(ctxHigh.field, 'contextMin');

    // Out-of-range fallback floors
    const reqLow = WH.validateWarmHibernateForm({ idleMinutes: '45', contextMin: '50000', fallbackRequests: '0' });
    assert.equal(reqLow.ok, false);
    assert.equal(reqLow.field, 'fallbackRequests');

    const reqHigh = WH.validateWarmHibernateForm({ idleMinutes: '45', contextMin: '50000', fallbackRequests: '10001' });
    assert.equal(reqHigh.ok, false);
    assert.equal(reqHigh.field, 'fallbackRequests');

    const tokLow = WH.validateWarmHibernateForm({ idleMinutes: '45', contextMin: '50000', fallbackTokens: '999' });
    assert.equal(tokLow.ok, false);
    assert.equal(tokLow.field, 'fallbackTokens');

    const tokHigh = WH.validateWarmHibernateForm({ idleMinutes: '45', contextMin: '50000', fallbackTokens: '100000001' });
    assert.equal(tokHigh.ok, false);
    assert.equal(tokHigh.field, 'fallbackTokens');

    // Non-integer rejected
    const badFloat = WH.validateWarmHibernateForm({ idleMinutes: '45.5', contextMin: '50000' });
    assert.equal(badFloat.ok, false);
    assert.equal(badFloat.field, 'idleMinutes');
  } finally {
    I.setAppLanguage(prev);
  }
});

test('warmHibernatePayloadDiff emits only modified fields or null when unchanged', () => {
  const current = {
    warm_hibernate_enabled: true,
    warm_hibernate_idle_minutes: 45,
    warm_hibernate_context_min: 50000,
    warm_hibernate_fallback_requests: null,
    warm_hibernate_fallback_tokens: null,
  };
  assert.equal(
    WH.warmHibernatePayloadDiff(current, {
      warm_hibernate_idle_minutes: 45,
      warm_hibernate_context_min: 50000,
    }),
    null,
  );
  assert.deepEqual(
    WH.warmHibernatePayloadDiff(current, {
      warm_hibernate_idle_minutes: 50,
      warm_hibernate_context_min: 50000,
      warm_hibernate_fallback_requests: 25,
    }),
    {
      warm_hibernate_idle_minutes: 50,
      warm_hibernate_fallback_requests: 25,
    },
  );
});

test('strict ground truth: hibernated sessions are never classified as open or active', () => {
  const active = { id: 1, state: 'listening', ended_at: null, metrics: { percent: 40 } };
  const hibEnded = { id: 2, state: 'ended', ended_at: '2026-12-13T12:00:00Z', handoff: { id: 9, state: 'hibernated', trigger: 'hibernate', has_note: true } };
  const hibNoEnd = { id: 3, state: 'listening', ended_at: null, hibernated: true };
  const ended = { id: 4, state: 'ended', ended_at: '2026-12-13T11:00:00Z' };

  assert.equal(WH.isHibernatedSession(active), false);
  assert.equal(WH.isHibernatedSession(hibEnded), true);
  assert.equal(WH.isHibernatedSession(hibNoEnd), true);
  assert.equal(WH.isHibernatedSession(ended), false);

  const tabs = WH.splitSessionTabs([active, hibEnded, hibNoEnd, ended]);
  assert.deepEqual(tabs.open.map((s) => s.id), [1]);
  assert.deepEqual(tabs.hibernated.map((s) => s.id), [2, 3]);
  assert.deepEqual(tabs.ended.map((s) => s.id), [4]);

  // sessions-pure never counts or arranges hibernated sessions as active
  assert.equal(S.lineState(hibEnded), 'injoignable');
  assert.equal(S.lineState(hibNoEnd), 'injoignable');
  const summary = S.openSummary([active, hibEnded, hibNoEnd, ended]);
  assert.equal(summary.ouvertes, 1);
  assert.equal(summary.ecoute, 1);

  const arranged = S.arrangeSessions([active, hibEnded, hibNoEnd, ended], Date.now());
  assert.equal(arranged.travail.length + arranged.veille.length + arranged.nettoyer.length, 1);
});

test('hibernatedBadge and handoffTag localize cleanly in FR and EN', () => {
  const prev = I.currentAppLanguage();
  const hib = { id: 2, handoff: { id: 9, state: 'hibernated', trigger: 'hibernate', has_note: true } };
  try {
    I.setAppLanguage('fr');
    const bFr = WH.hibernatedBadge(hib);
    assert.ok(bFr);
    assert.equal(bFr.text, 'Hibernée');
    assert.match(bFr.tip, /réveille/i);
    assert.match(bFr.tip, /note de passation/i);
    assert.match(bFr.wakeNote, /message/i);
    const vFr = WH.hibernatedContextView();
    assert.equal(vFr.part, 0);
    assert.match(vFr.texte, /note de passation/i);
    assert.equal(H.handoffTag(hib.handoff).texte, 'Hibernée');

    I.setAppLanguage('en');
    const bEn = WH.hibernatedBadge(hib);
    assert.ok(bEn);
    assert.equal(bEn.text, 'Hibernated');
    assert.match(bEn.tip, /wakes/i);
    assert.match(bEn.tip, /handoff note/i);
    assert.match(bEn.wakeNote, /message/i);
    assert.match(WH.hibernatedContextView().texte, /handoff note/i);
    assert.equal(H.handoffTag(hib.handoff).texte, 'Hibernated');
    assert.notEqual(bEn.text, bFr.text);
    assert.notEqual(bEn.tip, bFr.tip);
  } finally {
    I.setAppLanguage(prev);
  }
});

test('service worker, UI controllers, and CSS tokens wire warm hibernation cleanly', () => {
  const sw = readFileSync(web('pwa/sw.js'), 'utf8');
  assert.match(sw, /'warm-hibernate-pure\.js'/);

  const ah = readFileSync(web('js/auto-handoff.js'), 'utf8');
  assert.match(ah, /warm_hibernate_enabled/);
  assert.match(ah, /warm_hibernate_idle_minutes/);
  assert.match(ah, /warm_hibernate_context_min/);
  assert.match(ah, /warm_hibernate_fallback_requests/);
  assert.match(ah, /warm_hibernate_fallback_tokens/);

  const sess = [readFileSync(web('js/sessions.js'), 'utf8'), readFileSync(web('js/sessions-tables.js'), 'utf8')].join('\n');
  assert.match(sess, /splitSessionTabs/);
  assert.match(sess, /hibernatedTable/);
  assert.match(sess, /ss-hib-badge/);

  const ppl = readFileSync(web('js/participants.js'), 'utf8');
  // The badge goes through the predicate that lets a session which will not answer
  // for now show its reason instead (#895).
  assert.match(ppl, /showsHibernatedBadge/);
  assert.match(ppl, /ppl-hib/);
  assert.match(ppl, /lm hibernated/);

  const headerWidgetsCss = readFileSync(web('css/header-widgets.css'), 'utf8');
  const sessionsCss = readFileSync(web('css/sessions.css'), 'utf8');
  const teamSharingCss = readFileSync(web('css/team-sharing.css'), 'utf8');
  assert.match(teamSharingCss, /\.ppl-hib\s*\{[^}]*var\(--accent-2/);
  assert.match(sessionsCss, /\.ss-hib-badge\s*\{[^}]*var\(--accent-2/);
  assert.match(headerWidgetsCss, /\.wh-input\s*\{[^}]*var\(--panel-2/);
});

// The lists of sessions all stack their columns on a phone (max-width: 640px): a list
// that keeps the columns of the desktop grid pushes the "⋯" of its rows outside the
// screen, and the session can no longer be ended from there (#1000).
function cssBlocks(text) {
  const out = [];
  const stack = [];
  let buf = '';
  for (const ch of text) {
    if (ch === '{') { stack.push(buf.trim()); buf = ''; }
    else if (ch === '}') {
      const selector = stack.pop();
      if (selector) out.push({ selector, body: buf, context: stack.join(' ') });
      buf = '';
    } else buf += ch;
  }
  return out;
}

const phone = (b) => /max-width:\s*640px/.test(b.context);
const selectors = (b) => b.selector.split(',').map((x) => x.replace(/\s+/g, ' ').trim());

test('every session list stacks on a phone, so no "⋯" falls outside the screen', () => {
  const blocks = cssBlocks(readFileSync(web('css/sessions.css'), 'utf8'))
    .filter((b) => b.selector.includes('.ss-l') && /grid-template-columns/.test(b.body));
  const desktop = blocks.filter((b) => !phone(b));
  const stacked = new Set(blocks.filter(phone).flatMap(selectors));
  assert.ok(desktop.length >= 3, 'the desktop lists of sessions');
  for (const b of desktop) {
    for (const sel of selectors(b)) {
      assert.ok(stacked.has(sel), `${sel} keeps its desktop columns on a phone`);
    }
  }
});
