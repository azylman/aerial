import { type HandbookCategory, skeletonPage } from './types';

export const SECURITY_CATEGORY: HandbookCategory = {
  id: 'security',
  number: 4,
  title: 'Security & Guardrails',
  summary:
    'Read-only mounts, fail-closed GitHub push proxy, multi-layer secret redaction, pre-tool hooks, and RBAC.',
  pages: [
    skeletonPage(
      'read-only-workspaces',
      'Read-Only Mounts & Scratch Workspaces',
      'Enforcing immutable mounted repositories and isolating all mutations inside ephemeral scratch clones.'
    ),
    skeletonPage(
      'github-push-proxy',
      'Loopback GitHub Egress & Git Push Proxy',
      'Scanning outbound pushes for leaked credentials and mediating GitHub API access over loopback.'
    ),
    skeletonPage(
      'secret-redaction',
      'Secret Scrubbing & Telemetry Redaction',
      'Stripping sensitive tokens from child environments, logs, GitOps output, and OpenTelemetry spans.'
    ),
    skeletonPage(
      'hook-guard-rbac',
      'Pre-Tool hook-guard & Admin RBAC',
      'Compiled Go pre-tool interception combined with multi-user admin privilege boundary enforcement.'
    ),
  ],
};
