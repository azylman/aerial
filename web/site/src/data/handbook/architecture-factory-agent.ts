import { type HandbookPage, skeletonPage } from './types';

export const ARCHITECTURE_FACTORY_AGENT_PAGES: readonly HandbookPage[] = [
  skeletonPage(
    'task-graph',
    'Shared Task Graph & DAG Queue',
    'Dependency-aware backlog tracking, ready queues, and semantic task search backed by Vikunja.'
  ),
  skeletonPage(
    'tiered-review',
    'Tiered Complexity & Code Review Panel',
    'Routing changes across Tiers 0 to 3 with automated multi-agent plan and diff review panels.'
  ),
  skeletonPage(
    'multi-pr-orchestration',
    'Multi-PR Cross-Repo Orchestration',
    'Coordinating ordered multi-chunk builds across engine, configuration, and sidecar repositories.'
  ),
  skeletonPage(
    'ci-cd-gitops',
    'Declarative Migrations, CI & GitOps Deploy',
    'Declarative Atlas schema migrations, GitHub Actions verification, and push-triggered Flux CD rollouts.'
  ),
  skeletonPage(
    'ingress-and-sessions',
    'Stateless Ingress & Durable Sessions',
    'Handling Discord, voice, and prompt ingress with crash-resilient Restate thread and dispatch sessions.'
  ),
  skeletonPage(
    'cognitive-memory',
    'Hybrid RRF Memory & Dreaming',
    'Reciprocal Rank Fusion semantic recall, memory reinforcement, and periodic dreaming consolidation.'
  ),
];
