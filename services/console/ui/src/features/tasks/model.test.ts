import { describe, expect, it } from 'vitest';
import type { ActiveTaskStatus } from '../../api/types';
import { queueBadge, queueCounts, queueKpis, taskCardModel } from './model';

const task = (over: Partial<ActiveTaskStatus>): ActiveTaskStatus => ({
  id: 't',
  thread_id: '100',
  author_name: 'pilot',
  prompt: 'draft the plan',
  summary: 'working',
  status: 'PROCESSING',
  retry_count: 0,
  trigger_type: 'discord',
  created_at: '2026-11-08T11:58:00Z',
  started_at: '2026-11-08T11:59:00Z',
  ...over,
});

describe('queueCounts', () => {
  it.each([
    { name: 'no snapshot', tasks: null, want: { running: 0, pending: 0 } },
    { name: 'empty', tasks: [], want: { running: 0, pending: 0 } },
    {
      name: 'mixed statuses',
      tasks: [task({ status: 'PROCESSING' }), task({ status: 'PENDING' }), task({ status: 'PENDING' }), task({ status: 'DONE' })],
      want: { running: 1, pending: 2 },
    },
  ])('$name', ({ tasks, want }) => {
    expect(queueCounts(tasks)).toEqual(want);
  });
});

describe('queueBadge', () => {
  it.each([
    { running: 3, pending: 2, want: { icon: 'bolt', text: '3 RUNNING (+2 QUEUED)', tone: 'accent' } },
    { running: 1, pending: 0, want: { icon: 'bolt', text: '1 RUNNING', tone: 'accent' } },
    { running: 0, pending: 4, want: { icon: 'hourglass', text: '4 IN QUEUE', tone: 'warn' } },
    { running: 0, pending: 0, want: { icon: null, text: '0 IN PROGRESS', tone: 'neutral' } },
  ])('$running running / $pending pending', ({ running, pending, want }) => {
    expect(queueBadge({ running, pending })).toEqual(want);
  });
});

describe('queueKpis', () => {
  it.each([
    {
      running: 0,
      pending: 0,
      want: { workers: '0 / 4 WORKERS', workersClass: 'text-ok', workersSub: 'REAL-TIME DISPATCH', queued: '0 TURNS' },
    },
    {
      running: 1,
      pending: 1,
      want: { workers: '1 / 4 WORKERS', workersClass: 'text-accent', workersSub: '1 PROCESSING TURN', queued: '1 TURN' },
    },
    {
      running: 3,
      pending: 2,
      want: { workers: '3 / 4 WORKERS', workersClass: 'text-accent', workersSub: '3 PROCESSING TURNS', queued: '2 TURNS' },
    },
  ])('$running running / $pending pending', ({ running, pending, want }) => {
    expect(queueKpis({ running, pending })).toEqual(want);
  });
});

describe('taskCardModel', () => {
  it.each([
    {
      name: 'running discord task with a session',
      task: task({ session_id: 'session-1', retry_count: 2 }),
      want: {
        processing: true,
        status: 'processing',
        cardClass: 'task-card status-processing processing',
        statusLabel: 'Running',
        triggerType: 'discord',
        isDiscord: true,
        label: 'pilot',
        author: 'pilot',
        agentNorm: 'aerial',
        agentLabel: 'Aerial',
        summary: 'working',
        message: 'working',
        timerStart: '2026-11-08T11:59:00Z',
        retry: 2,
        session: 'session-1',
      },
    },
    {
      name: 'running discord task without started_at or author falls back cleanly',
      task: task({ started_at: '', session_id: '  ', author_name: '', agent: 'miorine' }),
      want: {
        processing: true,
        status: 'processing',
        cardClass: 'task-card status-processing processing',
        statusLabel: 'Running',
        triggerType: 'discord',
        isDiscord: true,
        label: 'Discord',
        author: 'System',
        agentNorm: 'miorine',
        agentLabel: 'Miorine',
        summary: 'working',
        message: 'working',
        timerStart: '2026-11-08T11:58:00Z',
        retry: 0,
        session: null,
      },
    },
    {
      name: 'vanadis task extracts quoted chunk title and omits message',
      task: task({
        trigger_type: 'vanadis',
        summary: 'Execute chunk "Fix Modal Seam" in aerial',
      }),
      want: {
        processing: true,
        status: 'processing',
        cardClass: 'task-card status-processing processing',
        statusLabel: 'Running',
        triggerType: 'vanadis',
        isDiscord: false,
        label: 'Vanadis · Fix Modal Seam',
        author: 'pilot',
        agentNorm: 'aerial',
        agentLabel: 'Aerial',
        summary: 'Execute chunk "Fix Modal Seam" in aerial',
        message: null,
        timerStart: '2026-11-08T11:59:00Z',
        retry: 0,
        session: null,
      },
    },
    {
      name: 'cron task extracts short colon prefix and omits message',
      task: task({
        trigger_type: 'cron',
        status: 'PENDING',
        summary: 'Morning Brief: check email and calendar',
        author_name: '',
      }),
      want: {
        processing: false,
        status: 'pending',
        cardClass: 'task-card status-pending pending',
        statusLabel: 'Queued',
        triggerType: 'cron',
        isDiscord: false,
        label: 'Schedule · Morning Brief',
        author: 'System',
        agentNorm: 'aerial',
        agentLabel: 'Aerial',
        summary: 'Morning Brief: check email and calendar',
        message: null,
        timerStart: null,
        retry: 0,
        session: null,
      },
    },
    {
      name: 'unknown status and unknown trigger with no text at all',
      task: task({ status: 'retrying', trigger_type: '', summary: '', prompt: '' }),
      want: {
        processing: false,
        status: 'unknown',
        cardClass: 'task-card status-unknown',
        statusLabel: 'retrying',
        triggerType: 'system',
        isDiscord: false,
        label: 'System',
        author: 'pilot',
        agentNorm: 'aerial',
        agentLabel: 'Aerial',
        summary: 'Agent Task',
        message: null,
        timerStart: null,
        retry: 0,
        session: null,
      },
    },
    {
      name: 'missing status reads Unknown and queued discord falls back to prompt',
      task: task({ status: '', summary: '' }),
      want: {
        processing: false,
        status: 'unknown',
        cardClass: 'task-card status-unknown',
        statusLabel: 'Unknown',
        triggerType: 'discord',
        isDiscord: true,
        label: 'pilot',
        author: 'pilot',
        agentNorm: 'aerial',
        agentLabel: 'Aerial',
        summary: 'draft the plan',
        message: 'draft the plan',
        timerStart: null,
        retry: 0,
        session: null,
      },
    },
  ])('$name', ({ task: t, want }) => {
    expect(taskCardModel(t)).toEqual(want);
  });

  it.each([
    { trigger_type: 'vanadis-restate', summary: 'Remediate "Fix CI"', wantLabel: 'Vanadis · Fix CI' },
    { trigger_type: 'build', summary: 'running chunk', wantLabel: 'Vanadis' },
    { trigger_type: 'heartbeat', summary: 'hourly check', wantLabel: 'Heartbeat' },
    { trigger_type: 'one_shot', summary: 'Follow up: dentist', wantLabel: 'Reminder · Follow up' },
    { trigger_type: 'oneshot', summary: 'ping later', wantLabel: 'Reminder' },
    { trigger_type: 'http', summary: 'incoming hook', wantLabel: 'Webhook' },
    { trigger_type: 'api', summary: 'external trigger', wantLabel: 'Webhook' },
    { trigger_type: 'webhook', summary: 'github event', wantLabel: 'Webhook' },
    { trigger_type: 'event', summary: 'state change', wantLabel: 'Event' },
    { trigger_type: 'event_watch', summary: 'PR watch: #42', wantLabel: 'Event · PR watch' },
    { trigger_type: 'watch', summary: 'camera alert', wantLabel: 'Event' },
    { trigger_type: 'custom_unknown', summary: 'opaque source', wantLabel: 'System' },
  ])('normalizes backend trigger alias $trigger_type to $wantLabel without message preview', ({ trigger_type, summary, wantLabel }) => {
    const model = taskCardModel(task({ trigger_type, summary }));
    expect(model.isDiscord).toBe(false);
    expect(model.message).toBeNull();
    expect(model.label).toBe(wantLabel);
    expect(model.triggerType).toBe(trigger_type);
  });
});
