import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler, type ProfilerOnRenderCallback } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { BuildsAPIResponse, ClusterResponse, DeploymentStatus, SchedulesAPIResponse, ServiceStatus, VanadisChunkDTO } from '../../api/types';
import { useConsoleStore } from '../../store/store';
import { Deployments, DeployBadge } from './Deployments';
import { openServiceDrawer } from './openService';
import { ServiceDiagnostics } from './ServiceDiagnostics';
import { HealthyCount, ServiceCard, ServicesGrid } from './ServicesGrid';
import TelemetryView, {
  ActiveBuildsKpiCard,
  ActiveSchedulesKpiCard,
  ActiveTurnsKpiCard,
  OverviewBuildsSection,
  OverviewSchedulesSection,
  PermetKpiCard,
} from './TelemetryView';
import { type FetchMock, json, pending, stubFetch } from '../../test/fetch';
import { build, chunk, svc, task } from '../../test/fixtures';

const SERVICES: readonly ServiceStatus[] = [
  svc('aerial-eri', 'healthy', 3600),
  svc('aerial-vision', 'degraded', 43871),
  svc('aerial-kernel-mcp', 'down', 0),
  svc('aerial-console', 'healthy', 125),
];

const DEPLOYS: readonly DeploymentStatus[] = [
  {
    id: 'dep-console',
    service: 'console',
    repository: 'acme/aerial',
    commit: 'a1b2c3d',
    commit_msg: 'feat: shell',
    stage: 'swapping',
    progress: 90,
    steps: [
      { name: 'CI Build & GHCR', icon: '⚙️', status: 'completed' },
      { name: 'Container Swap', icon: '🔄', status: 'active' },
    ],
    matrix_jobs: [
      { name: 'lint', status: 'completed', type: 'ci', duration: '31s' },
      { name: 'aerial-console', status: 'active', type: 'container' },
    ],
    started_at: '2026-11-08T11:57:00Z',
  },
  { id: 'dep-eri', service: 'eri', commit: 'b2c3d4e', commit_msg: 'fix(eri): retry', stage: 'live', progress: 100, steps: null, started_at: '2026-11-08T11:00:00Z' },
  { id: 'dep-coven', service: 'coven', commit: 'd4e5f60', stage: 'failed', progress: 30, steps: null, started_at: '2026-11-08T11:30:00Z' },
];

const cluster = (over: Partial<ClusterResponse> = {}): ClusterResponse => ({
  system_time: '2026-11-08T12:00:00Z',
  cluster_status: 'degraded',
  active_tasks_count: 0,
  active_tasks: [],
  services: SERVICES,
  deployments: DEPLOYS,
  ongoing_deploy: '',
  is_deploying: true,
  ...over,
});

const seed = (data: ClusterResponse): void => act(() => useConsoleStore.getState().setCluster(data));

let fetchMock: FetchMock;

beforeEach(() => {
  useConsoleStore.setState(useConsoleStore.getInitialState(), true);
  fetchMock = stubFetch();
  vi.useFakeTimers({ now: Date.parse('2026-11-08T12:00:00Z'), toFake: ['setInterval', 'clearInterval', 'Date'] });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('ServiceCard states', () => {
  it.each([
    { name: 'aerial-eri', wantDot: 'ok', wantStatus: undefined, wantText: undefined, wantUptime: '1h 0m' },
    { name: 'aerial-vision', wantDot: 'warn', wantStatus: 'degraded', wantText: 'DEGRADED', wantUptime: '12h 11m' },
    { name: 'aerial-kernel-mcp', wantDot: 'danger', wantStatus: 'down', wantText: 'DOWN', wantUptime: '0s' },
    { name: 'aerial-console', wantDot: 'ok', wantStatus: undefined, wantText: undefined, wantUptime: '2m 5s' },
  ])('$name renders badge $wantText', ({ name, wantDot, wantStatus, wantText, wantUptime }) => {
    render(<ServicesGrid />);
    seed(cluster());
    const card = screen.getByRole('button', { name: `${name}: ${wantStatus ?? 'healthy'}, uptime ${wantUptime}, open diagnostics` });
    expect(card.querySelector('.title')?.textContent).toBe(name);
    expect(card.querySelector('[aria-hidden="true"][data-tone]')?.getAttribute('data-tone')).toBe(wantDot);
    const badge = card.querySelector('[data-status]');
    expect([badge?.getAttribute('data-status') ?? undefined, badge?.textContent]).toEqual([wantStatus, wantText]);
    expect(within(card).getByText(wantUptime)).toBeTruthy();
  });
});

describe('ServicesGrid and HealthyCount', () => {
  it.each([
    { name: 'before the first poll', data: null, wantCards: 0, wantCount: '0 / 0 HEALTHY' },
    { name: 'fixture snapshot', data: cluster(), wantCards: 4, wantCount: '2 / 4' },
    { name: 'snapshot without services', data: cluster({ services: [] }), wantCards: 0, wantCount: '0 / 0' },
  ])('$name', ({ data, wantCards, wantCount }) => {
    const { container } = render(
      <>
        <HealthyCount />
        <ServicesGrid />
      </>,
    );
    if (data !== null) seed(data);
    expect(container.querySelectorAll('.service-card')).toHaveLength(wantCards);
    expect(container.querySelector('#active-count')?.textContent).toBe(wantCount);
    expect(container.querySelector('#active-count')?.getAttribute('aria-label')).toBe(
      wantCount.toLowerCase().includes('healthy') ? wantCount : `${wantCount} healthy`,
    );
  });

  it('shows empty state when cluster snapshot loads with zero services', () => {
    render(<ServicesGrid />);
    seed(cluster({ services: [] }));
    expect(screen.getByText('No cluster services reported')).toBeTruthy();
  });
});

describe('service card render isolation', () => {
  const vision = SERVICES[1] as ServiceStatus;
  it.each([
    { name: 'identical payload re-renders no card', next: cluster(), want: {} },
    {
      name: 'one changed service re-renders exactly that card',
      next: cluster({ services: SERVICES.map((s) => (s.name === 'aerial-vision' ? { ...vision, status: 'healthy' } : s)) }),
      want: { 'aerial-vision': 1 },
    },
    {
      name: 'a deployment change re-renders no card',
      next: cluster({ deployments: DEPLOYS.slice(1) }),
      want: {},
    },
  ])('$name', ({ next, want }) => {
    seed(cluster());
    const renders: Record<string, number> = {};
    const onRender: ProfilerOnRenderCallback = (id, phase) => {
      if (phase !== 'mount') renders[id] = (renders[id] ?? 0) + 1;
    };
    render(
      <>
        {SERVICES.map((s) => (
          <Profiler key={s.name} id={s.name} onRender={onRender}>
            <ServiceCard name={s.name} />
          </Profiler>
        ))}
      </>,
    );
    seed(structuredClone(next));
    expect(renders).toEqual(want);
  });

  it('an identical poll commits nothing anywhere in the telemetry view', () => {
    seed(cluster());
    let commits = 0;
    render(
      <Profiler id="telemetry" onRender={() => commits++}>
        <TelemetryView />
      </Profiler>,
    );
    commits = 0;
    seed(structuredClone(cluster()));
    expect(commits).toBe(0);
  });
});

describe('opening the service drawer', () => {
  it('card click opens the service drawer', () => {
    render(<ServicesGrid />);
    seed(cluster());
    const card = screen.getByRole('button', { name: 'aerial-vision: degraded, uptime 12h 11m, open diagnostics' });
    expect(card.tagName).toBe('BUTTON');
    expect(card.getAttribute('type')).toBe('button');
    act(() => {
      fireEvent.click(card);
    });
    expect(useConsoleStore.getState().drawer).toEqual({ kind: 'service', name: 'aerial-vision' });
  });

  it.each([
    { query: 'vision', want: { kind: 'service', name: 'aerial-vision' } },
    { query: 'AERIAL-KERNEL-MCP', want: { kind: 'service', name: 'aerial-kernel-mcp' } },
    { query: 'lint', want: { kind: 'closed' } },
  ])('openServiceDrawer($query)', ({ query, want }) => {
    seed(cluster());
    openServiceDrawer(query);
    expect(useConsoleStore.getState().drawer).toEqual(want);
  });
});

describe('ServiceDiagnostics', () => {
  it.each([
    {
      name: 'degraded service',
      target: 'aerial-vision',
      want: ['aerial-vision', 'DEGRADED', '12h 11m', 'aerial-net:internal (Docker Bridge)'],
      wantHealthClass: 'val text-danger',
      wantLog: '> Service node aerial-vision initialized via Docker Supervisor.',
    },
    {
      name: 'healthy service',
      target: 'aerial-eri',
      want: ['aerial-eri', 'HEALTHY', '1h 0m', 'aerial-net:internal (Docker Bridge)'],
      wantHealthClass: 'val text-ok',
      wantLog: '> Service node aerial-eri initialized via Docker Supervisor.',
    },
  ])('$name', ({ target, want, wantHealthClass, wantLog }) => {
    seed(cluster());
    const { container } = render(<ServiceDiagnostics target={{ name: target }} />);
    expect(container.querySelector('dl.diag-grid')).not.toBeNull();
    expect(container.querySelectorAll('dl.diag-grid dt')).toHaveLength(4);
    expect(container.querySelectorAll('dl.diag-grid dd')).toHaveLength(4);
    expect([...container.querySelectorAll('.diag-item .lbl')].map((e) => e.textContent)).toEqual([
      'SERVICE NAME',
      'HEALTH STATUS',
      'UPTIME CONTEXT',
      'DISCOVERY NODE',
    ]);
    expect([...container.querySelectorAll('.diag-item .val')].map((e) => e.textContent)).toEqual(want);
    const healthVal = container.querySelectorAll('.diag-item .val')[1];
    expect(wantHealthClass.split(' ').every((cls) => healthVal?.classList.contains(cls))).toBe(true);
    expect([...container.querySelectorAll('.console-box code > span')].map((e) => e.textContent)).toEqual([
      '[TELEMETRY LOG STREAM]',
      wantLog,
      '> Healthcheck ping: 200 OK (latency < 2ms)',
      '> Permet link established. Memory footprint nominal.',
    ]);
  });

  it('renders nothing for a service that left the snapshot', () => {
    seed(cluster());
    const { container } = render(<ServiceDiagnostics target={{ name: 'aerial-gone' }} />);
    expect(container.innerHTML).toBe('');
  });
});

describe('Deployments', () => {
  it.each([
    { name: 'before the first poll', data: null, wantBadge: 'IN SYNC', wantFull: 0, wantCompact: 0, wantIdle: 0 },
    { name: 'no deployments', data: cluster({ deployments: [] }), wantBadge: 'SYSTEM IN SYNC', wantFull: 0, wantCompact: 0, wantIdle: 1 },
    { name: 'fixture deployments', data: cluster(), wantBadge: 'CI BUILD FAILED', wantFull: 1, wantCompact: 2, wantIdle: 0 },
    {
      name: 'single live deploy without links renders one full card',
      data: cluster({ deployments: [{ id: 'd', service: 'eri', commit: 'v1-tag', stage: 'live', progress: 100, steps: null, started_at: '' }] }),
      wantBadge: 'ALL SERVICES LIVE (STACK SYNCED)',
      wantFull: 1,
      wantCompact: 0,
      wantIdle: 0,
    },
  ])('$name', ({ data, wantBadge, wantFull, wantCompact, wantIdle }) => {
    const { container } = render(
      <>
        <DeployBadge />
        <Deployments />
      </>,
    );
    if (data !== null) seed(data);
    expect(container.querySelector('#deploy-count-badge')?.textContent?.trim()).toBe(wantBadge);
    expect(container.querySelectorAll('.deploy-card')).toHaveLength(wantFull);
    expect(container.querySelectorAll('.deploy-card-compact')).toHaveLength(wantCompact);
    expect(container.querySelectorAll('.deploy-idle-card')).toHaveLength(wantIdle);
    if (data === null) {
      const box = container.querySelector('.deployments-container');
      expect(box?.getAttribute('role')).toBe('status');
      expect(box?.getAttribute('aria-busy')).toBe('true');
    }
  });

  it('renders the full pipeline card', () => {
    const { container } = render(<Deployments />);
    seed(cluster());
    const card = container.querySelector('.deploy-card') as HTMLElement;
    expect(card.classList.contains('stage-swapping')).toBe(true);
    expect(card.hasAttribute('data-padding')).toBe(false);
    expect(card.querySelector('[data-padding], [data-variant="recessed"]')).toBeNull();
    expect(card.querySelector('.deploy-card-laser')).toBeNull();
    expect(card.querySelector('.deploy-repo-badge')?.textContent?.trim()).toBe('acme/aerial');
    expect(card.querySelector('.deploy-repo-badge')?.parentElement?.getAttribute('tabindex')).toBe('0');
    expect(within(card).getByRole('link', { name: 'a1b2c3d' }).getAttribute('href')).toBe('https://github.com/acme/aerial/commit/a1b2c3d');
    expect(card.querySelector('.timer-text')?.textContent?.trim()).toBe('03:00s');
    expect(card.querySelector('.deploy-stage-badge')?.textContent?.trim()).toBe('SWAPPING');
    expect([...card.querySelectorAll('.step-name')].map((e) => e.textContent)).toEqual(['CI Build & GHCR', 'Container Swap']);
    expect([...card.querySelectorAll('.step-icon')].map((e) => e.textContent)).toEqual(['⚙️', '🔄']);
    expect([...card.querySelectorAll('.step-icon')].every((e) => e.getAttribute('aria-hidden') === 'true')).toBe(true);
    expect([...card.querySelectorAll('.matrix-chip')].map((e) => e.textContent?.trim())).toEqual(['lint (31s)', 'aerial-console']);
    expect((card.querySelector('.deploy-progress-fill') as HTMLElement).style.width).toBe('90%');
    expect(card.querySelector('.deploy-progress-fill')?.hasAttribute('data-active')).toBe(true);
    expect(card.querySelector('.ae-progress-shimmer-beam')).not.toBeNull();
    expect(within(card).getByText('"feat: shell"')).toBeTruthy();
    expect([...container.querySelectorAll('.compact-title')].map((e) => e.textContent)).toEqual(['eri • fix(eri): retry', 'coven']);
    expect([...container.querySelectorAll('.compact-badge')].map((e) => e.textContent?.trim())).toEqual(['LIVE', 'FAILED']);
  });

  it('expands and collapses CompactDeployCard via semantic Accordion button with aria-expanded', () => {
    const { container } = render(<Deployments />);
    seed(cluster());
    const compactRows = container.querySelectorAll('.deploy-card-compact');
    expect(compactRows).toHaveLength(2);
    const trigger = compactRows[0]?.querySelector('button.compact-toggle') as HTMLButtonElement;
    expect(trigger).toBeTruthy();
    expect(trigger.tagName).toBe('BUTTON');
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
    expect(container.querySelectorAll('.deploy-card')).toHaveLength(1);

    act(() => fireEvent.click(trigger));
    expect(trigger.getAttribute('aria-expanded')).toBe('true');
    expect(container.querySelectorAll('.deploy-card')).toHaveLength(2);

    act(() => fireEvent.click(trigger));
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
    expect(container.querySelectorAll('.deploy-card')).toHaveLength(1);
  });

  it('renders pending deployment steps without opacity-50 dimming', () => {
    const { container } = render(<Deployments />);
    seed(cluster({
      deployments: [{
        id: 'dep-pending-step',
        service: 'console',
        commit: 'a1b2c3d',
        stage: 'building',
        progress: 20,
        started_at: '2026-11-08T11:57:00Z',
        steps: [{ name: 'Health Check', icon: '🩺', status: 'pending' }],
      }],
    }));
    const pendingPanel = container.querySelector('.step-panel.step-pending') as HTMLElement;
    expect(pendingPanel.innerHTML).not.toContain('opacity-50');
    expect(pendingPanel.querySelector('.step-name')?.className).toContain('text-ink-muted');
  });

  it.each([
    { stage: 'degraded', progress: 85 },
    { stage: 'failed', progress: 40 },
  ])('disables active pulse and shimmer on a %s deployment card', ({ stage, progress }) => {
    const { container } = render(<Deployments />);
    seed(cluster({
      deployments: [{ id: `dep-${stage}`, service: 'console', commit: 'a1b2c3d', stage, progress, steps: null, started_at: '2026-11-08T11:57:00Z' }],
    }));
    const fill = container.querySelector('.deploy-progress-fill') as HTMLElement;
    expect(fill.style.width).toBe(`${progress}%`);
    expect(fill.hasAttribute('data-active')).toBe(false);
    expect(fill.querySelector('.ae-progress-shimmer-beam')).toBeNull();
  });

  it.each([
    { name: 'container chip click', chip: 'aerial-console', want: { kind: 'service', name: 'aerial-console' } },
    { name: 'chip without a service', chip: 'lint (31s)', want: { kind: 'closed' } },
  ])('$name', ({ chip, want }) => {
    render(<Deployments />);
    seed(cluster());
    const el = screen.getByRole('button', { name: chip });
    expect(el.tagName).toBe('BUTTON');
    expect(el.getAttribute('type')).toBe('button');
    act(() => {
      fireEvent.click(el);
    });
    expect(useConsoleStore.getState().drawer).toEqual(want);
  });

  it('assigns semantic status tones and expanded touch target to matrix chips', () => {
    render(<Deployments />);
    seed(cluster({
      deployments: [{
        id: 'dep-tones',
        service: 'console',
        commit: 'a1b2c3d',
        stage: 'failed',
        progress: 40,
        started_at: '2026-11-08T11:57:00Z',
        steps: [{ name: 'CI Build & GHCR', icon: '⚙️', status: 'failed' }],
        matrix_jobs: [
          { name: 'test-done', type: 'ci', status: 'completed' },
          { name: 'test-run', type: 'ci', status: 'active' },
          { name: 'test-queue', type: 'ci', status: 'queued' },
          { name: 'test-fail', type: 'ci', status: 'failed' },
        ],
      }],
    }));
    const chips = ['test-done', 'test-run', 'test-queue', 'test-fail'].map((name) =>
      screen.getByRole('button', { name }),
    );
    const badge = document.querySelector('.step-status-badge');
    expect(badge?.getAttribute('data-tone')).toBe('danger');
    expect(chips.map((el) => el.querySelector('[aria-hidden="true"][data-tone]')?.getAttribute('data-tone'))).toEqual([
      'ok',
      'warn',
      'neutral',
      'danger',
    ]);
    expect(chips.map((el) => el.querySelector('[data-slot="icon"]')?.getAttribute('data-name'))).toEqual([
      'check',
      'bolt',
      'circle',
      'x',
    ]);
    expect(chips.map((el) => el.querySelector('[data-slot="text"]')?.className.match(/\btext-(ok|warn|ink-muted|danger)\b/)?.[0])).toEqual([
      'text-ok',
      'text-warn',
      'text-ink-muted',
      'text-danger',
    ]);
    expect(chips[3]?.getAttribute('data-touch-target')).toBe('true');
  });

  it('keeps default 5-step deployments readable below wide widths and single-row when wide', () => {
    const { container } = render(<Deployments />);
    seed(cluster({
      deployments: [{
        id: 'dep-default-steps',
        service: 'console',
        commit: 'a1b2c3d',
        stage: 'swapping',
        progress: 80,
        steps: null,
        started_at: '2026-11-08T11:57:00Z',
      }],
    }));
    const strip = container.querySelector('.deploy-steps-grid') as HTMLElement;
    expect(strip.querySelectorAll('.step-panel')).toHaveLength(5);
    expect(strip.className).toContain('@md:grid-cols-2');
    expect(strip.className).toContain('@4xl:grid-flow-col');
    expect(strip.className).toContain('@4xl:auto-cols-fr');
    expect(strip.className).not.toContain('md:grid-flow-col');
  });

  it('renders run log link and commit time badge', () => {
    const commitTime = '2026-11-08T11:56:00Z';
    const commitMs = Date.parse(commitTime);
    const expectedCommitTime = `${new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric' }).format(commitMs)}, ${new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit' }).format(commitMs)}`;
    const { container } = render(<Deployments />);
    seed(cluster({
      deployments: [{
        id: 'dep-links',
        service: 'console',
        repository: 'acme/aerial',
        commit: 'a1b2c3d',
        commit_time: commitTime,
        html_url: 'https://github.com/acme/aerial/actions/runs/42',
        stage: 'swapping',
        progress: 75,
        steps: null,
        started_at: '2026-11-08T11:57:00Z',
      }],
    }));
    const runLink = within(container).getByRole('link', { name: 'Run logs' });
    expect(runLink.getAttribute('href')).toBe('https://github.com/acme/aerial/actions/runs/42');
    expect(container.querySelector('.deploy-commit-time')?.textContent?.trim()).toBe(expectedCommitTime);
    expect(container.querySelector('.deploy-commit-time')?.parentElement?.getAttribute('tabindex')).toBe('0');
  });

  it('falls back to neutral badge tone for an unknown service status', () => {
    render(<ServicesGrid />);
    seed(cluster({ services: [svc('aerial-mystery', 'starting', 10)] }));
    const card = screen.getByRole('button', { name: 'aerial-mystery: starting, uptime 10s, open diagnostics' });
    expect(card.querySelector('[aria-hidden="true"][data-tone]')?.getAttribute('data-tone')).toBe('neutral');
    expect(card.querySelector('[data-status]')?.getAttribute('data-tone')).toBe('neutral');
    expect(card.querySelector('[data-status]')?.textContent).toBe('STARTING');
  });
});

const T0 = '2026-11-08T12:00:00Z';
const T5 = '2026-11-08T12:05:00Z';
const progress = (total: number, completed: number, running: number, pendingCount: number) => ({
  total_chunks: total,
  completed_chunks: completed,
  running_chunks: running,
  pending_chunks: pendingCount,
  failed_chunks: 0,
});
const UTC_TIMES = { created_at: T0, updated_at: T0 };
const bentoChunk = (id: string, index: number, status: string, over: Partial<VanadisChunkDTO>): VanadisChunkDTO =>
  chunk(id, index, status, { build_id: 'build-01', created_at: T0, updated_at: T5, ...over });

const sampleBuilds = (over: Partial<BuildsAPIResponse> = {}): BuildsAPIResponse => ({
  status: 'ok',
  total: 3,
  running_count: 2,
  queued_count: 1,
  completed_count: 0,
  builds: [
    build(
      'build-01',
      'running',
      'Console Bento View',
      [
        bentoChunk('chunk-1', 0, 'completed', { title: 'Wire Contract', started_at: T0, completed_at: T5 }),
        bentoChunk('chunk-2', 1, 'in_progress', { title: 'Inline Build DAG', depends_on: ['chunk-1'], started_at: T5, completed_at: '' }),
        bentoChunk('chunk-3', 2, 'pending', { title: 'Unit Tests', depends_on: ['chunk-2'], started_at: '', completed_at: '' }),
      ],
      { thread_id: '1', tier: 1, objective: 'Ship Bento', ...UTC_TIMES, ...progress(3, 1, 1, 1) },
    ),
    build('build-02', 'queued', 'Scheduler Jitter', undefined, { thread_id: '2', objective: 'Fix jitter', ...UTC_TIMES, ...progress(2, 0, 0, 2) }),
    build('build-03', 'completed', '', undefined, { thread_id: '3', tier: 1, objective: 'Build without title', ...UTC_TIMES, ...progress(1, 1, 0, 0) }),
  ],
  ...over,
});

const sampleSchedules = (over: Partial<SchedulesAPIResponse> = {}): SchedulesAPIResponse => ({
  status: 'ok',
  system_time: '2026-11-08T12:00:00Z',
  summary: {
    total_active: 4,
    cron_count: 4,
    one_shot_count: 0,
    total_runs_24h: 10,
    success_rate_24h: 100,
  },
  crons: [
    {
      id: 'cron-1',
      channel_id: 'ch-1',
      title_prefix: 'Morning standup',
      cron_expr: '0 9 * * *',
      cron_description: 'Every day at 9am',
      prompt: 'Standup',
      timezone: 'UTC',
      next_run_at: '2026-11-08T13:00:00Z',
      enabled: true,
      created_at: '2026-11-01T12:00:00Z',
    },
    {
      id: 'cron-2',
      channel_id: 'ch-1',
      title_prefix: '',
      cron_expr: '*/15 * * * *',
      cron_description: 'Every 15 min',
      prompt: 'Check',
      timezone: 'UTC',
      next_run_at: '2026-11-08T13:00:00Z',
      enabled: true,
      created_at: '2026-11-01T12:00:00Z',
    },
    {
      id: 'cron-3',
      channel_id: 'ch-1',
      title_prefix: 'Evening review',
      cron_expr: '0 18 * * *',
      cron_description: '',
      prompt: 'Review',
      timezone: 'UTC',
      next_run_at: '2026-11-08T18:00:00Z',
      enabled: true,
      created_at: '2026-11-01T12:00:00Z',
    },
    {
      id: 'cron-4',
      channel_id: 'ch-1',
      title_prefix: 'Weekly summary',
      cron_expr: '0 12 * * 5',
      cron_description: 'Fridays at noon',
      prompt: 'Summary',
      timezone: 'UTC',
      next_run_at: '2026-11-13T12:00:00Z',
      enabled: true,
      created_at: '2026-11-01T12:00:00Z',
    },
  ],
  one_shots: [],
  ...over,
});

const seedBuilds = (data: BuildsAPIResponse): void => act(() => useConsoleStore.getState().setBuilds(data));
const seedSchedules = (data: SchedulesAPIResponse): void => act(() => useConsoleStore.getState().setSchedules(data));

describe('OverviewBuildsSection', () => {
  it.each([
    { name: 'before the first poll shows loading', data: null, error: null, wantText: 'Loading builds…', wantRows: 0, wantAlert: null },
    { name: 'an empty healthy queue is idle', data: sampleBuilds({ builds: [], running_count: 0, queued_count: 0, total: 0 }), error: null, wantText: 'No active or queued builds', wantRows: 0, wantAlert: null },
    { name: 'a failed first poll is an error, never idle', data: null, error: 'Upstream vanadis error occurred', wantText: null, wantRows: 0, wantAlert: 'Unable to reach Vanadis: Upstream vanadis error occurred' },
    { name: 'an in-band error payload is an error, never idle', data: sampleBuilds({ status: 'error', error: 'Upstream vanadis error occurred', builds: [], running_count: 0, queued_count: 0, total: 0 }), error: null, wantText: null, wantRows: 0, wantAlert: 'Unable to reach Vanadis: Upstream vanadis error occurred' },
    { name: 'a failed poll over a snapshot keeps stale rows with a notice', data: sampleBuilds(), error: 'HTTP 401', wantText: null, wantRows: 3, wantAlert: 'Unable to reach Vanadis — showing last snapshot: HTTP 401' },
  ])('$name', ({ data, error, wantText, wantRows, wantAlert }) => {
    act(() => {
      if (data !== null) useConsoleStore.getState().setBuilds(data);
      if (error !== null) useConsoleStore.getState().failBuilds(error);
    });
    const { container } = render(<OverviewBuildsSection />);
    expect(screen.queryByText('No active or queued builds') !== null).toBe(wantText === 'No active or queued builds');
    if (wantText !== null) expect(container.querySelector('.overview-bento-body')?.textContent).toContain(wantText);
    expect(screen.queryByRole('alert')?.textContent?.replace(/\s+/g, ' ').trim() ?? null).toBe(wantAlert);
    expect(container.querySelectorAll('.overview-build-row')).toHaveLength(wantRows);
  });

  it('renders populated build rows with active builds prioritized first, toggles inline DAG expansion on click, and navigates to builds tab', () => {
    const { container } = render(<OverviewBuildsSection />);
    seedBuilds(
      sampleBuilds({
        builds: [
          build('build-completed-newest', 'completed', 'Recent Completed Build', undefined, {
            thread_id: 'th-0',
            tier: 1,
            objective: 'Done',
            queue_state: 'completed',
            ...progress(2, 2, 0, 0),
            created_at: T5,
            updated_at: '2026-11-08T12:10:00Z',
          }),
          ...sampleBuilds().builds,
        ],
      }),
    );
    expect(container.querySelector('#overview-builds-badge')).toBeNull();
    const rows = container.querySelectorAll('.overview-build-row');
    expect(rows).toHaveLength(3);
    expect(within(rows[0] as HTMLElement).getByText('Console Bento View')).toBeTruthy();
    expect(within(rows[0] as HTMLElement).getByText('RUNNING')).toBeTruthy();
    expect(within(rows[0] as HTMLElement).getByText('1/3 done, 1 active')).toBeTruthy();
    expect(within(rows[2] as HTMLElement).getByText('Recent Completed Build')).toBeTruthy();
    expect(within(rows[2] as HTMLElement).getByText('2/2 done')).toBeTruthy();

    const header = rows[0]?.querySelector('.overview-build-header') as HTMLElement;
    expect(header.getAttribute('aria-expanded')).toBe('false');
    expect(container.querySelector('.overview-build-dag')).toBeNull();

    act(() => header.click());
    expect(header.getAttribute('aria-expanded')).toBe('true');
    const dag = container.querySelector('.overview-build-dag') as HTMLElement;
    expect(dag).toBeTruthy();
    expect(within(dag).getByText('Wire Contract')).toBeTruthy();
    expect(within(dag).getByText('Inline Build DAG')).toBeTruthy();

    const chunkNode = dag.querySelector('.build-dag-node[data-chunk-id="chunk-1"]') as HTMLElement;
    act(() => chunkNode.click());
    expect(useConsoleStore.getState().drawer).toEqual({ kind: 'build', id: 'build-01', chunkId: 'chunk-1' });

    act(() => header.click());
    expect(header.getAttribute('aria-expanded')).toBe('false');
    expect(container.querySelector('.overview-build-dag')).toBeNull();

    act(() => screen.getByRole('button', { name: 'Builds' }).click());
    expect(useConsoleStore.getState().ui.activeTab).toBe('builds');
  });

  it('fetches detail fallback exactly once when expanding a chunk-less build, showing loading then DAG, and aborts on collapse', async () => {
    let abortObserved = false;
    fetchMock.mockImplementation((_url: string, init?: RequestInit) => {
      init?.signal?.addEventListener('abort', () => {
        abortObserved = true;
      });
      return pending();
    });

    const { container } = render(<OverviewBuildsSection />);
    seedBuilds(sampleBuilds());
    const rows = container.querySelectorAll('.overview-build-row');
    const header2 = rows[1]?.querySelector('.overview-build-header') as HTMLElement;

    // Expand chunk-less build-02
    act(() => header2.click());
    expect(header2.getAttribute('aria-expanded')).toBe('true');
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/builds/build-02');

    // Loading state is displayed while in flight
    expect(within(rows[1] as HTMLElement).getByText('Loading build chunks…')).toBeTruthy();

    // Collapse while still in flight -> aborts the controller signal
    act(() => header2.click());
    expect(header2.getAttribute('aria-expanded')).toBe('false');
    expect(abortObserved).toBe(true);
  });

  it('handles racing detail fetches without overwriting the currently expanded build', async () => {
    let resolveB: ((res: Response) => void) | null = null;
    let resolveA: ((res: Response) => void) | null = null;
    fetchMock.mockImplementation((url: string) => {
      if (url.includes('build-02')) {
        return new Promise<Response>((resolve) => {
          resolveA = resolve;
        });
      }
      return new Promise<Response>((resolve) => {
        resolveB = resolve;
      });
    });

    const { container } = render(<OverviewBuildsSection />);
    seedBuilds(sampleBuilds());
    const rows = container.querySelectorAll('.overview-build-row');
    const headerA = rows[1]?.querySelector('.overview-build-header') as HTMLElement; // build-02
    const headerB = rows[2]?.querySelector('.overview-build-header') as HTMLElement; // build-03

    // Expand build A (build-02)
    act(() => headerA.click());
    expect(fetchMock).toHaveBeenCalledWith('/api/builds/build-02', expect.any(Object));

    // Switch to build B (build-03)
    act(() => headerB.click());
    expect(fetchMock).toHaveBeenCalledWith('/api/builds/build-03', expect.any(Object));

    // B resolves first with chunk B
    const resultChunk = (id: string, buildId: string, title: string) =>
      chunk(id, 0, 'completed', { build_id: buildId, title, started_at: T0, completed_at: T5, created_at: T0, updated_at: T5 });
    await act(async () => {
      resolveB?.(
        new Response(
          JSON.stringify({
            status: 'ok',
            build: build('build-03', 'completed', 'Build 3', undefined, { thread_id: '3', tier: 1, objective: 'Build without title', ...UTC_TIMES }),
            chunks: [resultChunk('chunk-b', 'build-03', 'Chunk B Result')],
          }),
        ),
      );
    });
    expect(within(rows[2] as HTMLElement).getByText('Chunk B Result')).toBeTruthy();

    // A resolves late: since A was aborted when switching to B, A does not overwrite B
    await act(async () => {
      resolveA?.(
        new Response(
          JSON.stringify({
            status: 'ok',
            build: build('build-02', 'queued', 'Build 2', undefined, { thread_id: '2', objective: 'Fix jitter', ...UTC_TIMES }),
            chunks: [resultChunk('chunk-a', 'build-02', 'Chunk A Result')],
          }),
        ),
      );
    });

    // B still shows Chunk B Result
    expect(within(rows[2] as HTMLElement).getByText('Chunk B Result')).toBeTruthy();
  });

  // A chunk-less list entry (build-02) and one with an empty chunks array both fetch their detail:
  // in flight it shows loading, a failure shows the error (never the empty state) and only a detail
  // with zero chunks shows the empty state.
  const DETAIL_STATES = ['Loading build chunks…', 'Failed to load build chunks: vanadis unavailable', 'No chunks registered'];
  const DETAIL_OUTCOMES = {
    pending: () => pending(),
    rejected: () => Promise.reject(new Error('vanadis unavailable')),
    zeroChunks: (url: string) =>
      json(200, { status: 'ok', build: build(url.slice('/api/builds/'.length), 'queued', 'Detail', undefined, UTC_TIMES), chunks: [] }),
  } as const;
  it.each([
    { name: 'chunk-less build in flight', chunks: undefined, outcome: 'pending', want: 'Loading build chunks…' },
    { name: 'chunk-less build fetch failure', chunks: undefined, outcome: 'rejected', want: 'Failed to load build chunks: vanadis unavailable' },
    { name: 'chunk-less build with zero chunks', chunks: undefined, outcome: 'zeroChunks', want: 'No chunks registered' },
    { name: 'empty chunks array in flight', chunks: [], outcome: 'pending', want: 'Loading build chunks…' },
    { name: 'empty chunks array fetch failure', chunks: [], outcome: 'rejected', want: 'Failed to load build chunks: vanadis unavailable' },
    { name: 'empty chunks array with zero chunks', chunks: [], outcome: 'zeroChunks', want: 'No chunks registered' },
  ] as const)('$name shows "$want"', async ({ chunks, outcome, want }) => {
    fetchMock.mockImplementation(DETAIL_OUTCOMES[outcome]);
    const { container } = render(<OverviewBuildsSection />);
    seedBuilds(sampleBuilds({ builds: [build('build-detail', 'running', 'Detail Build', chunks, UTC_TIMES)] }));
    const row = container.querySelector('.overview-build-row') as HTMLElement;

    await act(async () => {
      (row.querySelector('.overview-build-header') as HTMLElement).click();
    });
    expect(fetchMock.mock.calls.map(([url]) => url)).toEqual(['/api/builds/build-detail']);
    expect(DETAIL_STATES.map((s) => within(row).queryByText(s) !== null)).toEqual(DETAIL_STATES.map((s) => s === want));
  });

  it('isolates detail errors from earlier failures when expanding an unrelated chunk-less build', async () => {
    // Seed an existing detail error for unrelated build-01
    act(() => useConsoleStore.getState().failBuildDetail('Build-01 network failure'));
    expect(useConsoleStore.getState().builds.detail.error).toBe('Build-01 network failure');

    // Fetch mock keeps the new request pending
    fetchMock.mockImplementation(pending);

    const { container } = render(<OverviewBuildsSection />);
    seedBuilds(sampleBuilds());
    const rows = container.querySelectorAll('.overview-build-row');
    const header2 = rows[1]?.querySelector('.overview-build-header') as HTMLElement; // build-02 (chunk-less)

    // Expand build-02: must render LOADING, never build-01's error
    act(() => header2.click());
    expect(within(rows[1] as HTMLElement).getByText('Loading build chunks…')).toBeTruthy();
    expect(within(rows[1] as HTMLElement).queryByText(/Build-01 network failure/)).toBeNull();
  });
});

describe('OverviewSchedulesSection', () => {
  it('renders idle empty state when no schedules exist', () => {
    const { container } = render(<OverviewSchedulesSection />);
    expect(screen.getByText('No upcoming schedules')).toBeTruthy();
    expect(container.querySelector('#overview-schedules-badge')).toBeNull();
    expect(container.querySelectorAll('.overview-schedule-row')).toHaveLength(0);
  });

  it('renders populated routine rows, toggles prompt expansion on click, and navigates to schedules tab', () => {
    const { container } = render(<OverviewSchedulesSection />);
    seedSchedules(sampleSchedules());
    expect(container.querySelector('#overview-schedules-badge')).toBeNull();
    const rows = container.querySelectorAll('.overview-schedule-row');
    expect(rows).toHaveLength(4);
    expect(within(rows[0] as HTMLElement).getByText('Morning standup')).toBeTruthy();
    expect(within(rows[0] as HTMLElement).getByText('0 9 * * * (UTC)')).toBeTruthy();
    expect(within(rows[0] as HTMLElement).getByText('Every day at 9am')).toBeTruthy();
    expect(within(rows[1] as HTMLElement).getByText('Recurring Routine')).toBeTruthy();

    const trigger = rows[0]?.querySelector('.overview-schedule-header') as HTMLElement;
    expect(within(rows[0] as HTMLElement).queryByText('Standup')).toBeNull();
    act(() => trigger.click());
    expect(within(rows[0] as HTMLElement).getByText('Prompt directive')).toBeTruthy();
    const promptBody = within(rows[0] as HTMLElement).getByText('Standup');
    // Clicking inside the expanded prompt panel must not collapse the row.
    act(() => promptBody.click());
    expect(within(rows[0] as HTMLElement).getByText('Standup')).toBeTruthy();
    act(() => trigger.click());
    expect(within(rows[0] as HTMLElement).queryByText('Standup')).toBeNull();

    act(() => screen.getByRole('button', { name: 'Schedules' }).click());
    expect(useConsoleStore.getState().ui.activeTab).toBe('schedules');
  });

  it('combines crons and one-shots sorted chronologically and filters by selectedAgent', () => {
    const { container } = render(<OverviewSchedulesSection />);
    seedSchedules({
      ...sampleSchedules(),
      crons: [
        {
          id: 'c-late',
          channel_id: 'ch-1',
          title_prefix: 'Late Cron',
          cron_expr: '0 22 * * *',
          cron_description: '10pm',
          prompt: 'Late',
          timezone: 'UTC',
          next_run_at: '2026-11-08T22:00:00Z',
          enabled: true,
          created_at: '2026-11-01T00:00:00Z',
          agent: 'aerial',
        },
      ],
      one_shots: [
        {
          id: 'o-soon',
          thread_id: 't-1',
          prompt: 'Soon One-Shot',
          run_at: '2026-11-08T12:00:00Z',
          created_at: '2026-11-01T00:00:00Z',
          agent: 'aerial',
        },
        {
          id: 'o-other',
          thread_id: 't-2',
          prompt: 'Other Agent One-Shot',
          run_at: '2026-11-08T11:00:00Z',
          created_at: '2026-11-01T00:00:00Z',
          agent: 'calibarn',
        },
      ],
    });
    const allTitles = [...container.querySelectorAll('.overview-row-title')].map((el) => el.textContent);
    expect(allTitles).toEqual(['Other Agent One-Shot', 'Soon One-Shot', 'Late Cron']);

    act(() => useConsoleStore.getState().setSelectedAgent('calibarn'));
    expect(container.querySelector('#overview-schedules-badge')).toBeNull();
    expect([...container.querySelectorAll('.overview-row-title')].map((el) => el.textContent)).toEqual([
      'Other Agent One-Shot',
    ]);
  });
});

describe('TelemetryView', () => {
  it('renders the 4-card semantic KPI strip and asymmetric 2:1 workspace', () => {
    const { container } = render(<TelemetryView />);
    const kpiStrip = container.querySelector('.overview-kpi-strip') as HTMLElement;
    expect(kpiStrip).toBeTruthy();

    // Before first poll: idle / loading fallbacks
    const cardsBefore = [...kpiStrip.querySelectorAll('.overview-kpi-card')];
    expect(cardsBefore.map((el) => el.getAttribute('data-kpi'))).toEqual([
      'permet-score',
      'active-turns',
      'active-builds',
      'active-schedules',
    ]);
    expect(cardsBefore.map((el) => el.querySelector('.overview-kpi-value')?.textContent)).toEqual([
      '—',
      '0',
      '0',
      '0',
    ]);
    expect(cardsBefore.map((el) => el.querySelector('.overview-kpi-sub')?.textContent)).toEqual([
      'Awaiting status',
      'Loading…',
      'Loading…',
      'Loading…',
    ]);

    // Seed all slices and verify live KPI derivations
    seed(cluster({
      active_tasks_count: 1,
      active_tasks: [task('1', { summary: 'Inspect overview', agent: 'aerial' })],
    }));
    seedBuilds(sampleBuilds());
    seedSchedules(sampleSchedules());

    expect(cardsBefore.map((el) => el.querySelector('.overview-kpi-value')?.textContent)).toEqual([
      '50%',
      '1',
      '3',
      '4',
    ]);
    expect(cardsBefore.map((el) => el.querySelector('.overview-kpi-sub')?.textContent)).toEqual([
      '2 / 4 Healthy',
      'In flight / queued',
      'Running & queued',
      'Crons & one-shots',
    ]);

    // Asymmetric 2:1 workspace columns and heading order
    const primaryCol = container.querySelector('.overview-primary-col') as HTMLElement;
    const secondaryCol = container.querySelector('.overview-secondary-col') as HTMLElement;
    expect([...primaryCol.querySelectorAll('h2')].map((h) => h.textContent)).toEqual([
      'Vanadis Build Pipeline',
      'Cluster Service Matrix',
      'Deployment Pipeline',
    ]);
    expect([...secondaryCol.querySelectorAll('h2')].map((h) => h.textContent)).toEqual([
      'Active Agent Turns',
      'Upcoming Schedules',
    ]);

    expect(screen.queryByText(/GIT SYNC/)).toBeNull();
    act(() => screen.getByRole('button', { name: 'Tasks' }).click());
    expect(useConsoleStore.getState().ui.activeTab).toBe('tasks');
  });

  it('shows unavailable sublabels when status, builds, or schedules fail before first load', () => {
    act(() => {
      useConsoleStore.getState().failCluster('HTTP 503');
      useConsoleStore.getState().failBuilds('HTTP 503');
      useConsoleStore.getState().failSchedules('HTTP 503');
    });
    const { container } = render(
      <>
        <PermetKpiCard />
        <ActiveTurnsKpiCard />
        <ActiveBuildsKpiCard />
        <ActiveSchedulesKpiCard />
      </>,
    );
    expect([...container.querySelectorAll('.overview-kpi-value')].map((el) => el.textContent)).toEqual([
      '—',
      '0',
      '0',
      '0',
    ]);
    expect([...container.querySelectorAll('.overview-kpi-sub')].map((el) => el.textContent)).toEqual([
      'Unavailable',
      'Unavailable',
      'Unavailable',
      'Unavailable',
    ]);
  });

  it('retains the last Permet Score percentage when a subsequent status poll fails', () => {
    seed(cluster());
    const { container } = render(<PermetKpiCard />);
    expect(container.querySelector('.overview-kpi-value')?.textContent).toBe('50%');
    expect(container.querySelector('.overview-kpi-sub')?.textContent).toBe('2 / 4 Healthy');

    act(() => useConsoleStore.getState().failCluster('HTTP 503'));
    expect(container.querySelector('.overview-kpi-value')?.textContent).toBe('50%');
    expect(container.querySelector('.overview-kpi-sub')?.textContent).toBe('2 / 4 Healthy');
  });

  it('isolates KPI card renders to their own Zustand slices', () => {
    seed(cluster());
    seedBuilds(sampleBuilds());
    seedSchedules(sampleSchedules());
    const renders: Record<string, number> = {};
    const onRender: ProfilerOnRenderCallback = (id, phase) => {
      if (phase !== 'mount') renders[id] = (renders[id] ?? 0) + 1;
    };
    render(
      <>
        <Profiler id="permet" onRender={onRender}>
          <PermetKpiCard />
        </Profiler>
        <Profiler id="turns" onRender={onRender}>
          <ActiveTurnsKpiCard />
        </Profiler>
        <Profiler id="builds" onRender={onRender}>
          <ActiveBuildsKpiCard />
        </Profiler>
        <Profiler id="schedules" onRender={onRender}>
          <ActiveSchedulesKpiCard />
        </Profiler>
      </>,
    );

    // Uptime-only service poll commits zero KPI cards
    seed(cluster({ services: SERVICES.map((s) => ({ ...s, uptime_seconds: s.uptime_seconds + 5 })) }));
    expect(renders).toEqual({});

    // Task count change commits only Active Turns
    seed(cluster({
      active_tasks_count: 1,
      active_tasks: [task('1', { summary: 'Inspect KPI', agent: 'aerial' })],
    }));
    expect(renders).toEqual({ turns: 1 });

    // Build count change commits only Active Builds
    seedBuilds(sampleBuilds({ running_count: 1, queued_count: 0 }));
    expect(renders).toEqual({ turns: 1, builds: 1 });

    // Schedule count change commits only Active Schedules
    seedSchedules(sampleSchedules({ summary: { ...sampleSchedules().summary, total_active: 9 } }));
    expect(renders).toEqual({ turns: 1, builds: 1, schedules: 1 });

    // Service health transition commits only Permet Score
    seed(cluster({
      active_tasks_count: 1,
      active_tasks: [task('1', { summary: 'Inspect KPI', agent: 'aerial' })],
      services: SERVICES.map((s) => (s.name === 'aerial-vision' ? { ...s, status: 'healthy' } : s)),
    }));
    expect(renders).toEqual({ turns: 1, builds: 1, schedules: 1, permet: 1 });
  });

  it('orders non-healthy services before healthy ones while preserving relative order', () => {
    const { container } = render(<TelemetryView />);
    seed(cluster());
    expect([...container.querySelectorAll('.service-card .title')].map((el) => el.textContent)).toEqual([
      'aerial-vision',
      'aerial-kernel-mcp',
      'aerial-eri',
      'aerial-console',
    ]);
  });

  it('renders idle empty state for active agent turns inside the secondary column without 1s live-region spam', () => {
    const { container } = render(<TelemetryView />);
    seed(cluster());
    expect(screen.getByText('ALL WORKERS IDLE // NO PENDING TURNS')).toBeTruthy();
    expect(container.querySelector('.active-tasks-section')?.getAttribute('aria-live')).toBeNull();
    expect(screen.getByRole('region', { name: 'Cluster Service Matrix' })).toBeTruthy();
    expect(screen.getByRole('region', { name: 'Deployment Pipeline' })).toBeTruthy();
    expect(screen.getByRole('region', { name: 'Active Agent Turns' })).toBeTruthy();
  });
});
