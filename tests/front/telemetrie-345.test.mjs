import assert from 'node:assert/strict';
import test from 'node:test';

import {
  createFrontCollector,
  isTelemetryRoute,
  evaluateLoopDrift,
  readServerTiming,
  normalizeFrontRoute,
  imageSummary,
} from '../../sentinel_agora/v2/static/js/telemetry-pure.js';

test('lireServerTiming et normaliserRouteFront isolent serveur, SQLite et réseau', () => {
  assert.deepEqual(
    readServerTiming('total;dur=48.5, db_wait;dur=12.3, db_exec;dur=9.1'),
    { totalMs: 48.5, dbWaitMs: 12.3, dbExecMs: 9.1 },
  );
  assert.equal(readServerTiming(null), null);
  assert.equal(normalizeFrontRoute('/api/threads/259/messages?limit=50'), '/api/threads/{id}/messages');
  assert.equal(isTelemetryRoute('/api/v3/ui/telemetry?x=1'), true);
  assert.equal(isTelemetryRoute('/api/ui/pour-toi'), false);
});

test('evaluerDeriveBoucle détecte un vrai gel UI mais ignore onglet caché, veille et doublon longtask', () => {
  // A real 210 ms freeze beyond the 250 ms step -> kept
  assert.equal(
    evaluateLoopDrift({ attenduMs: 250, reelMs: 460, documentCache: false, dernierLongtaskMs: -Infinity, maintenantMs: 1000 }),
    210,
  );
  // Background tab (browser throttling at 1 s) -> ignored
  assert.equal(
    evaluateLoopDrift({ attenduMs: 250, reelMs: 1050, documentCache: true, maintenantMs: 2000 }),
    0,
  );
  // Computer waking from sleep (45 s) -> ignored
  assert.equal(
    evaluateLoopDrift({ attenduMs: 250, reelMs: 45000, documentCache: false, maintenantMs: 50000 }),
    0,
  );
  // Already covered by PerformanceObserver('longtask') at that instant -> no double counting
  assert.equal(
    evaluateLoopDrift({ attenduMs: 250, reelMs: 420, documentCache: false, dernierLongtaskMs: 980, maintenantMs: 1000 }),
    0,
  );
});

test('creerCollecteurFront agrège freezes, appels lents (client vs serveur) et vide sa file d’envoi', () => {
  const c = createFrontCollector();

  // Fast call: counted in the percentiles, not in the anomalies to send
  assert.equal(
    c.noterAppel({
      method: 'GET',
      path: '/api/ui/recents?depuis_s=5',
      status: 200,
      dureeMs: 18,
      serverTiming: { totalMs: 4.2, dbWaitMs: 0.1, dbExecMs: 1.5 },
      vue: 'reseau',
      ts: '2026-11-27T01:41:00Z',
    }),
    null,
  );

  // Slow call (450 ms of which 60 ms server and 390 ms network/parse) -> anomaly kept
  const lent = c.noterAppel({
    method: 'GET',
    path: '/api/threads/259/messages?limit=200',
    status: 200,
    dureeMs: 450,
    serverTiming: { totalMs: 60, dbWaitMs: 15, dbExecMs: 32 },
    vue: 'fils/259',
    ts: '2026-11-27T01:41:02Z',
  });
  assert.ok(lent);
  assert.equal(lent.serveur_ms, 60);
  assert.equal(lent.reseau_ms, 390);
  assert.equal(lent.db_wait_ms, 15);

  // 135 ms LongTask freeze
  const gel = c.noterFreeze('freeze_longtask', 135.4, 'fils/259', 'clic « Envoyer »', '2026-11-27T01:41:03Z');
  assert.ok(gel);

  // The call to /api/v3/ui/telemetry itself never feeds itself
  assert.equal(c.noterAppel({ method: 'POST', path: '/api/v3/ui/telemetry', status: 202, dureeMs: 800 }), null);

  const bilan = c.bilanLocal();
  assert.equal(bilan.freezesTotal, 1);
  assert.equal(bilan.freezeMaxMs, 135.4);
  assert.equal(bilan.appelsLentsTotal, 1);
  assert.equal(bilan.routes.length, 2);

  const lot = c.prendreLotAEnvoyer(10);
  assert.equal(lot.length, 2);
  assert.equal(c.prendreLotAEnvoyer(10).length, 0);
});

test('un gel dit le script et la mise en page des images longues qui le recouvrent', () => {
  const image = {
    startTime: 1000,
    duration: 640,
    styleAndLayoutStart: 1140,
    scripts: [{ sourceURL: 'https://h/static/js/thread.js?v=1', sourceFunctionName: 'poster', duration: 120, forcedStyleAndLayoutDuration: 20 }],
  };
  assert.equal(imageSummary([image], 900, 1700), 'images 640 ms, mise en page 520 · thread.js:poster 120');
  assert.equal(imageSummary([image], 2000, 2400), 'aucune image longue');
});
