import { type HandbookCategory, skeletonPage } from './types';

export const OPERATIONS_CATEGORY: HandbookCategory = {
  id: 'operations',
  number: 3,
  title: 'Day-2 Operations',
  summary:
    'Monitor unified telemetry, scale across heterogeneous nodes, run upgrades and backups with LKGC fallback, and troubleshoot issues.',
  pages: [
    skeletonPage(
      'observability',
      'Observability (Metrics, Logs & Traces)',
      'Unified telemetry with VictoriaMetrics, VictoriaLogs, VictoriaTraces, OpenTelemetry, and Grafana.'
    ),
    skeletonPage(
      'multi-node-scaling',
      'Multi-Node Scaling (cluster-overrides.yaml)',
      'Expanding from a single node to dedicated storage, GPU compute, and kiosk nodes via declarative overrides.'
    ),
    skeletonPage(
      'upgrades-backups-lkgc',
      'Upgrades, Backups & LKGC Fallback',
      'Safe rolling upgrades, PostgreSQL backup strategies, and Last Known Good Configuration recovery.'
    ),
    skeletonPage(
      'troubleshooting',
      'Troubleshooting & Recovery',
      'Diagnosing failed turns, stalled reconciliations, and service degradations with logs, metrics, and traces.'
    ),
  ],
};
