import { createElement, useEffect, type ReactNode } from 'react';
import type { Decorator } from '@storybook/react-vite';
import type { StartpageConfigResponse, StartpageWidgetsResponse } from '../api/startpage';
import type {
  BuildDetailAPIResponse,
  BuildsAPIResponse,
  ClusterResponse,
  DeploymentStatus,
  DocketSearchAPIResponse,
  DocketStatusFilter,
  DocketTaskDTO,
  DocketTasksAPIResponse,
  EntityGraphAPIResponse,
  FactsAPIResponse,
  ScheduleRunsAPIResponse,
  SchedulesAPIResponse,
  VanadisBuildDTO,
} from '../api/types';
import { type DrawerState, type TabId, useConsoleStore } from '../store/store';
import { at, build, chunk, cron, fact, node, once, run, svc, task } from '../test/fixtures';

export type MockScenario = 'populated' | 'degraded' | 'empty' | 'error';

export interface ConsoleMockOptions {
  readonly scenario?: MockScenario;
  readonly initialTab?: TabId;
  readonly openDrawer?: Exclude<DrawerState, { kind: 'closed' }>;
  readonly seedStore?: boolean;
}

const ERROR_MESSAGE = 'Upstream service unavailable (mocked)';
const DEGRADED_REFRESH_ERROR = 'Widget refresh timed out (mocked)';

const POPULATED_DEPLOYMENTS: readonly DeploymentStatus[] = [
  {
    id: 'dep-console',
    service: 'console',
    repository: 'example/aerial',
    commit: 'a1b2c3d',
    commit_msg: 'feat(console): compose app pages in storybook',
    commit_time: at(11, 52),
    stage: 'swapping',
    progress: 85,
    steps: [
      { name: 'CI', icon: '🧪', status: 'completed' },
      { name: 'BUILD', icon: '🛠️', status: 'completed' },
      { name: 'PULL', icon: '⬇️', status: 'completed' },
      { name: 'SWAP', icon: '🔄', status: 'active' },
    ],
    matrix_jobs: [
      { name: 'console-ui', status: 'completed', conclusion: 'success', duration: '42s', type: 'ci' },
      { name: 'typecheck', status: 'completed', conclusion: 'success', duration: '18s', type: 'ci' },
      { name: 'aerial-console', status: 'active', type: 'container' },
    ],
    started_at: at(11, 55),
  },
  {
    id: 'dep-eri',
    service: 'eri',
    repository: 'example/aerial',
    commit: 'b2c3d4e',
    commit_msg: 'fix(eri): retry transient ingress errors',
    commit_time: at(10, 40),
    stage: 'live',
    progress: 100,
    steps: [
      { name: 'CI', icon: '🧪', status: 'completed' },
      { name: 'BUILD', icon: '🛠️', status: 'completed' },
      { name: 'PULL', icon: '⬇️', status: 'completed' },
      { name: 'SWAP', icon: '🔄', status: 'completed' },
    ],
    started_at: at(10, 42),
  },
];

const DEGRADED_DEPLOYMENTS: readonly DeploymentStatus[] = [
  {
    id: 'dep-vision',
    service: 'vision',
    repository: 'example/aerial',
    commit: 'd4e5f60',
    commit_msg: 'fix(vision): frame queue timeout',
    commit_time: at(11, 20),
    stage: 'failed',
    progress: 30,
    steps: [
      { name: 'CI', icon: '🧪', status: 'failed' },
      { name: 'BUILD', icon: '🛠️', status: 'pending' },
      { name: 'PULL', icon: '⬇️', status: 'pending' },
      { name: 'SWAP', icon: '🔄', status: 'pending' },
    ],
    started_at: at(11, 22),
  },
];

const POPULATED_STATUS: ClusterResponse = {
  system_time: at(12, 0),
  cluster_status: 'healthy',
  active_tasks_count: 3,
  configured_agents: ['aerial', 'scout'],
  active_tasks: [
    task('t1', {
      author_name: 'pilot',
      prompt: 'Draft the weekly infrastructure digest',
      summary: 'Synthesizing cluster metrics and open tasks',
      status: 'PROCESSING',
      trigger_type: 'discord',
      agent: 'aerial',
    }),
    task('t2', {
      author_name: 'scheduler',
      prompt: 'Check pending build pipelines for regressions',
      summary: 'Reviewing chunk status across active builds',
      status: 'PROCESSING',
      trigger_type: 'cron',
      retry_count: 1,
      agent: 'scout',
    }),
    task('t3', {
      author_name: 'pilot',
      prompt: 'Verify backup snapshots completed cleanly',
      summary: 'Queued for worker slot',
      status: 'PENDING',
      trigger_type: 'reminder',
      agent: 'aerial',
    }),
  ],
  services: [
    svc('aerial-eri', 'healthy', 86400),
    svc('aerial-haro', 'healthy', 72400),
    svc('aerial-coven', 'healthy', 64800),
    svc('aerial-vanadis', 'healthy', 54120),
    svc('aerial-synapse', 'healthy', 49300),
    svc('aerial-console', 'healthy', 18400),
    svc('aerial-postgres', 'healthy', 172800),
    svc('aerial-vision', 'healthy', 32100),
  ],
  deployments: POPULATED_DEPLOYMENTS,
  ongoing_deploy: 'dep-console',
  is_deploying: true,
};

const DEGRADED_STATUS: ClusterResponse = {
  system_time: at(12, 0),
  cluster_status: 'degraded',
  active_tasks_count: 2,
  configured_agents: ['aerial', 'scout'],
  active_tasks: [
    task('t-deg-1', {
      author_name: 'scheduler',
      prompt: 'Retry degraded vision health probe',
      summary: 'Waiting on backoff timer',
      status: 'PROCESSING',
      retry_count: 2,
      trigger_type: 'cron',
      agent: 'aerial',
    }),
    task('t-deg-2', {
      author_name: 'pilot',
      prompt: 'Investigate preview pod restart',
      summary: 'Queued behind retry slot',
      status: 'PENDING',
      trigger_type: 'discord',
      agent: 'scout',
    }),
  ],
  services: [
    svc('aerial-eri', 'healthy', 86400),
    svc('aerial-haro', 'healthy', 72400),
    svc('aerial-coven', 'degraded', 1200),
    svc('aerial-vision', 'down', 0),
    svc('aerial-console', 'healthy', 18400),
    svc('aerial-postgres', 'healthy', 172800),
  ],
  deployments: DEGRADED_DEPLOYMENTS,
  ongoing_deploy: '',
  is_deploying: false,
};

const EMPTY_STATUS: ClusterResponse = {
  system_time: at(12, 0),
  cluster_status: 'healthy',
  active_tasks_count: 0,
  configured_agents: ['aerial'],
  active_tasks: [],
  services: [],
  deployments: [],
  ongoing_deploy: '',
  is_deploying: false,
};

const POPULATED_SCHEDULES: SchedulesAPIResponse = {
  status: 'ok',
  system_time: at(12, 0),
  summary: {
    total_active: 4,
    cron_count: 3,
    one_shot_count: 1,
    total_runs_24h: 48,
    success_rate_24h: 97.9,
  },
  crons: [
    cron('digest', {
      title_prefix: 'Morning Cluster Digest',
      cron_expr: '0 8 * * *',
      cron_description: 'Every day at 8:00 AM',
      prompt: 'Summarize overnight service health and open build items.',
      next_run_at: at(14, 0),
      agent: 'aerial',
    }),
    cron('backup', {
      title_prefix: 'Snapshot Verification',
      cron_expr: '30 */6 * * *',
      cron_description: 'Every 6 hours',
      prompt: 'Check database backup freshness and replication lag.',
      next_run_at: at(12, 30),
      agent: 'scout',
    }),
    cron('cleanup', {
      title_prefix: 'Stale Preview Pruning',
      cron_expr: '0 3 * * 0',
      cron_description: 'Sundays at 3:00 AM',
      prompt: 'Remove expired preview bundles from storage.',
      next_run_at: at(19, 0),
      agent: 'aerial',
    }),
  ],
  one_shots: [
    once('check-rollout', {
      prompt: 'Verify composed Storybook preview rollout completes cleanly',
      run_at: at(12, 45),
      agent: 'aerial',
    }),
  ],
};

const DEGRADED_SCHEDULES: SchedulesAPIResponse = {
  status: 'ok',
  system_time: at(12, 0),
  summary: {
    total_active: 2,
    cron_count: 2,
    one_shot_count: 0,
    total_runs_24h: 24,
    success_rate_24h: 75.0,
  },
  crons: [
    cron('vision-probe', {
      title_prefix: 'Vision Health Probe',
      cron_expr: '*/5 * * * *',
      cron_description: 'Every 5 minutes',
      prompt: 'Verify camera ingestion pipeline responsiveness.',
      next_run_at: at(12, 5),
      agent: 'aerial',
    }),
    cron('sync-check', {
      title_prefix: 'Config Reconciliation Check',
      cron_expr: '0 * * * *',
      cron_description: 'Every hour',
      prompt: 'Inspect reconciliation status for stalled resources.',
      enabled: false,
      next_run_at: at(13, 0),
      agent: 'scout',
    }),
  ],
  one_shots: [],
};

const EMPTY_SCHEDULES: SchedulesAPIResponse = {
  status: 'ok',
  system_time: at(12, 0),
  summary: {
    total_active: 0,
    cron_count: 0,
    one_shot_count: 0,
    total_runs_24h: 0,
    success_rate_24h: 100,
  },
  crons: [],
  one_shots: [],
};

const POPULATED_RUNS: ScheduleRunsAPIResponse = {
  status: 'ok',
  total: 3,
  limit: 50,
  offset: 0,
  runs: [
    run('run-1', {
      schedule_id: 'digest',
      title: 'Morning Cluster Digest',
      prompt: 'Summarize overnight service health and open build items.',
      status: 'completed',
      started_at: at(8, 0),
      completed_at: at(8, 0, 18),
      duration_ms: 18_420,
      agent: 'aerial',
    }),
    run('run-2', {
      schedule_id: 'backup',
      title: 'Snapshot Verification',
      prompt: 'Check database backup freshness and replication lag.',
      status: 'running',
      started_at: at(11, 59),
      duration_ms: 4_120,
      agent: 'scout',
    }),
    run('run-3', {
      schedule_id: 'cleanup',
      title: 'Stale Preview Pruning',
      prompt: 'Remove expired preview bundles from storage.',
      status: 'completed',
      started_at: at(3, 0),
      completed_at: at(3, 0, 9),
      duration_ms: 9_150,
      agent: 'aerial',
    }),
  ],
};

const DEGRADED_RUNS: ScheduleRunsAPIResponse = {
  status: 'ok',
  total: 2,
  limit: 50,
  offset: 0,
  runs: [
    run('run-fail-1', {
      schedule_id: 'vision-probe',
      title: 'Vision Health Probe',
      prompt: 'Verify camera ingestion pipeline responsiveness.',
      status: 'failed',
      started_at: at(11, 55),
      completed_at: at(11, 55, 30),
      duration_ms: 30_000,
      error: 'probe timed out after 30s',
      agent: 'aerial',
    }),
    run('run-fail-2', {
      schedule_id: 'vision-probe',
      title: 'Vision Health Probe',
      prompt: 'Verify camera ingestion pipeline responsiveness.',
      status: 'failed',
      started_at: at(11, 50),
      completed_at: at(11, 50, 30),
      duration_ms: 30_000,
      error: 'connection refused',
      agent: 'aerial',
    }),
  ],
};

const EMPTY_RUNS: ScheduleRunsAPIResponse = {
  status: 'ok',
  total: 0,
  limit: 50,
  offset: 0,
  runs: [],
};

const POPULATED_FACTS: FactsAPIResponse = {
  status: 'ok',
  total: 4,
  limit: 100,
  offset: 0,
  facts: [
    {
      ...fact(101, 'Preview serves static Storybook bundles under /preview/storybook/ with default-src self CSP.', 8, at(11, 45)),
      agent: 'aerial',
    },
    {
      ...fact(102, 'App Storybooks build with base ./ so relative asset URLs resolve cleanly behind subpaths.', 6, at(11, 20)),
      agent: 'aerial',
    },
    {
      ...fact(103, 'Console and Setup Wizard enforce 95% Vitest coverage thresholds excluding stories and test helpers.', 4, at(10, 15)),
      agent: 'scout',
    },
    {
      ...fact(104, 'Database backups run every 6 hours and retain 14 days of point-in-time snapshots.', 3, at(9, 5)),
      agent: 'scout',
    },
  ],
};

const EMPTY_FACTS: FactsAPIResponse = {
  status: 'ok',
  total: 0,
  limit: 100,
  offset: 0,
  facts: [],
};

const POPULATED_GRAPH: EntityGraphAPIResponse = {
  status: 'ok',
  entities: [
    {
      id: 1,
      canonical_name: 'Console UI',
      kind: 'system',
      summary: 'Primary operations dashboard and Startpage bundle.',
      source_agent: 'aerial',
      aliases: ['console', 'startpage'],
      facts: [
        {
          id: 1,
          entity_id: 1,
          fact_id: 101,
          fact_text: 'Built with Vite, React 19, and Zustand v5.',
          source_thread_id: 'story-thread-1',
          created_at: at(10, 0),
          updated_at: at(11, 30),
        },
      ],
      updated_at: at(11, 30),
    },
    {
      id: 2,
      canonical_name: 'Preview Server',
      kind: 'system',
      summary: 'Static host for composed Storybook previews.',
      source_agent: 'aerial',
      aliases: ['preview'],
      facts: [
        {
          id: 2,
          entity_id: 2,
          fact_id: 102,
          fact_text: 'Enforces strict same-origin Content Security Policy.',
          source_thread_id: 'story-thread-1',
          created_at: at(10, 0),
          updated_at: at(11, 45),
        },
      ],
      updated_at: at(11, 45),
    },
    {
      id: 3,
      canonical_name: 'Design System',
      kind: 'project',
      summary: 'Shared @aerial/ui primitives and theme tokens.',
      source_agent: 'scout',
      aliases: ['@aerial/ui'],
      facts: [],
      updated_at: at(11, 0),
    },
  ],
  edges: [
    {
      id: 10,
      source_entity_id: 1,
      target_entity_id: 2,
      source_name: 'Console UI',
      target_name: 'Preview Server',
      relation: 'federated_into',
      notes: 'Hosted under /preview/storybook/console/',
      updated_at: at(11, 45),
    },
    {
      id: 11,
      source_entity_id: 1,
      target_entity_id: 3,
      source_name: 'Console UI',
      target_name: 'Design System',
      relation: 'depends_on',
      notes: 'Consumes shared tokens and components',
      updated_at: at(11, 0),
    },
  ],
};

const EMPTY_GRAPH: EntityGraphAPIResponse = {
  status: 'ok',
  entities: [],
  edges: [],
};

const BUILD_COMPOSITION: VanadisBuildDTO = build(
  'build-storybook-compose',
  'running',
  'Compose Real App Pages in Storybook',
  [
    chunk('chunk-1', 0, 'merged', {
      build_id: 'build-storybook-compose',
      repo: 'aerial',
      title: 'Add Storybook deps to app workspaces',
      pr_number: 4507,
      started_at: at(10, 0),
      completed_at: at(10, 12),
    }),
    chunk('chunk-2', 1, 'in_progress', {
      build_id: 'build-storybook-compose',
      repo: 'aerial',
      title: 'Add Console real page Storybook stories',
      depends_on: ['chunk-1'],
      started_at: at(10, 14),
    }),
    chunk('chunk-3', 2, 'pending', {
      build_id: 'build-storybook-compose',
      repo: 'aerial',
      title: 'Add Setup Wizard real page stories',
      depends_on: ['chunk-1'],
    }),
    chunk('chunk-4', 3, 'pending', {
      build_id: 'build-storybook-compose',
      repo: 'aerial',
      title: 'Compose app Storybooks in Preview',
      depends_on: ['chunk-2', 'chunk-3'],
    }),
  ],
  {
    objective: 'Federate co-located app Storybooks into @aerial/ui Preview.',
    total_chunks: 4,
    completed_chunks: 1,
    running_chunks: 1,
    pending_chunks: 2,
    failed_chunks: 0,
    agent: 'aerial',
  },
);

const BUILD_TOKEN_CLEANUP: VanadisBuildDTO = build(
  'build-theme-tokens',
  'queued',
  'Tighten light mode contrast tokens',
  [
    chunk('tok-1', 0, 'pending', {
      build_id: 'build-theme-tokens',
      repo: 'aerial',
      title: 'Audit badge contrast pairs',
    }),
  ],
  {
    objective: 'Verify WCAG AA contrast ratios across semantic status pills.',
    total_chunks: 1,
    completed_chunks: 0,
    running_chunks: 0,
    pending_chunks: 1,
    failed_chunks: 0,
    agent: 'scout',
  },
);

const BUILD_DEPLOY_FIX: VanadisBuildDTO = build(
  'build-probe-fix',
  'failed',
  'Stabilize vision frame queue probe',
  [
    chunk('probe-1', 0, 'failed', {
      build_id: 'build-probe-fix',
      repo: 'aerial',
      title: 'Adjust probe timeout handling',
      started_at: at(9, 10),
      completed_at: at(9, 18),
    }),
  ],
  {
    objective: 'Resolve intermittent probe timeouts under peak ingestion.',
    total_chunks: 1,
    completed_chunks: 0,
    running_chunks: 0,
    pending_chunks: 0,
    failed_chunks: 1,
    agent: 'aerial',
  },
);

const POPULATED_BUILDS: BuildsAPIResponse = {
  status: 'ok',
  total: 3,
  running_count: 1,
  queued_count: 1,
  completed_count: 1,
  builds: [BUILD_COMPOSITION, BUILD_TOKEN_CLEANUP, BUILD_DEPLOY_FIX],
};

const DEGRADED_BUILDS: BuildsAPIResponse = {
  status: 'degraded',
  error: 'Vanadis sync lagging behind primary replica',
  total: 2,
  running_count: 0,
  queued_count: 1,
  completed_count: 1,
  builds: [BUILD_DEPLOY_FIX, BUILD_TOKEN_CLEANUP],
};

const EMPTY_BUILDS: BuildsAPIResponse = {
  status: 'ok',
  total: 0,
  running_count: 0,
  queued_count: 0,
  completed_count: 0,
  builds: [],
};

const DOCKET_SUMMARIES = [
  node(201, 'open', { title: 'Compose real app pages into Storybook', blocks: [204] }),
  node(202, 'open', { title: 'Verify subpath asset resolution in Preview' }),
  node(204, 'open', { title: 'Audit light-mode contrast on dashboard pills', blocked_by: [201] }),
  node(198, 'completed', { title: 'Publish Popover primitive to @aerial/ui' }),
];

const DOCKET_DETAILS: Readonly<Record<number, DocketTaskDTO>> = {
  201: {
    id: 201,
    title: 'Compose real app pages into Storybook',
    status: 'open',
    description: 'Build standalone Storybooks for Console and Setup Wizard with relative `base: "./"` assets.',
    created_at: at(9, 0),
    updated_at: at(11, 45),
    blocks: [node(204, 'open', { title: 'Audit light-mode contrast on dashboard pills' })],
    comments: [
      {
        id: 1,
        author: 'aerial',
        comment: 'Workspace dependencies merged in Chunk 1; authoring Console stories next.',
        created_at: at(11, 30),
      },
    ],
  },
  202: {
    id: 202,
    title: 'Verify subpath asset resolution in Preview',
    status: 'open',
    description: 'Confirm CSS, JS, and iframe assets load cleanly beneath `/preview/storybook/console/`.',
    created_at: at(9, 30),
    updated_at: at(11, 15),
  },
  204: {
    id: 204,
    title: 'Audit light-mode contrast on dashboard pills',
    status: 'open',
    description: 'Check composited contrast ratios for status pills in both themes.',
    created_at: at(10, 0),
    updated_at: at(11, 0),
    blocked_by: [node(201, 'open', { title: 'Compose real app pages into Storybook' })],
  },
  198: {
    id: 198,
    title: 'Publish Popover primitive to @aerial/ui',
    status: 'completed',
    description: 'Added anchored Popover with portal support and unit tests.',
    created_at: at(7, 0),
    updated_at: at(9, 0),
    closed_at: at(9, 0),
  },
};

export const STARTPAGE_CONFIG_POPULATED: StartpageConfigResponse = {
  title: 'Aerial Home',
  weather_enabled: true,
  groups: [
    {
      name: 'Live Telemetry',
      order: 1,
      columns: 3,
      items: [
        {
          id: 'sp-console',
          name: 'Aerial Console',
          href: '/console/',
          icon: 'console',
          description: 'Cluster status, schedules, memory, and builds',
          has_health: true,
          widget_type: 'json_api',
          refresh_seconds: 30,
        },
        {
          id: 'sp-home',
          name: 'Home Automation',
          href: 'https://ha.example.test',
          icon: 'home',
          description: 'Rooms, climate, and scenes',
          has_health: true,
          widget_type: 'homeassistant',
          refresh_seconds: 30,
        },
        {
          id: 'sp-metrics',
          name: 'Cluster Feed',
          href: 'https://metrics.example.test',
          icon: 'metrics',
          description: 'Custom summary feed',
          has_health: true,
          widget_type: 'glance_custom_api',
          refresh_seconds: 60,
        },
      ],
    },
    {
      name: 'Quick Launch',
      order: 2,
      columns: 4,
      items: [
        {
          id: 'sp-docs',
          name: 'Documentation',
          href: '/docs/',
          icon: 'docs',
          description: 'Architecture guides and runbooks',
          has_health: true,
        },
        {
          id: 'sp-preview',
          name: 'UI Preview',
          href: '/preview/storybook/',
          icon: 'layers',
          description: 'Composed Storybook workbench',
          has_health: true,
        },
        {
          id: 'sp-status',
          name: 'Status Board',
          href: 'https://status.example.test',
          icon: 'pulse',
          description: 'Uptime probes and alerts',
          has_health: true,
        },
        {
          id: 'sp-git',
          name: 'Source Control',
          href: 'https://github.com/example/aerial',
          icon: 'git',
          description: 'Repositories and pull requests',
          has_health: false,
        },
      ],
    },
  ],
  bookmarks: [
    {
      name: 'Workspace',
      order: 1,
      items: [
        { name: 'Console', href: '/console/', icon: 'console', description: 'Operations console' },
        { name: 'Storybook', href: '/preview/storybook/', icon: 'docs', description: 'Design system preview' },
        { name: 'Status', href: 'https://status.example.test', abbr: 'ST', description: 'Endpoint checks' },
      ],
    },
    {
      name: 'Reference',
      order: 2,
      items: [
        { name: 'Runbooks', href: '/docs/runbooks/', icon: 'docs' },
        { name: 'API Notes', href: '/docs/api/' },
      ],
    },
  ],
};

export const STARTPAGE_WIDGETS_POPULATED: StartpageWidgetsResponse = {
  fetched_at: at(12, 0),
  weather: {
    status: 'ok',
    temperature: 64,
    apparent_temperature: 63,
    temp_high: 70,
    temp_low: 52,
    wind_speed: 8,
    weather_code: 1,
    condition: 'Partly cloudy',
    units: 'imperial',
  },
  health: {
    'sp-console': { status: 'up', status_code: 200, latency_ms: 14 },
    'sp-home': { status: 'up', status_code: 200, latency_ms: 28 },
    'sp-metrics': { status: 'up', status_code: 200, latency_ms: 19 },
    'sp-docs': { status: 'up', status_code: 200, latency_ms: 9 },
    'sp-preview': { status: 'up', status_code: 200, latency_ms: 11 },
    'sp-status': { status: 'up', status_code: 200, latency_ms: 22 },
  },
  widgets: {
    'sp-console': {
      type: 'json_api',
      status: 'ok',
      rows: [
        { label: 'Services', value: '8/8 healthy', tone: 'ok' },
        { label: 'Active turns', value: '3', tone: 'info' },
        { label: 'Builds', value: '1 running', tone: 'accent' },
        { label: 'Schedules', value: '4 active', tone: 'ok' },
      ],
    },
    'sp-home': {
      type: 'homeassistant',
      status: 'ok',
      rows: [
        { label: 'Living Room', value: '69°F', tone: 'ok' },
        { label: 'Front Door', value: 'Locked', tone: 'ok' },
        { label: 'Solar', value: '3.4 kW', tone: 'accent' },
        { label: 'Battery', value: '88%', tone: 'info' },
      ],
    },
    'sp-metrics': {
      type: 'glance_custom_api',
      status: 'ok',
      html: '<ul class="list list-gap-4"><li class="flex items-center justify-between"><span class="size-h5 color-highlight text-truncate">Node Alpha</span><span class="color-positive">24% CPU</span></li><li class="flex items-center justify-between"><span class="size-h5 color-highlight text-truncate">Node Beta</span><span class="color-positive">31% CPU</span></li></ul>',
    },
  },
};

export const STARTPAGE_WIDGETS_DEGRADED: StartpageWidgetsResponse = {
  fetched_at: at(11, 58),
  weather: {
    status: 'error',
    error: 'Weather unavailable',
    temperature: 0,
    apparent_temperature: 0,
    temp_high: 0,
    temp_low: 0,
    wind_speed: 0,
    weather_code: 0,
    condition: '',
    units: 'imperial',
  },
  health: {
    'sp-console': { status: 'up', status_code: 200, latency_ms: 19 },
    'sp-home': { status: 'down', status_code: 503, latency_ms: 215, error: 'upstream unreachable' },
    'sp-metrics': { status: 'degraded', status_code: 200, latency_ms: 480 },
    'sp-docs': { status: 'up', status_code: 200, latency_ms: 12 },
    'sp-preview': { status: 'up', status_code: 200, latency_ms: 16 },
    'sp-status': { status: 'down', status_code: 502, latency_ms: 340, error: 'bad gateway' },
  },
  widgets: {
    'sp-console': {
      type: 'json_api',
      status: 'ok',
      rows: [
        { label: 'Services', value: '4/6 healthy', tone: 'warn' },
        { label: 'Active turns', value: '2', tone: 'info' },
      ],
    },
    'sp-home': {
      type: 'homeassistant',
      status: 'error',
      error: 'Authentication token expired',
    },
    'sp-metrics': {
      type: 'glance_custom_api',
      status: 'ok',
      html: '<ul class="list list-gap-4"><li class="flex items-center justify-between"><span class="size-h5 color-highlight text-truncate">Node Alpha</span><span class="color-warning">84% CPU</span></li></ul>',
    },
  },
};

export const STARTPAGE_CONFIG_EMPTY: StartpageConfigResponse = {
  title: 'Aerial Home',
  weather_enabled: false,
  groups: [],
  bookmarks: [],
};

export const STARTPAGE_WIDGETS_EMPTY: StartpageWidgetsResponse = {
  fetched_at: at(12, 0),
  health: {},
  widgets: {},
};

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'content-type': 'application/json' },
  });
}

function stripConsolePrefix(pathname: string): string {
  return pathname.startsWith('/console/api/') ? pathname.slice('/console'.length) : pathname;
}

function filterItemsByAgent<T extends { readonly agent?: string }>(
  items: readonly T[],
  agent: string | null,
): readonly T[] {
  if (agent === null || agent === '' || agent === 'all') return items;
  return items.filter((item) => (item.agent ?? 'aerial') === agent);
}

function filterDocketByStatus(status: DocketStatusFilter) {
  if (status === 'all') return DOCKET_SUMMARIES;
  return DOCKET_SUMMARIES.filter((item) => item.status === status);
}

function parseDocketStatus(raw: string | null): DocketStatusFilter {
  if (raw === 'completed' || raw === 'wont_do' || raw === 'all') return raw;
  return 'open';
}

function getStatusFixture(scenario: MockScenario): ClusterResponse {
  if (scenario === 'degraded') return DEGRADED_STATUS;
  if (scenario === 'empty') return EMPTY_STATUS;
  return POPULATED_STATUS;
}

function getSchedulesFixture(scenario: MockScenario): SchedulesAPIResponse {
  if (scenario === 'degraded') return DEGRADED_SCHEDULES;
  if (scenario === 'empty') return EMPTY_SCHEDULES;
  return POPULATED_SCHEDULES;
}

function getRunsFixture(scenario: MockScenario): ScheduleRunsAPIResponse {
  if (scenario === 'degraded') return DEGRADED_RUNS;
  if (scenario === 'empty') return EMPTY_RUNS;
  return POPULATED_RUNS;
}

function getFactsFixture(scenario: MockScenario): FactsAPIResponse {
  if (scenario === 'empty') return EMPTY_FACTS;
  return POPULATED_FACTS;
}

function getGraphFixture(scenario: MockScenario): EntityGraphAPIResponse {
  if (scenario === 'empty') return EMPTY_GRAPH;
  return POPULATED_GRAPH;
}

function getBuildsFixture(scenario: MockScenario): BuildsAPIResponse {
  if (scenario === 'degraded') return DEGRADED_BUILDS;
  if (scenario === 'empty') return EMPTY_BUILDS;
  return POPULATED_BUILDS;
}

function getStartpageConfigFixture(scenario: MockScenario): StartpageConfigResponse {
  if (scenario === 'empty') return STARTPAGE_CONFIG_EMPTY;
  return STARTPAGE_CONFIG_POPULATED;
}

function getStartpageWidgetsFixture(scenario: MockScenario): StartpageWidgetsResponse {
  if (scenario === 'degraded') return STARTPAGE_WIDGETS_DEGRADED;
  if (scenario === 'empty') return STARTPAGE_WIDGETS_EMPTY;
  return STARTPAGE_WIDGETS_POPULATED;
}

function buildMockResponse(scenario: MockScenario, url: URL): Response {
  const apiPath = stripConsolePrefix(url.pathname);
  const agent = url.searchParams.get('agent');

  if (scenario === 'error') {
    return jsonResponse(503, { status: 'error', error: ERROR_MESSAGE });
  }

  if (apiPath === '/api/status') {
    const base = getStatusFixture(scenario);
    const activeTasks = filterItemsByAgent(base.active_tasks, agent);
    return jsonResponse(200, {
      ...base,
      active_tasks: activeTasks,
      active_tasks_count: activeTasks.length,
    });
  }

  if (apiPath === '/api/schedules') {
    const base = getSchedulesFixture(scenario);
    const crons = filterItemsByAgent(base.crons, agent);
    const oneShots = filterItemsByAgent(base.one_shots, agent);
    return jsonResponse(200, {
      ...base,
      crons,
      one_shots: oneShots,
      summary: {
        ...base.summary,
        cron_count: crons.length,
        one_shot_count: oneShots.length,
        total_active: crons.filter((item) => item.enabled).length + oneShots.length,
      },
    });
  }

  if (apiPath === '/api/schedules/runs') {
    const base = getRunsFixture(scenario);
    const runs = filterItemsByAgent(base.runs, agent);
    return jsonResponse(200, {
      ...base,
      runs,
      total: runs.length,
    });
  }

  if (apiPath === '/api/facts') {
    const base = getFactsFixture(scenario);
    const facts = filterItemsByAgent(base.facts, agent);
    const limitParam = url.searchParams.get('limit');
    const limit = limitParam !== null ? Math.max(0, Number(limitParam) || 0) : base.limit;
    return jsonResponse(200, {
      ...base,
      facts: limit > 0 && limit < facts.length ? facts.slice(0, limit) : facts,
      total: facts.length,
      limit,
    });
  }

  if (apiPath === '/api/entities/graph') {
    return jsonResponse(200, getGraphFixture(scenario));
  }

  if (apiPath === '/api/builds') {
    const base = getBuildsFixture(scenario);
    const builds = filterItemsByAgent(base.builds, agent);
    return jsonResponse(200, {
      ...base,
      builds,
      total: builds.length,
    });
  }

  if (apiPath.startsWith('/api/builds/')) {
    const id = decodeURIComponent(apiPath.slice('/api/builds/'.length));
    const found = getBuildsFixture(scenario).builds.find((entry) => entry.id === id);
    if (found === undefined) {
      return jsonResponse(404, { status: 'error', error: `Build ${id} not found` });
    }
    const detail: BuildDetailAPIResponse = {
      status: 'ok',
      build: found,
      entry: found,
      chunks: found.chunks ?? [],
    };
    return jsonResponse(200, detail);
  }

  if (apiPath === '/api/docket/tasks') {
    const status = parseDocketStatus(url.searchParams.get('status'));
    const body: DocketTasksAPIResponse = {
      status: 'ok',
      tasks: scenario === 'empty' ? [] : filterDocketByStatus(status),
    };
    return jsonResponse(200, body);
  }

  if (apiPath === '/api/docket/search') {
    const status = parseDocketStatus(url.searchParams.get('status'));
    const q = (url.searchParams.get('q') ?? '').trim().toLowerCase();
    const matches =
      scenario === 'empty'
        ? []
        : filterDocketByStatus(status)
            .filter((item) => q === '' || item.title.toLowerCase().includes(q))
            .map((item, idx) => ({
              id: item.id,
              title: item.title,
              status: item.status,
              ...(item.parent_id !== undefined ? { parent_id: item.parent_id } : {}),
              score: Math.max(0.5, 0.95 - idx * 0.08),
            }));
    const body: DocketSearchAPIResponse = {
      status: 'ok',
      results: matches,
    };
    return jsonResponse(200, body);
  }

  if (apiPath.startsWith('/api/docket/tasks/')) {
    const id = Number(apiPath.slice('/api/docket/tasks/'.length));
    const taskDetail = scenario === 'empty' ? undefined : DOCKET_DETAILS[id];
    if (taskDetail === undefined) {
      return jsonResponse(404, { status: 'error', error: 'Task not found' });
    }
    return jsonResponse(200, { status: 'ok', task: taskDetail });
  }

  if (apiPath === '/api/startpage') {
    return jsonResponse(200, getStartpageConfigFixture(scenario));
  }

  if (apiPath === '/api/startpage/widgets') {
    if (scenario === 'degraded') {
      return jsonResponse(503, { status: 'error', error: DEGRADED_REFRESH_ERROR });
    }
    return jsonResponse(200, getStartpageWidgetsFixture(scenario));
  }

  return jsonResponse(404, { status: 'error', error: `No mock fixture for ${apiPath}` });
}

export function seedConsoleScenario(scenario: MockScenario, options: ConsoleMockOptions = {}): void {
  useConsoleStore.setState(useConsoleStore.getInitialState(), true);
  const store = useConsoleStore.getState();

  if (options.initialTab !== undefined) {
    store.setActiveTab(options.initialTab);
    const hash = `#${options.initialTab}`;
    if (window.location.hash !== hash) {
      window.history.replaceState(null, '', hash);
    }
  }

  if (scenario === 'error') {
    store.failCluster(ERROR_MESSAGE);
    store.failSchedules(ERROR_MESSAGE);
    store.failScheduleRuns(ERROR_MESSAGE);
    store.failFacts(ERROR_MESSAGE);
    store.failEntityGraph(ERROR_MESSAGE);
    store.failBuilds(ERROR_MESSAGE);
    store.failDocketTasks(ERROR_MESSAGE);
    store.failStartpageConfig(ERROR_MESSAGE);
    store.failStartpageWidgets(ERROR_MESSAGE);
    return;
  }

  store.setCluster(structuredClone(getStatusFixture(scenario)));
  store.setSchedules(structuredClone(getSchedulesFixture(scenario)));
  store.setScheduleRuns(structuredClone(getRunsFixture(scenario)));
  store.setFacts(structuredClone(getFactsFixture(scenario)));
  store.setEntityGraph(structuredClone(getGraphFixture(scenario)));
  store.setBuilds(structuredClone(getBuildsFixture(scenario)));
  store.setDocketTasks({
    status: 'ok',
    tasks: scenario === 'empty' ? [] : filterDocketByStatus('open'),
  });
  store.setStartpageConfig(structuredClone(getStartpageConfigFixture(scenario)));
  store.setStartpageWidgets(structuredClone(getStartpageWidgetsFixture(scenario)));

  if (scenario === 'degraded') {
    store.failStartpageWidgets(DEGRADED_REFRESH_ERROR);
  }

  if (options.openDrawer !== undefined) {
    store.openDrawer(options.openDrawer);
  }
}

let originalFetch: typeof window.fetch | null = null;
let activeHandler: ((input: RequestInfo | URL, init?: RequestInit) => Promise<Response>) | null = null;
let activeToken = 0;

function readRequestUrl(input: RequestInfo | URL): string {
  if (typeof input === 'string') return input;
  if (input instanceof URL) return input.href;
  return input.url;
}

/**
 * Installs a deterministic in-memory `window.fetch` interceptor for `/api/*` requests and blocks
 * outbound cross-origin fetches. Uses a monotonically increasing token so React StrictMode and
 * side-by-side dual-theme panes never prematurely restore over a newer story's handler.
 */
export function installConsoleMockFetch(scenario: MockScenario): () => void {
  if (originalFetch === null) {
    originalFetch = window.fetch.bind(window);
  }
  const baseFetch = originalFetch;
  const token = ++activeToken;

  activeHandler = async (input, init) => {
    const rawUrl = readRequestUrl(input);
    let parsed: URL;
    try {
      parsed = new URL(rawUrl, window.location.origin);
    } catch {
      return jsonResponse(400, { status: 'error', error: `Invalid request URL: ${rawUrl}` });
    }

    const isApi = parsed.pathname.startsWith('/api/') || parsed.pathname.startsWith('/console/api/');
    if (isApi) {
      if (init?.signal?.aborted) {
        return Promise.reject(new DOMException('The operation was aborted.', 'AbortError'));
      }
      return buildMockResponse(scenario, parsed);
    }

    if (parsed.origin !== window.location.origin) {
      return jsonResponse(502, { status: 'error', error: 'External network requests are disabled in Storybook' });
    }

    return baseFetch(input, init);
  };

  window.fetch = (input: RequestInfo | URL, init?: RequestInit) => {
    if (activeHandler !== null) {
      return activeHandler(input, init);
    }
    return baseFetch(input, init);
  };

  return () => {
    if (activeToken === token && originalFetch !== null) {
      activeHandler = null;
      window.fetch = originalFetch;
    }
  };
}

interface MockBoundaryProps {
  readonly scenario: MockScenario;
  readonly children?: ReactNode;
}

function MockFetchBoundary({ scenario, children }: MockBoundaryProps) {
  useEffect(() => installConsoleMockFetch(scenario), [scenario]);
  return children ?? null;
}

let lastSeedKey: string | null = null;

/**
 * Storybook decorator that synchronously installs the in-memory fetch interceptor and seeds the
 * Console Zustand store before the story renders, avoiding real network requests on first mount.
 */
export function withConsoleMock(options: ConsoleMockOptions = {}): Decorator {
  const scenario: MockScenario = options.scenario ?? 'populated';
  const seedStore = options.seedStore ?? true;

  return (Story, context) => {
    installConsoleMockFetch(scenario);

    const drawerKey = options.openDrawer === undefined ? '' : JSON.stringify(options.openDrawer);
    const seedKey = `${context.id}|${scenario}|${options.initialTab ?? ''}|${drawerKey}|${String(seedStore)}`;
    if (seedStore && lastSeedKey !== seedKey) {
      lastSeedKey = seedKey;
      seedConsoleScenario(scenario, options);
    }

    return createElement(
      MockFetchBoundary,
      { scenario },
      createElement(Story, { key: context.id }),
    );
  };
}
