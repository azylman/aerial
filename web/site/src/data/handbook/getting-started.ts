import { type HandbookCategory, skeletonPage } from './types';

export const GETTING_STARTED_CATEGORY: HandbookCategory = {
  id: 'getting-started',
  number: 1,
  title: 'Getting Started',
  summary:
    'Understand the closed-loop thesis, bootstrap a k3s cluster, wire secrets, configure config.yaml, and complete your first hour.',
  pages: [
    skeletonPage(
      'closed-loop-thesis',
      'Architecture & Closed-Loop Thesis',
      'How Aerial unifies a self-hosted application platform, autonomous software factory, and multimodal AI agent into one closed loop.'
    ),
    skeletonPage(
      'cluster-bootstrap',
      'Prerequisites & Cluster Bootstrap',
      'Hardware prerequisites, single-node k3s installation, and initial Flux CD reconciliation.'
    ),
    skeletonPage(
      'secrets-and-auth',
      'Infisical Secrets & CLI Auth',
      'Provisioning Infisical machine identities, External Secrets syncing, and authenticating agent CLIs.'
    ),
    skeletonPage(
      'configuration',
      'Configuration Reference (config.yaml)',
      'Declarative service settings, model selection, channel wake modes, and MCP server registration.'
    ),
    skeletonPage(
      'first-hour',
      'First-Hour Walkthrough',
      'Verifying cluster health, sending your first Discord turn, and shipping your first automated pull request.'
    ),
  ],
};
