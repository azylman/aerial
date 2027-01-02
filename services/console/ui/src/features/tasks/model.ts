import type { ActiveTaskStatus } from '../../api/types';
import type { BadgeTone, IconName } from '@aerial/ui';

// Pure view models for the active task queue.
// Components select primitives or reconciled task objects and derive everything else here.

export interface QueueCounts {
  readonly running: number;
  readonly pending: number;
}

export function queueCounts(tasks: readonly ActiveTaskStatus[] | null): QueueCounts {
  let running = 0;
  let pending = 0;
  for (const task of tasks ?? []) {
    if (task.status === 'PROCESSING') running++;
    else if (task.status === 'PENDING') pending++;
  }
  return { running, pending };
}

export interface BadgeModel {
  readonly icon: IconName | null;
  readonly text: string;
  readonly className: string;
}

export interface QueueBadgeModel {
  readonly icon: IconName | null;
  readonly text: string;
  readonly tone: BadgeTone;
}

/** The `N RUNNING (+M QUEUED)` section badge shared by the telemetry and tasks views. */
export function queueBadge({ running, pending }: QueueCounts): QueueBadgeModel {
  if (running > 0) {
    return {
      icon: 'bolt',
      text: `${running} RUNNING${pending > 0 ? ` (+${pending} QUEUED)` : ''}`,
      tone: 'accent',
    };
  }
  if (pending > 0) return { icon: 'hourglass', text: `${pending} IN QUEUE`, tone: 'warn' };
  return { icon: null, text: '0 IN PROGRESS', tone: 'neutral' };
}

export interface QueueKpis {
  readonly workers: string;
  readonly workersClass: string;
  readonly workersSub: string;
  readonly queued: string;
}

/** Tasks dashboard KPI texts (tasks-kpi-workers, tasks-kpi-workers-sub, tasks-kpi-queued). */
export function queueKpis({ running, pending }: QueueCounts): QueueKpis {
  return {
    workers: `${running} / 4 WORKERS`,
    workersClass: running > 0 ? 'text-accent' : 'text-ok',
    workersSub: running > 0 ? `${running} PROCESSING TURN${running > 1 ? 'S' : ''}` : 'REAL-TIME DISPATCH',
    queued: `${pending} TURN${pending === 1 ? '' : 'S'}`,
  };
}

export interface TaskCardModel {
  readonly processing: boolean;
  readonly status: 'processing' | 'pending' | 'unknown';
  readonly cardClass: string;
  readonly statusLabel: string;
  readonly triggerType: string;
  readonly isDiscord: boolean;
  readonly label: string;
  readonly author: string;
  readonly agentNorm: string;
  readonly agentLabel: string;
  readonly summary: string;
  /** Message preview shown only for Discord turns; null for non-Discord turns. */
  readonly message: string | null;
  /** Start time for the elapsed ticker; null when the task is not running. */
  readonly timerStart: string | null;
  readonly retry: number;
  readonly session: string | null;
}

function triggerKind(triggerType: string): string {
  if (triggerType === 'vanadis' || triggerType.startsWith('vanadis-') || triggerType === 'build') {
    return 'Vanadis';
  }
  switch (triggerType) {
    case 'cron':
      return 'Schedule';
    case 'heartbeat':
      return 'Heartbeat';
    case 'reminder':
    case 'one_shot':
    case 'oneshot':
      return 'Reminder';
    case 'http':
    case 'api':
    case 'webhook':
      return 'Webhook';
    case 'event':
    case 'event_watch':
    case 'watch':
      return 'Event';
    default:
      return 'System';
  }
}

function nonDiscordLabel(triggerType: string, summary: string): string {
  const kind = triggerKind(triggerType);
  const raw = summary.trim();
  const quoted = /"([^"]+)"/.exec(raw);
  if (quoted?.[1]) return `${kind} · ${quoted[1]}`;
  const colonIdx = raw.indexOf(':');
  if (colonIdx > 0 && colonIdx <= 32) return `${kind} · ${raw.slice(0, colonIdx)}`;
  return kind;
}

/** One task row's display fields. */
export function taskCardModel(task: ActiveTaskStatus): TaskCardModel {
  const processing = task.status === 'PROCESSING';
  const pending = task.status === 'PENDING';
  const status = processing ? 'processing' : pending ? 'pending' : 'unknown';
  const triggerType = (task.trigger_type || '').trim().toLowerCase() || 'system';
  const isDiscord = triggerType === 'discord';
  const session = typeof task.session_id === 'string' && task.session_id.trim() !== '' ? task.session_id : null;
  const start = task.started_at || task.created_at;
  const author = task.author_name || 'System';
  const summary = task.summary || task.prompt || 'Agent Task';
  const agentNorm = (task.agent ?? '').trim().toLowerCase() || 'aerial';
  const agentLabel = agentNorm.charAt(0).toUpperCase() + agentNorm.slice(1);
  return {
    processing,
    status,
    cardClass: processing
      ? 'task-card status-processing processing'
      : pending
        ? 'task-card status-pending pending'
        : 'task-card status-unknown',
    statusLabel: processing ? 'Running' : pending ? 'Queued' : (task.status || 'Unknown'),
    triggerType,
    isDiscord,
    label: isDiscord ? (task.author_name || 'Discord') : nonDiscordLabel(triggerType, summary),
    author,
    agentNorm,
    agentLabel,
    summary,
    message: isDiscord ? summary : null,
    timerStart: processing && start ? start : null,
    retry: Number(task.retry_count) || 0,
    session,
  };
}
