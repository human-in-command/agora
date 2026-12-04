// Playwright E2E verification for the guest gateway page (/passerelle).
// Activates a one-time #agp-... gateway code, reads existing messages,
// posts a guest reply, deposits a guest Markdown document, and prints
// the acquired guest token as JSON on stdout.
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
const { chromium } = require('playwright');

const baseURL = process.argv[2];
const gatewayCode = process.argv[3];
const expectedSeedText = process.argv[4];
const guestReplyText = process.argv[5];
const guestDocTitle = process.argv[6];
const guestDocBody = process.argv[7];

if (!baseURL || !gatewayCode || !expectedSeedText || !guestReplyText || !guestDocTitle || !guestDocBody) {
  console.error('usage: node e2e_passerelle_playwright.mjs <baseURL> <code> <seedText> <replyText> <docTitle> <docBody>');
  process.exit(2);
}

const consoleErrors = [];
const pageErrors = [];
const failedRequests = [];

const launchOpts = { headless: true };
if (process.env.PLAYWRIGHT_CHROME_PATH) {
  launchOpts.executablePath = process.env.PLAYWRIGHT_CHROME_PATH;
} else {
  launchOpts.executablePath = '/usr/bin/google-chrome';
}
const browser = await chromium.launch(launchOpts);
try {
  const context = await browser.newContext();
  const page = await context.newPage();

  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      consoleErrors.push(msg.text());
    }
  });
  page.on('pageerror', (err) => {
    pageErrors.push(String(err));
  });
  page.on('response', (resp) => {
    if (resp.status() >= 400 && !resp.url().includes('/favicon.ico')) {
      failedRequests.push(`${resp.status()} ${resp.request().method()} ${resp.url()}`);
    }
  });

  const targetURL = `${baseURL.replace(/\/$/, '')}/passerelle#${gatewayCode}`;
  await page.goto(targetURL, { waitUntil: 'domcontentloaded', timeout: 20000 });

  // Wait for the activation card and click Enter.
  await page.waitForSelector('#pg-entree:not([hidden])', { timeout: 15000 });
  await page.click('#pg-entrer');

  // Wait for the thread view and compose form to appear.
  await page.waitForSelector('#pg-fil:not([hidden])', { timeout: 15000 });
  await page.waitForSelector('#pg-compose:not([hidden])', { timeout: 15000 });

  // Verify the seed message posted before gateway creation is visible.
  await page.waitForFunction(
    (expected) => {
      const list = document.querySelector('#pg-messages');
      return list && list.textContent && list.textContent.includes(expected);
    },
    expectedSeedText,
    { timeout: 15000 },
  );

  // Send a guest reply via the compose form.
  await page.fill('#pg-texte', guestReplyText);
  await page.click('#pg-envoyer');

  // Verify the guest reply appears in the message list.
  await page.waitForFunction(
    (expected) => {
      const list = document.querySelector('#pg-messages');
      return list && list.textContent && list.textContent.includes(expected);
    },
    guestReplyText,
    { timeout: 15000 },
  );

  // Deposit a guest Markdown document via the deposit form.
  await page.click('#pg-ouvrir-depot');
  await page.waitForSelector('#pg-depot:not([hidden])', { timeout: 10000 });
  await page.fill('#pg-depot-titre', guestDocTitle);
  await page.fill('#pg-depot-contenu', guestDocBody);
  await page.click('#pg-depot button[type="submit"]');

  // Wait for the deposit form to hide and the document title to appear in the list.
  await page.waitForSelector('#pg-depot', { state: 'hidden', timeout: 15000 });
  await page.waitForFunction(
    (title) => {
      const list = document.querySelector('#pg-docs-liste');
      return list && list.textContent && list.textContent.includes(title);
    },
    guestDocTitle,
    { timeout: 15000 },
  );

  // Extract the acquired guest token from browser storage for follow-up API assertions.
  const guestToken = await page.evaluate(() => {
    for (const store of [window.localStorage, window.sessionStorage]) {
      for (let i = 0; i < store.length; i++) {
        const k = store.key(i);
        const v = store.getItem(k) || '';
        if (v.startsWith('agt-') || v.includes('agt-')) {
          try {
            const parsed = JSON.parse(v);
            if (typeof parsed === 'string' && parsed.startsWith('agt-')) return parsed;
            if (parsed && typeof parsed.token === 'string') return parsed.token;
          } catch {
            if (v.startsWith('agt-')) return v;
          }
        }
      }
    }
    return '';
  });

  if (consoleErrors.length > 0 || pageErrors.length > 0 || failedRequests.length > 0) {
    console.error(JSON.stringify({
      ok: false,
      consoleErrors,
      pageErrors,
      failedRequests,
    }));
    process.exit(1);
  }

  console.log(JSON.stringify({
    ok: true,
    guest_token: guestToken,
  }));
} finally {
  await browser.close();
}
