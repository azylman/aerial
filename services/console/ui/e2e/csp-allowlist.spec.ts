// Enforces a strict same-origin request allowlist across console UI page loads so no third-party
// network origins are requested (only same-origin, localhost/127.0.0.1, data:, blob:, and same-origin ws:/wss:).

import { expect, test } from '@playwright/test';
import { BASE_URL, FIXTURE_NOW } from './constants.ts';
import { CONTEXT_OPTIONS } from './console.ts';
import { isAllowedRequestUrl, serveFixtures, serveStartpageFixtures, trackDisallowedRequests } from './fixtures.ts';

const CONSOLE_ROUTES: readonly { readonly name: string; readonly path: string }[] = [
  { name: 'root', path: '/console/' },
  { name: 'telemetry', path: '/console/#telemetry' },
  { name: 'tasks', path: '/console/#tasks' },
  { name: 'schedules', path: '/console/#schedules' },
  { name: 'memory', path: '/console/#memory' },
  { name: 'builds', path: '/console/#builds' },
  { name: 'docket', path: '/console/#docket' },
];

test.describe('CSP request allowlist', () => {
  for (const routeEntry of CONSOLE_ROUTES) {
    test(`requests only allowlisted origins on ${routeEntry.name}`, async ({ browser }) => {
      const context = await browser.newContext({
        ...CONTEXT_OPTIONS,
        viewport: { width: 1280, height: 800 },
      });
      try {
        const page = await context.newPage();
        const errors: string[] = [];
        page.on('console', (msg) => {
          if (msg.type() === 'error') errors.push(`console: ${msg.text()}`);
        });
        page.on('pageerror', (err) => errors.push(`pageerror: ${err.message}`));

        const disallowed = trackDisallowedRequests(page, BASE_URL);
        await page.route('**/*', async (route) => {
          if (!isAllowedRequestUrl(route.request().url(), BASE_URL)) {
            await route.abort('blockedbyclient');
            return;
          }
          await route.fallback();
        });
        const unexpected = await serveFixtures(page);
        await page.clock.setFixedTime(FIXTURE_NOW);

        await page.goto(routeEntry.path, { waitUntil: 'networkidle' });
        await expect(page.locator('[role="tab"][aria-selected="true"]:visible')).toHaveCount(1);

        expect(disallowed, 'disallowed external requests').toEqual([]);
        expect(unexpected, 'requests without a fixture').toEqual([]);
        expect(errors, 'console/page errors').toEqual([]);
      } finally {
        await context.close();
      }
    });
  }

  test('requests only allowlisted origins and Startpage APIs on standalone root /', async ({ browser }) => {
    const context = await browser.newContext({
      ...CONTEXT_OPTIONS,
      viewport: { width: 1280, height: 800 },
    });
    try {
      const page = await context.newPage();
      const errors: string[] = [];
      page.on('console', (msg) => {
        if (msg.type() === 'error') errors.push(`console: ${msg.text()}`);
      });
      page.on('pageerror', (err) => errors.push(`pageerror: ${err.message}`));

      const disallowed = trackDisallowedRequests(page, BASE_URL);
      await page.route('**/*', async (route) => {
        if (!isAllowedRequestUrl(route.request().url(), BASE_URL)) {
          await route.abort('blockedbyclient');
          return;
        }
        await route.fallback();
      });
      const { requested, unexpected } = await serveStartpageFixtures(page);
      await page.clock.setFixedTime(FIXTURE_NOW);

      await page.goto('/', { waitUntil: 'networkidle' });
      await expect(page.getByRole('heading', { level: 1, name: 'Aerial' })).toBeVisible();
      await expect(page.getByRole('link', { name: /Aerial Console/ })).toBeVisible();
      await expect(page.getByRole('tablist')).toHaveCount(0);
      await expect(page.getByRole('tab')).toHaveCount(0);
      await expect(page).toHaveURL(/\/$/);

      expect([...new Set(requested)].sort(), 'startpage API requests').toEqual([
        '/api/startpage',
        '/api/startpage/widgets',
      ]);
      expect(disallowed, 'disallowed external requests').toEqual([]);
      expect(unexpected, 'unexpected API requests').toEqual([]);
      expect(errors, 'console/page errors').toEqual([]);
    } finally {
      await context.close();
    }
  });
});
