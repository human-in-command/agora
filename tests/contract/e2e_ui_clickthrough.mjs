// Playwright E2E click-through verification for the Agora web UI.
// Exercises real user DOM gestures across the lock screen, For You question
// cards, Threads (new thread, composer send, pin, PNG attachment rendering),
// Projects (cards + detail sheet), all secondary navigation tabs, and logout /
// re-login, while enforcing zero console errors, zero page errors, and zero
// unexpected HTTP >= 400 responses.
import { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';

const require = createRequire(import.meta.url);
const playwrightModPath =
  process.env.PLAYWRIGHT_MODULE_PATH ||
  path.join(os.homedir(), '.local', 'playwright-mcp', 'node_modules', 'playwright-core');
const { chromium } = require(playwrightModPath);

const baseURL = process.argv[2];
const adminPass = process.argv[3];
const seedJSON = process.argv[4];

if (!baseURL || !adminPass || !seedJSON) {
  console.error('usage: node e2e_ui_clickthrough.mjs <baseURL> <adminPass> <seedJSON>');
  process.exit(2);
}

const seed = JSON.parse(seedJSON);
const consoleErrors = [];
const pageErrors = [];
const failedRequests = [];
const steps = [];

function logStep(name, detail = '') {
  const entry = detail ? `${name}: ${detail}` : name;
  steps.push(entry);
  console.error(`[ui-clickthrough] ${entry}`);
}

const launchOpts = {
  headless: true,
  executablePath: process.env.PLAYWRIGHT_CHROME_PATH || '/usr/bin/google-chrome',
  args: ['--no-sandbox', '--disable-gpu'],
};

const browser = await chromium.launch(launchOpts);
try {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
  });
  const page = await context.newPage();

  let authenticated = false;

  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      const text = msg.text();
      // Ignore browser's generic 401 network log during unauthenticated boot probes.
      if (!authenticated && text.includes('status of 401')) {
        return;
      }
      consoleErrors.push(text);
    }
  });
  page.on('pageerror', (err) => {
    pageErrors.push(String(err));
  });
  page.on('response', (resp) => {
    const url = resp.url();
    const status = resp.status();
    if (status >= 400) {
      // Ignore expected 401 on initial unauthenticated boot probes before login
      // or right after logout, and favicon.
      const isExpectedBoot401 =
        !authenticated &&
        status === 401 &&
        (url.includes('/api/v3/ui/session') ||
          url.includes('/api/v3/ui/events') ||
          url.includes('/api/v3/ui/for-you') ||
          url.includes('/api/v3/ui/me/display'));
      if (!isExpectedBoot401 && !url.includes('/favicon.ico')) {
        failedRequests.push(`${status} ${resp.request().method()} ${url}`);
      }
    }
  });

  const root = baseURL.replace(/\/$/, '');

  // 1. Lock screen: single-account login with code only.
  logStep('lock-screen', 'navigating to /ui');
  await page.goto(`${root}/ui`, { waitUntil: 'domcontentloaded', timeout: 20000 });
  await page.waitForSelector('#lock:not([hidden])', { timeout: 15000 });
  const loginFieldHidden = await page.$eval('#lock-login', (el) => el.hidden);
  if (!loginFieldHidden) {
    throw new Error('expected #lock-login to be hidden in single-account mode');
  }
  await page.fill('#lock-code', adminPass);
  authenticated = true;
  await page.click('#lock-go');
  await page.waitForSelector('#app:not([hidden])', { timeout: 15000 });
  await page.waitForSelector('#lock', { state: 'hidden', timeout: 10000 });
  logStep('lock-screen', 'unlocked cleanly');

  // 2. For You (/ui): verify seeded question card, select an option, send, verify it disappears.
  logStep('for-you', 'waiting for seeded question card');
  await page.waitForSelector('#view-pourtoi .pt-card.above', { timeout: 15000 });
  const cardText = await page.textContent('#view-pourtoi .pt-card.above');
  if (!cardText || !cardText.includes(seed.question_text)) {
    throw new Error(`seeded question not found in top card: ${cardText}`);
  }
  const firstOpt = page.locator('#view-pourtoi .pt-card.above .pt-copt').first();
  await firstOpt.click();
  const replyBtn = page.locator('#view-pourtoi .pt-card.above .pt-reply .btn.primary');
  await replyBtn.click();
  await page.waitForFunction(
    (qText) => {
      const above = document.querySelector('#view-pourtoi .pt-card.above');
      return !above || !above.textContent || !above.textContent.includes(qText);
    },
    seed.question_text,
    { timeout: 15000 },
  );
  logStep('for-you', 'answered question and verified card disappeared');

  // 3. Threads (/threads): create new thread, send message via composer, pin it, inspect PNG image thread.
  logStep('threads', 'opening Threads tab');
  await page.click('nav.nav button.tab[data-view="threads"]');
  await page.waitForSelector('#view-threads.on, #view-threads:not([hidden])', { timeout: 10000 });
  await page.waitForSelector('#view-threads .nf-button', { timeout: 10000 });

  // 3a. Create new thread via "+ New thread" button.
  await page.click('#view-threads .nf-button');
  await page.waitForSelector('.fp-fen', { timeout: 10000 });
  const createdSubject = 'Clickthrough Created Thread';
  await page.fill('.fp-fen .fp-subject-in', createdSubject);
  // Wait for Create button to be enabled and click it.
  await page.waitForFunction(() => {
    const btn = document.querySelector('.fp-fen .fp-footer .btn.primary');
    return btn && !btn.disabled;
  }, { timeout: 10000 });
  await page.click('.fp-fen .fp-footer .btn.primary');
  await page.waitForSelector('.fp-fen', { state: 'hidden', timeout: 15000 });
  await page.waitForSelector('#thread-main .composer .cmp-text', { timeout: 15000 });
  await page.waitForFunction(
    (subj) => {
      const main = document.querySelector('#thread-main');
      return main && main.textContent && main.textContent.includes(subj);
    },
    createdSubject,
    { timeout: 15000 },
  );
  logStep('threads-create', 'created new thread and composer appeared');

  // 3b. Post a message via composer and verify it appears at the bottom.
  const sentMsg = 'Hello from automated UI clickthrough';
  const composerInput = page.locator('#thread-main .composer .cmp-text');
  await composerInput.click();
  await composerInput.fill(sentMsg);
  await page.locator('#thread-main .composer .cmp-send').click();
  await page.waitForFunction(
    (text) => {
      const main = document.querySelector('#thread-main');
      return main && main.textContent && main.textContent.includes(text);
    },
    sentMsg,
    { timeout: 15000 },
  );
  logStep('threads-send', 'message posted and visible');

  // 3c. Pin the newly created thread via its pushpin menu.
  await page.waitForSelector('#thread-list .thread-item.sel', { timeout: 10000 });
  await page.hover('#thread-list .thread-item.sel');
  await page.locator('#thread-list .thread-item.sel .tpin').click({ force: true });
  await page.waitForSelector('.mq-menu .mq-item', { timeout: 10000 });
  await page.locator('.mq-menu .mq-item').first().click();
  await page.waitForSelector('.mq-menu', { state: 'hidden', timeout: 10000 });
  await page.waitForSelector('#thread-list .thread-item.sel .tpin.on', { timeout: 10000 });
  logStep('threads-pin', 'thread pinned');

  // 3d. Open the seeded thread with the uploaded PNG image and verify the <img> loads.
  logStep('threads-image', `opening thread ${seed.image_thread_id} with PNG attachment`);
  const imgThreadItem = page.locator(`#thread-list .thread-item[data-id="${seed.image_thread_id}"]`);
  await imgThreadItem.waitFor({ state: 'visible', timeout: 15000 });
  await imgThreadItem.click();
  await page.waitForFunction(
    (tid) => {
      const main = document.querySelector('#thread-main');
      return main && main.dataset.tid === String(tid);
    },
    seed.image_thread_id,
    { timeout: 15000 },
  );

  // Click the attachment line button to open the image viewer and verify the <img> loads.
  const attBtn = page.locator('#thread-main .pl-b').first();
  await attBtn.waitFor({ state: 'visible', timeout: 15000 });
  await attBtn.click();
  const imgResult = await page.waitForFunction(
    () => {
      const img = document.querySelector('img.video-img');
      if (img && img.complete && img.naturalWidth > 0) {
        return { src: (img.getAttribute('src') || '').slice(0, 80), width: img.naturalWidth, height: img.naturalHeight };
      }
      return null;
    },
    undefined,
    { timeout: 15000 },
  );
  const imgInfo = await imgResult.jsonValue();
  await page.keyboard.press('Escape');
  // Also verify direct <img> load via short-lived ?token= URL.
  const tokenImgInfo = await page.evaluate(async ({ tid, attId }) => {
    const res = await fetch(`/api/v3/ui/threads/${tid}/attachments/${attId}/token`, {
      credentials: 'same-origin',
      headers: { 'X-Agora-Interface': '1' },
    });
    if (!res.ok) throw new Error(`token fetch failed: ${res.status}`);
    const data = await res.json();
    const imgUrl = `/api/v3/ui/threads/${tid}/attachments/${attId}?token=${encodeURIComponent(data.token)}`;
    return await new Promise((resolve, reject) => {
      const el = new Image();
      el.onload = () => resolve({ complete: el.complete, width: el.naturalWidth, height: el.naturalHeight });
      el.onerror = () => reject(new Error(`failed to load image via ?token=: ${imgUrl}`));
      el.src = imgUrl;
    });
  }, { tid: seed.image_thread_id, attId: seed.image_attachment_id });
  if (!tokenImgInfo.complete || tokenImgInfo.width <= 0) {
    throw new Error(`?token= image did not load: ${JSON.stringify(tokenImgInfo)}`);
  }
  logStep('threads-image', `PNG rendered in DOM (${imgInfo.width}x${imgInfo.height}) and verified via ?token= (${tokenImgInfo.width}x${tokenImgInfo.height})`);

  // 4. Projects (/projects): verify 2 project cards, click one to open detail sheet.
  logStep('projects', 'opening Projects tab');
  await page.click('nav.nav button.tab[data-view="depots"]');
  await page.waitForFunction(() => {
    const cards = document.querySelectorAll('#view-depots .rp-project-card');
    return cards.length >= 2;
  }, { timeout: 15000 });
  await page.locator('#view-depots .rp-project-card').first().click();
  await page.waitForSelector('#view-depots .rp-detail', { timeout: 15000 });
  logStep('projects', 'verified 2 project cards and opened detail sheet');

  // 5. Navigate to all remaining tabs and wait for render.
  const secondaryTabs = [
    { view: 'documents', section: '#view-documents', label: 'Documents' },
    { view: 'reseau', section: '#view-reseau', label: 'Network' },
    { view: 'consommation', section: '#view-consommation', label: 'Usage' },
    { view: 'sessions', section: '#view-sessions', label: 'Sessions' },
    { view: 'abonnements', section: '#view-abonnements', label: 'Subscriptions' },
    { view: 'postes', section: '#view-postes', label: 'Machines' },
  ];

  for (const tab of secondaryTabs) {
    logStep('tab', `navigating to ${tab.label} (${tab.view})`);
    const desktopTab = page.locator(`nav.nav button.tab[data-view="${tab.view}"]`);
    if (await desktopTab.isVisible()) {
      await desktopTab.click();
    } else {
      await page.click('#plus-btn');
      await page.click(`#plus-pop button[data-view="${tab.view}"]`);
    }
    await page.waitForFunction(
      (sel) => {
        const el = document.querySelector(sel);
        return el && (el.classList.contains('on') || getComputedStyle(el).display !== 'none');
      },
      tab.section,
      { timeout: 15000 },
    );
    // Give async fetches for the tab a moment to settle and expose any HTTP/console errors.
    await page.waitForTimeout(800);
  }
  logStep('tabs', 'all secondary tabs rendered cleanly');

  // 6. Logout -> verify lock screen -> reconnect.
  logStep('logout', 'locking interface via header menu');
  await page.click('#menu-btn');
  await page.waitForSelector('#menu-pop:not([hidden])', { timeout: 10000 });
  authenticated = false;
  await page.click('#lock-btn');
  await page.waitForSelector('#lock:not([hidden])', { timeout: 15000 });

  logStep('relogin', 'logging back in');
  await page.fill('#lock-code', adminPass);
  authenticated = true;
  await page.click('#lock-go');
  await page.waitForSelector('#app:not([hidden])', { timeout: 15000 });
  await page.waitForSelector('#lock', { state: 'hidden', timeout: 10000 });
  await page.waitForTimeout(500);
  logStep('relogin', 'reconnected cleanly');

  if (consoleErrors.length > 0 || pageErrors.length > 0 || failedRequests.length > 0) {
    console.log(JSON.stringify({
      ok: false,
      steps,
      consoleErrors,
      pageErrors,
      failedRequests,
    }, null, 2));
    process.exit(1);
  }

  console.log(JSON.stringify({
    ok: true,
    steps,
    consoleErrors: [],
    pageErrors: [],
    failedRequests: [],
  }, null, 2));
} catch (err) {
  console.error(JSON.stringify({
    ok: false,
    error: String(err),
    steps,
    consoleErrors,
    pageErrors,
    failedRequests,
  }, null, 2));
  process.exit(1);
} finally {
  await browser.close();
}
