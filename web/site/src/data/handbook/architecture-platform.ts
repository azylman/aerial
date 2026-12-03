import { type HandbookPage, skeletonPage } from './types';

export const ARCHITECTURE_PLATFORM_PAGES: readonly HandbookPage[] = [
  skeletonPage(
    'two-repo-gitops',
    'Two-Repo GitOps Philosophy',
    'Separating the generic open-source engine repository from private user configuration, rules, and cluster manifests.'
  ),
  skeletonPage(
    'gateway-routing',
    'Gateway Routing & Service Discovery',
    'NGINX Gateway Fabric routing, CoreDNS internal resolution, and LAN versus edge ingress separation.'
  ),
  skeletonPage(
    'state-and-durability',
    'PostgreSQL 19 & Restate Durable Execution',
    'CloudNativePG PostgreSQL 19 with pgvector paired with Restate durable workflows and virtual objects.'
  ),
  skeletonPage(
    'event-backbone',
    'NATS JetStream Event Backbone',
    'Durable cluster streams, consumer reconciliation, and decoupled event-driven service communication.'
  ),
];
