#!/usr/bin/env node
/**
 * agora-screenshots.mjs — Automated HD screenshot capture against the
 * 100% synthetic `tools/agora-demo` instance.
 *
 * Usage:
 *   node tools/agora-screenshots.mjs [--out docs/screenshots] [--port 7955] [--themes dark,light]
 *
 * Environment:
 *   PLAYWRIGHT_PATH  Optional path to Playwright module (defaults to 'playwright',
 *                    with local fallback to ~/.local/playwright-mcp/node_modules/playwright).
 *   AGORA_PYTHON     Python interpreter with Agora dependencies installed.
 */

import { spawn } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, '..');

// Built-in DOM anti-leak guard (constructed dynamically to avoid self-matching).
const FORBIDDEN_PATTERNS = [
  new RegExp('loud' + 'si\\.org', 'i'),
  new RegExp('\\bast' + 'ek\\b', 'i'),
  new RegExp('forge-' + 'pro', 'i'),
  new RegExp('louis' + 'maistre', 'i'),
  new RegExp('senti' + 'nel:7820', 'i'),
  new RegExp('192\\.168\\.' + '1\\.159'),
];

function parseArgs(argv) {
  const opts = {
    out: path.join(ROOT, 'docs', 'screenshots'),
    port: 7955,
    themes: ['dark', 'light'],
    lang: 'en',
    mobile: true,
    dpr: 2,
    views: null,
  };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === '--out' && argv[i + 1]) opts.out = path.resolve(argv[++i]);
    else if (a === '--port' && argv[i + 1]) opts.port = Number(argv[++i]);
    else if (a === '--themes' && argv[i + 1]) opts.themes = argv[++i].split(',').map((s) => s.trim()).filter(Boolean);
    else if (a === '--lang' && argv[i + 1]) opts.lang = argv[++i].trim();
    else if (a === '--views' && argv[i + 1]) opts.views = new Set(argv[++i].split(',').map((s) => s.trim()).filter(Boolean));
    else if (a === '--dpr' && argv[i + 1]) opts.dpr = Number(argv[++i]) || 1;
    else if (a === '--no-mobile') opts.mobile = false;
  }
  return opts;
}

function loadPlaywright() {
  const require = createRequire(import.meta.url);
  const candidates = [
    process.env.PLAYWRIGHT_PATH,
    'playwright',
    path.join(os.homedir(), '.local', 'playwright-mcp', 'node_modules', 'playwright'),
  ].filter(Boolean);
  for (const mod of candidates) {
    try {
      return require(mod);
    } catch {
      // try next candidate
    }
  }
  throw new Error(
    'Playwright not found. Install it (`npm i -D playwright`) or set PLAYWRIGHT_PATH.'
  );
}

function resolvePython() {
  if (process.env.AGORA_PYTHON) return process.env.AGORA_PYTHON;
  const localVenv = path.join(ROOT, '.venv', 'bin', 'python');
  if (fs.existsSync(localVenv)) return localVenv;
  return 'python3';
}

async function waitForHealth(baseUrl, timeoutMs = 20000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(`${baseUrl}/v2/health`);
      if (res.ok) return;
    } catch {
      // retry
    }
    await new Promise((r) => setTimeout(r, 250));
  }
  throw new Error(`Demo server did not become healthy at ${baseUrl}`);
}

// Built-in EN i18n completeness guard: fails immediately if French UI strings leak in EN mode.
const FORBIDDEN_FR_IN_EN = [
  /\btravaillent\b/i,
  /\bRelais auto\b/i,
  /aucun poste ne le lit/i,
  /À trancher/i,
  /\bconseillé\b/i,
  /Préciser \(facultatif\)/i,
  /\bEnvoyer\b/,
  /\bPlus concis\b/i,
  /\bPlus de contexte\b/i,
  /clore la question/i,
  /attendent ta réponse/i,
  /But du fil/i,
  /\bRéveils\b/i,
  /Détails & historique/i,
  /Écrire dans ce fil/i,
  /Où ça en est/i,
  /Tout ranger/i,
  /\bRecadrer\b/i,
  /contexte utilisé/i,
  /\bmaintenant\b/i,
  /rien consommé dans la fenêtre/i,
  /\bsans prix\b/i,
  /\bvu récemment\b/i,
  /\bINVITÉ\b/,
  /\bÉPINGLÉS\b/,
  /\bMES FILS\b/,
  /\bChargement…/i,
  /\bil y a \d/i,
  /\bLibre\b/,
];

async function assertCleanDom(page, label, lang = 'en') {
  const text = await page.evaluate(() => {
    const phs = [...document.querySelectorAll('input[placeholder], textarea[placeholder]')]
      .map((el) => el.getAttribute('placeholder') || '').join('\n');
    return `${document.body?.innerText || ''}\n${phs}`;
  });
  for (const rx of FORBIDDEN_PATTERNS) {
    const m = text.match(rx);
    if (m) {
      throw new Error(`Anti-leak guard failed on ${label}: matched "${m[0]}"`);
    }
  }
  if (lang === 'en') {
    const leaks = [];
    for (const rx of FORBIDDEN_FR_IN_EN) {
      const m = text.match(rx);
      if (m) leaks.push(m[0]);
    }
    if (leaks.length) {
      throw new Error(`EN i18n guard failed on ${label}: French strings leaked: ${leaks.join(', ')}`);
    }
  }
}

function resolveBrowserExecutable() {
  if (process.env.PLAYWRIGHT_EXECUTABLE_PATH) return process.env.PLAYWRIGHT_EXECUTABLE_PATH;
  const candidates = [
    '/usr/bin/google-chrome-stable',
    '/usr/bin/google-chrome',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
  ];
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  return undefined;
}

async function launchBrowser(chromium) {
  const launchOpts = {
    headless: true,
    args: ['--use-gl=angle', '--use-angle=swiftshader', '--enable-unsafe-swiftshader'],
  };
  try {
    return await chromium.launch(launchOpts);
  } catch (err) {
    const executablePath = resolveBrowserExecutable();
    if (!executablePath) throw err;
    return await chromium.launch({ ...launchOpts, executablePath });
  }
}

async function loginDemo(page, baseUrl) {
  await page.goto(baseUrl, { waitUntil: 'domcontentloaded' });
  await page.evaluate(async () => {
    const r = await fetch('/v2/ui/login', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-Agora-Interface': '1',
      },
      body: JSON.stringify({ login: 'clara', code: 'demo-agora-2026' }),
    });
    if (!r.ok) throw new Error(`Demo login failed: ${r.status}`);
  });
}

async function applyTheme(page, theme, lang = 'en', palette = 'editorial') {
  const agoraTheme = theme === 'light' ? 'clair' : 'sombre';
  await page.evaluate(({ t, l, p }) => {
    localStorage.setItem('agora.theme', t);
    localStorage.setItem('agora.palette', p);
    localStorage.setItem('agora.lang', l);
    document.documentElement.dataset.theme = t;
    document.documentElement.dataset.palette = p;
    document.documentElement.lang = l;
    document.documentElement.style.colorScheme = t === 'clair' ? 'light' : 'dark';
  }, { t: agoraTheme, l: lang, p: palette });
}

const DESKTOP_VIEWS = [
  { slug: 'for-you', route: '/pour-toi', waitMs: 1400, ready: '.pt-card.above' },
  { slug: 'threads', route: '/fils', waitMs: 1400, ready: '.thread-item' },
  { slug: 'documents', route: '/documents', waitMs: 1400, ready: '.docs-r' },
  { slug: 'network-3d', route: '/reseau', waitMs: 3500, ready: '.glabel' },
  { slug: 'usage', route: '/consommation', waitMs: 1400, ready: '.co-cam' },
  { slug: 'people', route: '/personnes', waitMs: 1400 },
];

const MOBILE_VIEWS = [
  { slug: 'mobile-for-you', route: '/pour-toi', waitMs: 1200 },
  { slug: 'mobile-threads', route: '/fils', waitMs: 1200 },
];

async function capturePng(cdp, file) {
  const { data } = await cdp.send('Page.captureScreenshot', { format: 'png' });
  fs.writeFileSync(file, Buffer.from(data, 'base64'));
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  const { chromium } = loadPlaywright();
  const python = resolvePython();
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'agora-shot-'));
  const demoState = path.join(tmpDir, 'state');
  const baseUrl = `http://127.0.0.1:${opts.port}`;

  fs.mkdirSync(opts.out, { recursive: true });

  const server = spawn(
    python,
    [path.join(ROOT, 'tools', 'agora-demo'), 'servir', '--etat', demoState, '--port', String(opts.port)],
    { stdio: ['ignore', 'pipe', 'pipe'] }
  );

  let serverErr = '';
  server.stderr.on('data', (chunk) => { serverErr += chunk.toString(); });

  try {
    await waitForHealth(baseUrl);
    const browser = await launchBrowser(chromium);

    try {
      for (const theme of opts.themes) {
        const desktopViews = opts.views
          ? DESKTOP_VIEWS.filter((v) => opts.views.has(v.slug))
          : DESKTOP_VIEWS;
        const ctx = await browser.newContext({
          viewport: { width: 1440, height: 900 },
          deviceScaleFactor: opts.dpr,
          colorScheme: theme,
          reducedMotion: 'reduce',
        });
        const page = await ctx.newPage();
        const pageErrors = [];
        page.on('pageerror', (err) => pageErrors.push(err.message));
        const cdp = await ctx.newCDPSession(page);
        await loginDemo(page, baseUrl);
        await applyTheme(page, theme, opts.lang);

        for (const v of desktopViews) {
          pageErrors.length = 0;
          await page.goto(`${baseUrl}${v.route}`, { waitUntil: 'domcontentloaded' });
          await page.waitForSelector('#app:not([hidden])', { timeout: 10000 });
          await applyTheme(page, theme, opts.lang);
          if (v.ready) await page.waitForSelector(v.ready, { timeout: 15000 });
          await page.waitForTimeout(v.waitMs);
          if (pageErrors.length) throw new Error(`Page JS error on ${v.slug}-${theme}: ${pageErrors.join('; ')}`);
          await assertCleanDom(page, `${v.slug}-${theme}`, opts.lang);
          const file = path.join(opts.out, `${v.slug}-${theme}.png`);
          await capturePng(cdp, file);
          console.log(`captured ${path.relative(ROOT, file)}`);
        }
        await ctx.close();

        if (opts.mobile) {
          const mobileViews = opts.views
            ? MOBILE_VIEWS.filter((v) => opts.views.has(v.slug))
            : MOBILE_VIEWS;
          const mctx = await browser.newContext({
            viewport: { width: 390, height: 844 },
            deviceScaleFactor: opts.dpr,
            isMobile: true,
            hasTouch: true,
            colorScheme: theme,
            reducedMotion: 'reduce',
          });
          const mpage = await mctx.newPage();
          const mcdp = await mctx.newCDPSession(mpage);
          await loginDemo(mpage, baseUrl);
          await applyTheme(mpage, theme, opts.lang);
          for (const v of mobileViews) {
            await mpage.goto(`${baseUrl}${v.route}`, { waitUntil: 'domcontentloaded' });
            await mpage.waitForSelector('#app:not([hidden])', { timeout: 10000 });
            await applyTheme(mpage, theme, opts.lang);
            await mpage.waitForTimeout(v.waitMs);
            await assertCleanDom(mpage, `${v.slug}-${theme}`, opts.lang);
            const file = path.join(opts.out, `${v.slug}-${theme}.png`);
            await capturePng(mcdp, file);
            console.log(`captured ${path.relative(ROOT, file)}`);
          }
          await mctx.close();
        }
      }
    } finally {
      await browser.close();
    }
  } catch (err) {
    if (serverErr) console.error(serverErr);
    throw err;
  } finally {
    server.kill('SIGTERM');
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
