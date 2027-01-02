import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ActiveTaskStatus, ClusterResponse } from '../../api/types';
import { useConsoleStore } from '../../store/store';
import { QueueBadge, TaskQueue } from './TaskQueue';
import TasksView from './TasksView';
import { task } from '../../test/fixtures';
import { iconRenders } from '../../test/icon';

const { rowRenders } = vi.hoisted(() => ({ rowRenders: [] as string[] }));

// Every Icon render is recorded by name; within a task row only the ElapsedTicker leaf renders
// the `timer` glyph, so this pins down ticker-leaf re-renders.
vi.mock('@aerial/ui', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@aerial/ui')>();
  const { Icon } = await import('../../test/icon');
  return { ...actual, Icon };
});

// Record every TaskCard render by task id via a call-through spy on taskCardModel so removing
// memo from TaskCard or re-rendering untouched rows fails render-isolation tests.
vi.mock('./model', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./model')>();
  return {
    ...actual,
    taskCardModel: (t: ActiveTaskStatus) => {
      rowRenders.push(t.id);
      return actual.taskCardModel(t);
    },
  };
});

const TASKS: readonly ActiveTaskStatus[] = [
  task('1'),
  task('2', { author_name: 'scheduler', trigger_type: 'cron', started_at: '2026-11-08T11:58:00Z' }),
  task('3', { retry_count: 1, trigger_type: 'reminder' }),
  task('4', { status: 'PENDING', summary: 'queued', trigger_type: 'http', session_id: '' }),
  task('5', { status: 'PENDING', summary: 'queued', thread_id: '' }),
];

const cluster = (tasks: readonly ActiveTaskStatus[]): ClusterResponse =>
  ({ system_time: '2026-11-08T12:00:00Z', active_tasks: tasks, services: [], deployments: [] }) as unknown as ClusterResponse;

const seed = (tasks: readonly ActiveTaskStatus[]): void => act(() => useConsoleStore.getState().setCluster(cluster(tasks)));

beforeEach(() => {
  useConsoleStore.setState(useConsoleStore.getInitialState(), true);
  iconRenders.length = 0;
  rowRenders.length = 0;
  vi.useFakeTimers({ now: Date.parse('2026-11-08T12:00:00Z'), toFake: ['setInterval', 'clearInterval', 'Date'] });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('TaskQueue', () => {
  it('renders the idle card without tasks', () => {
    render(<TaskQueue />);
    expect(screen.getByText('ALL WORKERS IDLE // NO PENDING TURNS')).toBeTruthy();
    expect(screen.getByText('DISPATCH POLLING QUEUE (1s)')).toBeTruthy();
  });

  it('renders one clean row per task, showing messages only for discord turns', () => {
    const { container } = render(<TaskQueue />);
    seed(TASKS);
    const cards = [...container.querySelectorAll('.task-card')];
    const row = (c: Element) => ({
      className: [...c.classList].filter((cls) => cls === 'task-card' || cls === 'status-processing' || cls === 'processing' || cls === 'status-pending' || cls === 'pending' || cls === 'status-unknown').join(' '),
      trigger: c.getAttribute('data-trigger'),
      author: c.querySelector('.task-author')?.textContent,
      retry: c.querySelector('.task-retry-badge')?.textContent?.trim() ?? null,
      timer: c.querySelector('.timer-text')?.textContent?.trim() ?? null,
      status: c.querySelector('.task-status-label')?.textContent?.trim() ?? null,
      message: c.querySelector('.task-prompt-box')?.textContent ?? null,
    });
    expect(cards.map(row)).toEqual([
      {
        className: 'task-card status-processing processing',
        trigger: 'discord',
        author: 'pilot',
        retry: null,
        timer: '01:00s',
        status: null,
        message: 'working',
      },
      {
        className: 'task-card status-processing processing',
        trigger: 'cron',
        author: 'Schedule',
        retry: null,
        timer: '02:00s',
        status: null,
        message: null,
      },
      {
        className: 'task-card status-processing processing',
        trigger: 'reminder',
        author: 'Reminder',
        retry: 'Retry #1',
        timer: '01:00s',
        status: null,
        message: null,
      },
      {
        className: 'task-card status-pending pending',
        trigger: 'http',
        author: 'Webhook',
        retry: null,
        timer: null,
        status: 'Queued',
        message: null,
      },
      {
        className: 'task-card status-pending pending',
        trigger: 'discord',
        author: 'pilot',
        retry: null,
        timer: null,
        status: 'Queued',
        message: 'queued',
      },
    ]);
  });

  it('renders agent labels when viewing all and filters by selectedAgent', () => {
    const { container } = render(<TaskQueue />);
    const tasksWithAgents: readonly ActiveTaskStatus[] = [
      task('1', { agent: 'aerial' }),
      task('2', { agent: 'agent-alpha' }),
      task('3', { agent: 'agent-beta' }),
    ];
    seed(tasksWithAgents);

    const agents = [...container.querySelectorAll('[data-agent]')].map((el) => el.getAttribute('data-agent'));
    expect(agents).toEqual(['aerial', 'agent-alpha', 'agent-beta']);
    expect([...container.querySelectorAll('.task-agent')].map((el) => el.textContent?.trim())).toEqual([
      'Aerial',
      'Agent-alpha',
      'Agent-beta',
    ]);

    act(() => useConsoleStore.getState().setSelectedAgent('agent-alpha'));
    const filteredAgents = [...container.querySelectorAll('[data-agent]')].map((el) => el.getAttribute('data-agent'));
    expect(filteredAgents).toEqual(['agent-alpha']);
    expect(container.querySelectorAll('.task-agent')).toHaveLength(0);

    act(() => useConsoleStore.getState().setSelectedAgent('all'));
    expect([...container.querySelectorAll('[data-agent]')]).toHaveLength(3);
  });
});

describe('task render isolation', () => {
  it.each([
    {
      name: '1s tick re-renders only the ticker leaves',
      advanceMs: 1000,
      next: null,
      wantRows: [],
      wantIcons: ['timer', 'timer', 'timer'],
    },
    {
      name: 'identical poll renders nothing',
      advanceMs: 0,
      next: TASKS,
      wantRows: [],
      wantIcons: [],
    },
    {
      name: 'non-ticker change re-renders only its row',
      advanceMs: 0,
      next: TASKS.map((t) => (t.id === '5' ? { ...t, summary: 'updated summary' } : t)),
      wantRows: ['5'],
      wantIcons: [],
    },
    {
      name: 'ticker-field change re-renders only its row and ticker leaf',
      advanceMs: 0,
      next: TASKS.map((t) => (t.id === '1' ? { ...t, started_at: '2026-11-08T11:59:30Z' } : t)),
      wantRows: ['1'],
      wantIcons: ['timer'],
    },
  ])('$name', ({ advanceMs, next, wantRows, wantIcons }) => {
    render(<TaskQueue />);
    seed(TASKS);
    iconRenders.length = 0;
    rowRenders.length = 0;
    act(() => {
      vi.advanceTimersByTime(advanceMs);
      if (next !== null) useConsoleStore.getState().setCluster(structuredClone(cluster(next)));
    });
    expect(rowRenders).toEqual(wantRows);
    expect(iconRenders).toEqual(wantIcons);
  });
});

describe('QueueBadge', () => {
  it.each([
    { name: 'before data', tasks: null, want: ['neutral', '0 IN PROGRESS'] },
    { name: 'running and queued', tasks: TASKS, want: ['accent', '3 RUNNING (+2 QUEUED)'] },
    { name: 'queued only', tasks: TASKS.slice(3), want: ['warn', '2 IN QUEUE'] },
  ])('$name', ({ tasks, want }) => {
    const { container } = render(<QueueBadge id="tasks-view-badge" />);
    if (tasks !== null) seed(tasks);
    const badge = container.querySelector('#tasks-view-badge');
    expect([badge?.getAttribute('data-tone'), badge?.textContent?.trim()]).toEqual(want);
  });
});

describe('TasksView', () => {
  it.each([
    { name: 'idle', tasks: [], want: ['0 / 4 WORKERS', 'REAL-TIME DISPATCH', '0 TURNS'], wantCards: 0 },
    { name: 'busy', tasks: TASKS, want: ['3 / 4 WORKERS', '3 PROCESSING TURNS', '2 TURNS'], wantCards: 5 },
  ])('$name dashboard', ({ tasks, want, wantCards }) => {
    const { container } = render(<TasksView />);
    seed(tasks);
    for (const text of want) expect(screen.getByText(text)).toBeTruthy();
    expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual([
      'Live Dispatch Stream',
    ]);
    expect(container.querySelectorAll('.task-card')).toHaveLength(wantCards);
  });

  it('separates each summary card label, value and sub-label with one space', () => {
    const { container } = render(<TasksView />);
    seed([]);
    expect([...container.querySelectorAll('[data-slot="metric-card"]')].map((c) => c.textContent)).toEqual([
      'Queue Concurrency 0 / 4 WORKERS REAL-TIME DISPATCH',
      'Queued Backlog 0 TURNS FIFO DISPATCH READY',
      'Cluster Health 0 / 0 Healthy 0% services healthy',
      'Retrying Turns 0 RETRYING No retries in progress',
    ]);
  });

  it('derives Cluster Health and Retrying Turns from live cluster state', () => {
    const { container } = render(<TasksView />);
    // Before any cluster payload: idle Cluster Health
    expect(container.querySelectorAll('[data-slot="metric-card"]')[2]?.textContent).toBe(
      'Cluster Health Ready Awaiting cluster status',
    );
    // Stable cluster health (4/5 = 80%) and 1 retrying task
    act(() => {
      useConsoleStore.getState().setCluster({
        ...cluster(TASKS),
        services: [
          { name: 'eri', status: 'healthy', uptime_seconds: 10, last_check_time: '2026-11-08T12:00:00Z' },
          { name: 'haro', status: 'healthy', uptime_seconds: 10, last_check_time: '2026-11-08T12:00:00Z' },
          { name: 'coven', status: 'healthy', uptime_seconds: 10, last_check_time: '2026-11-08T12:00:00Z' },
          { name: 'vanadis', status: 'healthy', uptime_seconds: 10, last_check_time: '2026-11-08T12:00:00Z' },
          { name: 'vision', status: 'degraded', uptime_seconds: 10, last_check_time: '2026-11-08T12:00:00Z' },
        ],
      });
    });
    expect(container.querySelectorAll('[data-slot="metric-card"]')[2]?.textContent).toBe(
      'Cluster Health 4 / 5 Healthy 80% services healthy',
    );
    expect(container.querySelectorAll('[data-slot="metric-card"]')[3]?.textContent).toBe(
      'Retrying Turns 1 RETRYING Active retry backoff',
    );
  });

  it('labels Live Dispatch Stream region and uses Separator primitives', () => {
    render(<TasksView />);
    seed([]);
    expect(screen.getByRole('region', { name: 'Live Dispatch Stream' })).toBeTruthy();
    expect(screen.getAllByRole('separator').length).toBeGreaterThanOrEqual(1);
    const badge = document.getElementById('tasks-view-badge');
    expect(badge?.getAttribute('role')).toBe('status');
    expect(badge?.getAttribute('aria-live')).toBe('polite');
    expect(document.querySelector('.task-idle-card')?.getAttribute('role')).toBe('status');
  });
});
