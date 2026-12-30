import { expect, test, type Page } from '@playwright/test';

const DAY2_STATUS_FIXTURE = {
  mode: 'day2',
  mode_info: {
    mode: 'day2',
    has_git_repository: true,
    config_repo_url: 'https://github.com/example/aerial-config.git',
    infisical_project_slug: 'aerial',
  },
  cluster: {
    ready_deployments: 6,
    total_deployments: 6,
    flux_ready: true,
  },
  configured_keys: {
    DISCORD_BOT_TOKEN: true,
    GITHUB_APP_PRIVATE_KEY: true,
    GEMINI_HARNESS_API_KEY: true,
  },
  discord_bot: {
    id: '123456789012345678',
    username: 'aerial-bot',
    global_name: 'Aerial',
    suggested_name: 'Aerial',
    avatar_url: '',
    invite_url: 'https://discord.com/oauth2/authorize?client_id=123456789012345678',
    message_content_intent: true,
  },
};

const MODELS_FIXTURE = {
  models: [
    { id: 'gemini-2.5-pro', provider: 'gemini', label: 'Gemini 2.5 Pro' },
    { id: 'claude-sonnet-4-5', provider: 'claude', label: 'Claude Sonnet 4.5' },
  ],
};

interface PageDiagnostics {
  consoleErrors: string[];
  pageErrors: string[];
  failedAssets: string[];
  dialogs: string[];
  forbiddenApiCalls: string[];
}

function attachDiagnostics(page: Page): PageDiagnostics {
  const diag: PageDiagnostics = {
    consoleErrors: [],
    pageErrors: [],
    failedAssets: [],
    dialogs: [],
    forbiddenApiCalls: [],
  };

  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      diag.consoleErrors.push(msg.text());
    }
  });
  page.on('pageerror', (err) => {
    diag.pageErrors.push(err.message);
  });
  page.on('dialog', (dialog) => {
    diag.dialogs.push(`${dialog.type()}: ${dialog.message()}`);
    void dialog.dismiss();
  });
  page.on('response', (res) => {
    const url = res.url();
    const status = res.status();
    if (url.includes('/api/')) {
      if (status === 403) {
        diag.forbiddenApiCalls.push(`${res.request().method()} ${url}`);
      }
      return;
    }
    if (status >= 400) {
      diag.failedAssets.push(`${status} ${url}`);
    }
  });

  return diag;
}

async function installApiMocks(page: Page): Promise<void> {
  await page.route('**/api/status', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(DAY2_STATUS_FIXTURE),
    });
  });

  await page.route('**/api/models', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify(MODELS_FIXTURE),
    });
  });

  await page.route('**/api/discord/channels', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        channels: [
          {
            id: '123456789012345678',
            name: 'aerial-dev',
            guild_id: '987654321098765432',
            guild_name: 'Aerial Guild',
          },
        ],
      }),
    });
  });

  await page.route('**/api/discord/channel/*', async (route) => {
    const req = route.request();
    if (req.method() === 'POST') {
      expect(req.headers()['x-aerial-setup']).toBe('1');
    }
    const url = new URL(req.url());
    const id = url.pathname.split('/').pop() ?? '123456789012345678';
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        id,
        name: 'aerial-dev',
        guild_id: '987654321098765432',
        guild_name: 'Aerial Guild',
      }),
    });
  });

  await page.route('**/api/test-turn', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        enqueued: true,
        status: 'queued',
        channel_id: '123456789012345678',
      }),
    });
  });

  await page.route('**/api/heartbeat/cluster', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        cluster_heartbeat_status: 'provisioned',
      }),
    });
  });

  await page.route('**/api/routines/morning-brief', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        status: 'created',
      }),
    });
  });

  await page.route('**/api/routines/week-ahead', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        status: 'provisioned',
      }),
    });
  });

  await page.route('**/api/routines/proactive', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        status: 'provisioned',
      }),
    });
  });
}

async function assertNoHorizontalOverflow(page: Page): Promise<void> {
  const overflow = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    innerWidth: window.innerWidth,
  }));
  expect(overflow.scrollWidth).toBeLessThanOrEqual(overflow.innerWidth);
}

test('connects cleanly, has zero native prompts, and navigates all 8 steps', async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  const diag = attachDiagnostics(page);
  await installApiMocks(page);

  await page.goto('/');
  await expect(page.locator('.status-pill')).toHaveText('Connected');
  await expect(page.getByRole('heading', { name: 'Settings & Connections' })).toBeVisible();

  // Zero native browser dialogs (window.prompt/alert/confirm).
  expect(diag.dialogs).toEqual([]);

  // Step 2 (Discord): jump from hub; Continue is disabled until channel resolves; once resolved, Continue advances to Step 3.
  await page.getByRole('button', { name: /Assistant & Discord/ }).click();
  await expect(page.getByRole('button', { name: '← Overview' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Finish Discord Setup' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Invite to Server ↗' })).toBeHidden();
  await expect(page.getByRole('button', { name: 'Continue →' })).toBeDisabled();
  await page.getByLabel('Default Discord Channel', { exact: true }).click();
  await page.getByRole('option', { name: '#aerial-dev' }).click();
  await expect(page.getByRole('heading', { name: 'Discord Connected' })).toBeVisible();
  await expect(page.getByText('#aerial-dev in Aerial Guild', { exact: true })).toBeVisible();
  await expect(page.getByText('Change default Discord channel')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Invite to Server ↗' })).toBeHidden();
  await page.getByRole('button', { name: 'Continue →' }).click();
  await expect(page.getByRole('heading', { name: 'Connect GitHub' })).toBeVisible();

  // Step 3 (Day-2 connected state) renders connected card with working Continue button and zero 403 calls.
  await page.getByRole('navigation', { name: 'Setup progress' }).getByRole('button', { name: /Repo/ }).click();
  await expect(page.getByRole('heading', { name: 'Connect GitHub' })).toBeVisible();
  await expect(page.getByText('GitHub Repository Connected')).toBeVisible();
  await expect(page.getByText('https://github.com/example/aerial-config.git')).toBeVisible();
  await page.getByRole('button', { name: /Continue/ }).click();
  await expect(page.getByRole('heading', { name: 'Choose Your AI Brain' })).toBeVisible();
  expect(diag.forbiddenApiCalls).toEqual([]);

  // Navigate across all 7 top-level progress steps and verify each renders cleanly without horizontal overflow.
  const progressNav = page.getByRole('navigation', { name: 'Setup progress' });
  await expect(progressNav.getByRole('button')).toHaveCount(7);
  const stepExpectations: Array<{ navLabel: RegExp; heading: string; stepNum: number }> = [
    { navLabel: /Welcome/, heading: "Hello\\. Let's set up your assistant\\.", stepNum: 1 },
    { navLabel: /Discord/, heading: 'Discord Connected', stepNum: 2 },
    { navLabel: /Repo/, heading: 'Connect GitHub', stepNum: 3 },
    { navLabel: /Engines/, heading: 'Choose Your AI Brain', stepNum: 4 },
    { navLabel: /Webhooks/, heading: 'Public Webhooks', stepNum: 5 },
    { navLabel: /Apps/, heading: 'Connect Your Apps', stepNum: 6 },
    { navLabel: /Ready/, heading: 'is live!', stepNum: 8 },
  ];

  for (const { navLabel, heading, stepNum } of stepExpectations) {
    await progressNav.getByRole('button', { name: navLabel }).click();
    await expect(page.getByRole('heading', { level: 1, name: new RegExp(heading, 'i') })).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`[?&]step=${stepNum}(?:&|$)`));
    await assertNoHorizontalOverflow(page);
  }

  // Selecting apps and entering Configure keeps the single Apps header step active and renders the sub-progress strip.
  await progressNav.getByRole('button', { name: /Apps/ }).click();
  await page.getByRole('button', { name: /Google Workspace/i }).click();
  await page.getByRole('button', { name: /Bluesky/i }).click();
  await page.getByRole('button', { name: /Connect 2 apps/i }).click();
  await expect(page.getByRole('heading', { name: 'Connect Google Workspace' })).toBeVisible();
  await expect(progressNav.getByRole('button', { name: /Apps/ })).toHaveAttribute('aria-current', 'step');
  await expect(page.getByRole('navigation', { name: 'Selected apps progress' })).toBeVisible();
  await page.getByRole('navigation', { name: 'Selected apps progress' }).getByRole('button', { name: /Bluesky/ }).click();
  await expect(page.getByRole('heading', { name: 'Connect Bluesky' })).toBeVisible();
  await assertNoHorizontalOverflow(page);

  // Reload persistence: ?step=4 survives reload, landing directly on Step 4.
  await progressNav.getByRole('button', { name: /Engines/ }).click();
  await expect(page).toHaveURL(/[?&]step=4(?:&|$)/);
  await page.reload();
  await expect(page.locator('.status-pill')).toHaveText('Connected');
  await expect(page.getByRole('heading', { name: 'Choose Your AI Brain' })).toBeVisible();
  await expect(page).toHaveURL(/[?&]step=4(?:&|$)/);

  // Light/dark theme toggle updates data-theme attribute.
  const initialTheme = await page.evaluate(() => document.documentElement.getAttribute('data-theme'));
  const toggleBtn = page.getByRole('button', { name: /Switch to (light|dark) theme/ });
  await toggleBtn.click();
  const nextTheme = await page.evaluate(() => document.documentElement.getAttribute('data-theme'));
  expect(nextTheme).not.toBe(initialTheme);
  expect(nextTheme === 'light' || nextTheme === 'dark').toBe(true);

  expect(diag.consoleErrors).toEqual([]);
  expect(diag.pageErrors).toEqual([]);
  expect(diag.failedAssets).toEqual([]);
});

test('mobile viewport (390x844) renders cleanly with zero horizontal overflow', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const diag = attachDiagnostics(page);
  await installApiMocks(page);

  await page.goto('/');
  await expect(page.locator('.status-pill')).toHaveText('Connected');
  await expect(page.getByRole('heading', { name: 'Settings & Connections' })).toBeVisible();
  await assertNoHorizontalOverflow(page);

  await page.getByRole('button', { name: /Remote Access/ }).click();
  await expect(page.getByRole('heading', { name: 'Public Webhooks' })).toBeVisible();
  await assertNoHorizontalOverflow(page);

  await page.getByRole('navigation', { name: 'Setup progress' }).getByRole('button', { name: /Repo/ }).click();
  await expect(page.getByText('GitHub Repository Connected')).toBeVisible();
  await assertNoHorizontalOverflow(page);

  expect(diag.consoleErrors).toEqual([]);
  expect(diag.pageErrors).toEqual([]);
  expect(diag.failedAssets).toEqual([]);
  expect(diag.forbiddenApiCalls).toEqual([]);
});
