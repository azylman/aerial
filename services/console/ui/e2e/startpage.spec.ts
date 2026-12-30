// Real-browser hit-testing for Startpage ServiceCard full-card links across both widget and tile
// layouts, ensuring nested Glance links, titled elements, overflowing <pre> blocks, and health
// dots remain top hit targets above the stretched link overlay.

import { expect, type Locator, test } from '@playwright/test';
import { BASE_URL, FIXTURE_NOW } from './constants.ts';
import { CONTEXT_OPTIONS } from './console.ts';
import { isAllowedRequestUrl, trackDisallowedRequests } from './fixtures.ts';

const STARTPAGE_HIT_TEST_CONFIG = {
  title: 'Aerial',
  weather_enabled: false,
  groups: [
    {
      name: 'Telemetry',
      order: 0,
      columns: 3,
      items: [
        {
          id: 'stretch-widget',
          name: 'Stretch Widget',
          href: '/stretch-widget/',
          icon: 'console',
          description: 'Full-card clickable widget',
          has_health: true,
          widget_type: 'glance_custom_api',
        },
      ],
    },
    {
      name: 'Launchers',
      order: 1,
      columns: 4,
      items: [
        {
          id: 'stretch-tile',
          name: 'Stretch Tile',
          href: '/stretch-tile/',
          icon: 'console',
          description: 'Compact launcher tile',
          has_health: true,
        },
      ],
    },
  ],
  bookmarks: [],
};

const STARTPAGE_HIT_TEST_WIDGETS = {
  fetched_at: '2026-11-08T12:00:00Z',
  health: {
    'stretch-widget': { status: 'up', latency_ms: 8 },
    'stretch-tile': { status: 'ok', latency_ms: 12 },
  },
  widgets: {
    'stretch-widget': {
      type: 'glance_custom_api',
      status: 'ok',
      html: [
        '<div class="flex flex-column gap-4">',
        '<div><a href="https://nested.test">Nested item</a> <span title="Helpful tooltip">Hover status</span></div>',
        `<pre>${'LONG_UNBROKEN_LOG_LINE_0123456789_'.repeat(8)}</pre>`,
        '</div>',
      ].join(''),
    },
  },
};

async function elementAtPointMatches(x: number, y: number, locator: Locator): Promise<boolean> {
  return locator.evaluate(
    (target, point) => document.elementFromPoint(point.x, point.y) === target,
    { x, y },
  );
}

async function centerOf(locator: Locator): Promise<{ x: number; y: number }> {
  const box = await locator.boundingBox();
  if (box === null) throw new Error('expected element to have a bounding box');
  return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
}

test.describe('Startpage card hit testing', () => {
  test('stretches card link hit area while preserving interactive descendants', async ({ browser }) => {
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
      const unexpected: string[] = [];
      await page.route('**/*', async (route) => {
        if (!isAllowedRequestUrl(route.request().url(), BASE_URL)) {
          await route.abort('blockedbyclient');
          return;
        }
        await route.fallback();
      });
      await page.route('**/api/**', async (route) => {
        const { pathname, search } = new URL(route.request().url());
        const key = pathname + search;
        if (key === '/api/startpage') {
          await route.fulfill({
            status: 200,
            contentType: 'application/json',
            body: JSON.stringify(STARTPAGE_HIT_TEST_CONFIG),
          });
          return;
        }
        if (key === '/api/startpage/widgets') {
          await route.fulfill({
            status: 200,
            contentType: 'application/json',
            body: JSON.stringify(STARTPAGE_HIT_TEST_WIDGETS),
          });
          return;
        }
        unexpected.push(`${route.request().method()} ${key}`);
        await route.fulfill({ status: 404, contentType: 'application/json', body: '{"error":"unexpected api"}' });
      });

      await page.clock.setFixedTime(FIXTURE_NOW);
      await page.goto('/', { waitUntil: 'networkidle' });

      // Widget layout: card body description and card padding hit the stretched service link.
      const widgetCard = page.locator('[data-card-id="stretch-widget"]');
      const widgetLink = widgetCard.locator('a[href="/stretch-widget/"]');
      const widgetDot = widgetCard.getByRole('status', { name: 'Stretch Widget: up (8ms)' });
      const nestedLink = widgetCard.locator('.glance-shim a[href="https://nested.test"]');
      const titledSpan = widgetCard.locator('.glance-shim span[title="Helpful tooltip"]');
      const preBlock = widgetCard.locator('.glance-shim pre');
      const description = widgetCard.getByText('Full-card clickable widget');

      await expect(widgetCard).toBeVisible();
      await expect(nestedLink).toBeVisible();
      await expect(titledSpan).toBeVisible();
      await expect(preBlock).toBeVisible();

      const descPoint = await centerOf(description);
      expect(await elementAtPointMatches(descPoint.x, descPoint.y, widgetLink), 'widget description hits link').toBe(true);

      const widgetBox = await widgetCard.boundingBox();
      if (widgetBox === null) throw new Error('expected widget card bounding box');
      expect(
        await elementAtPointMatches(widgetBox.x + 24, widgetBox.y + widgetBox.height - 6, widgetLink),
        'widget bottom padding hits link',
      ).toBe(true);

      const widgetDotPoint = await centerOf(widgetDot);
      expect(await elementAtPointMatches(widgetDotPoint.x, widgetDotPoint.y, widgetDot), 'widget health dot is top target').toBe(true);

      const nestedPoint = await centerOf(nestedLink);
      expect(await elementAtPointMatches(nestedPoint.x, nestedPoint.y, nestedLink), 'nested glance link is top target').toBe(true);

      const titledPoint = await centerOf(titledSpan);
      expect(await elementAtPointMatches(titledPoint.x, titledPoint.y, titledSpan), 'titled span is top target').toBe(true);

      const preOverflow = await preBlock.evaluate((el) => el.scrollWidth > el.clientWidth);
      expect(preOverflow, 'pre block overflows horizontally').toBe(true);
      const prePoint = await centerOf(preBlock);
      expect(await elementAtPointMatches(prePoint.x, prePoint.y, preBlock), 'pre block is top target').toBe(true);

      await page.mouse.move(prePoint.x, prePoint.y);
      await page.mouse.wheel(200, 0);
      await expect.poll(() => preBlock.evaluate((el) => el.scrollLeft), 'pre scrolls horizontally on wheel').toBeGreaterThan(0);

      // Tile layout: card padding outside the anchor content hits the stretched service link.
      const tileCard = page.locator('[data-card-id="stretch-tile"]');
      const tileLink = tileCard.locator('a[href="/stretch-tile/"]');
      const tileDot = tileCard.getByRole('status', { name: 'Stretch Tile: ok (12ms)' });
      await expect(tileCard).toBeVisible();

      const tileBox = await tileCard.boundingBox();
      if (tileBox === null) throw new Error('expected tile card bounding box');
      const tileLinkBox = await tileLink.boundingBox();
      if (tileLinkBox === null) throw new Error('expected tile link bounding box');
      const tilePaddingX = tileBox.x + 4;
      expect(tilePaddingX, 'probe point is inside card padding outside link box').toBeLessThan(tileLinkBox.x);
      expect(
        await elementAtPointMatches(tilePaddingX, tileBox.y + tileBox.height / 2, tileLink),
        'tile left padding hits link',
      ).toBe(true);
      expect(
        await elementAtPointMatches(tileBox.x + 24, tileBox.y + 4, tileLink),
        'tile top padding hits link',
      ).toBe(true);

      const tileDotPoint = await centerOf(tileDot);
      expect(await elementAtPointMatches(tileDotPoint.x, tileDotPoint.y, tileDot), 'tile health dot is top target').toBe(true);

      expect(disallowed, 'disallowed external requests').toEqual([]);
      expect(unexpected, 'unexpected API requests').toEqual([]);
      expect(errors, 'console/page errors').toEqual([]);
    } finally {
      await context.close();
    }
  });
});