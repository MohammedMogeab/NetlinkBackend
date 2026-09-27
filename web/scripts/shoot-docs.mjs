// Capture the screenshots the guide references.
//
//   NETLINK_DOCS_PHONE='+967…' NETLINK_DOCS_PASSWORD='…' node scripts/shoot-docs.mjs
//
// ─── Credentials ─────────────────────────────────────────────────────────
//
// From the environment, never from a file in this repository, and never as
// command-line arguments — arguments are visible in the process list and end up
// in shell history. The account used should be one kept for this, and its
// password rotated if it is ever shared.
//
// ─── What is deliberately NOT captured ───────────────────────────────────
//
// The router enrolment screen. It answers with a RouterOS script containing the
// RADIUS shared secret and the WireGuard preshared key in the clear, and a
// screenshot of it would commit both to git for ever. The guide says so in
// place of the image.
//
// Nothing here creates, edits or deletes anything. Dialogs are opened and
// closed; no form is ever submitted. This runs against a real server.
//
// ─── Why msedge and not a downloaded Chromium ────────────────────────────
//
// `channel: 'msedge'` uses the browser already on this machine, so there is no
// 130 MB download to run one script. Edge is Chromium, so the rendering is the
// same one staff see.

import { chromium } from 'playwright';
import { mkdir } from 'node:fs/promises';
import path from 'node:path';

const BASE = process.env.NETLINK_DOCS_URL ?? 'https://admin.netlinks.dev';
const PHONE = process.env.NETLINK_DOCS_PHONE;
const PASSWORD = process.env.NETLINK_DOCS_PASSWORD;
const OUT = path.resolve('public/docs');

// A fixed viewport, so a screenshot only changes when the page does. A window
// that happened to be a different size each run would make every image differ
// and make review worthless.
const VIEWPORT = { width: 1440, height: 900 };

if (!PHONE || !PASSWORD) {
  console.error(
    'Set NETLINK_DOCS_PHONE and NETLINK_DOCS_PASSWORD.\n' +
      'They are read from the environment on purpose: a password in a file in\n' +
      'this repository is a password in git for ever.',
  );
  process.exit(1);
}

/** shots are captured in order; each runs against a signed-in page. */
const shots = [
  {
    name: 'overview',
    go: '/',
    wait: 'main',
  },
  {
    name: 'sidebar-admin',
    go: '/',
    wait: 'aside',
    // Just the sidebar, so the picture is about the navigation and not about
    // whatever data happens to be on the overview that day.
    clip: 'aside',
  },
  {
    name: 'packages',
    go: '/packages',
    wait: 'main',
  },
  {
    name: 'audit',
    go: '/audit',
    wait: 'main',
  },
  {
    name: 'operator-new',
    go: '/operators',
    wait: 'main',
    // Opens the dialog and never submits it.
    open: true,
  },
  {
    name: 'package-retire',
    go: '/packages',
    wait: 'main',
  },
];

async function main() {
  await mkdir(OUT, { recursive: true });

  const browser = await chromium.launch({ channel: 'msedge' });
  const page = await browser.newPage({ viewport: VIEWPORT, deviceScaleFactor: 2 });

  try {
    // ─── The sign-in screen, before signing in ───────────────────────────
    await page.goto(`${BASE}/login`, { waitUntil: 'networkidle' });
    await page.waitForTimeout(400);
    await shoot(page, 'login');

    // ─── Sign in ─────────────────────────────────────────────────────────
    //
    // By label rather than by CSS class. A class is a styling detail that
    // changes without anybody thinking about this script; a label is the thing
    // a person reads, and if it changes the screenshot should be retaken anyway.
    await page.getByLabel(/phone|رقم/i).fill(PHONE);
    await page.getByLabel(/password|كلمة/i).fill(PASSWORD);
    await page.getByRole('button', { name: /sign in|دخول/i }).click();

    await page.waitForURL((u) => !u.pathname.startsWith('/login'), { timeout: 20_000 });
    await page.waitForTimeout(800);

    for (const s of shots) {
      await page.goto(`${BASE}${s.go}`, { waitUntil: 'networkidle' });
      await page.waitForSelector(s.wait, { timeout: 15_000 });

      if (s.open) {
        const add = page.getByRole('button', { name: /new|add|إضافة|جديد/i }).first();
        if (await add.isVisible().catch(() => false)) {
          await add.click();
          await page.waitForTimeout(500);
        }
      }

      // Animations settle, so two runs of the same page produce the same bytes.
      await page.waitForTimeout(500);
      await shoot(page, s.name, s.clip ? await page.locator(s.clip).boundingBox() : undefined);

      if (s.open) await page.keyboard.press('Escape');
    }

    // The guide itself, which is the one picture that proves the guide works.
    await page.goto(`${BASE}/docs`, { waitUntil: 'networkidle' });
    await page.waitForTimeout(600);
    await shoot(page, 'guide');
  } finally {
    await browser.close();
  }
}

async function shoot(page, name, clip) {
  const file = path.join(OUT, `${name}.webp`);
  await page.screenshot({
    path: file,
    type: 'webp',
    quality: 82,
    ...(clip ? { clip } : {}),
  });
  console.log('wrote', path.relative(process.cwd(), file));
}

main().catch((err) => {
  console.error('\nscreenshots failed:', err.message);
  process.exit(1);
});
