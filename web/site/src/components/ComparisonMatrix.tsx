export interface DimensionComparison {
  dimension: string;
  homelab: string;
  factory: string;
  agent: string;
  aerial: string;
}

export const DIMENSIONS: readonly DimensionComparison[] = [
  {
    dimension: 'Primary Architecture',
    homelab: 'Declarative GitOps or container app dashboards',
    factory: 'Multi-CLI sandboxes, agent task boards, or standalone CI triage runners',
    agent: 'Chat daemon or long-polling desktop service',
    aerial: 'Unified k3s GitOps platform + durable execution + always-on chat, voice, and phone agents',
  },
  {
    dimension: 'Stateful Orchestration',
    homelab: 'Kubernetes controllers or Docker Swarm',
    factory: 'In-process runners, Docker sandboxes, or app-level ticket stores',
    agent: 'Local SQLite or filesystem session files',
    aerial: 'Crash-safe durable virtual objects + persistent event streaming across cluster nodes',
  },
  {
    dimension: 'Delivery & Backlog',
    homelab: 'Manual human commits and pull request reviews',
    factory: 'Issue graphs, shared agent boards, or SOP workflow graphs',
    agent: 'Conversational chat reminders or simple tasks',
    aerial: 'Shared task graph with atomic agent claims and hybrid semantic search',
  },
  {
    dimension: 'Multi-PR Workflows',
    homelab: 'Manual multi-repository coordination',
    factory: 'Single-PR delivery loops or manual multi-repo rollout coordination',
    agent: 'Subagents without cross-repository coordination',
    aerial: 'Durable DAG pipelines coordinating parallel workers and cross-repo PR rollouts',
  },
  {
    dimension: 'Deployment & Self-Healing',
    homelab: 'GitOps sync alerts with manual triage',
    factory: 'Stops at the PR or point-tool CI triage without live cluster GitOps',
    agent: 'No built-in Kubernetes delivery',
    aerial: 'Push GitOps with immediate cluster rollouts and autonomous CI remediation',
  },
  {
    dimension: 'Observability',
    homelab: 'Cluster Grafana and Prometheus monitoring',
    factory: 'Command-line logs or local task inspectors',
    agent: 'Chat logs or terminal output',
    aerial: 'Unified metrics, logs, traces, and agent transcripts queryable by both humans and agents',
  },
  {
    dimension: 'Security & Guardrails',
    homelab: 'Standard Linux and Kubernetes access controls',
    factory: 'Container sandboxes or workspace boundaries',
    agent: 'Direct tool execution or prompt-only guardrails',
    aerial: 'Loopback git push proxy with secret scanning, read-only mounts, env scrubbing, and pre-tool hooks',
  },
];

export function ComparisonMatrix() {
  return (
    <div className="comparison-container" data-testid="comparison-matrix">
      <div className="comparison-header">
        <div className="section-eyebrow">Market Positioning</div>
        <h2 className="section-title">Why Aerial &amp; How It Compares</h2>
        <p className="section-subtitle">
          GitOps platforms lack autonomous coding agents. Standalone coding agents lack production clusters. Aerial unifies
          platform infrastructure, software delivery, and autonomous agents.
        </p>
      </div>

      <div className="matrix-table-wrapper" data-testid="comparison-table">
        <div className="matrix-grid">
          <div className="matrix-row matrix-header-row">
            <div className="matrix-cell cell-dimension">Capability Dimension</div>
            <div className="matrix-cell cell-competitor">Homelab &amp; PaaS</div>
            <div className="matrix-cell cell-competitor">Software Factories</div>
            <div className="matrix-cell cell-competitor">AI Agents</div>
            <div className="matrix-cell cell-aerial">AERIAL (Closed-Loop)</div>
          </div>

          {DIMENSIONS.map((dim, idx) => (
            <div key={dim.dimension} className="matrix-row" data-testid={`matrix-row-${idx}`}>
              <div className="matrix-cell cell-dimension">
                <strong>{dim.dimension}</strong>
              </div>
              <div className="matrix-cell cell-competitor">{dim.homelab}</div>
              <div className="matrix-cell cell-competitor">{dim.factory}</div>
              <div className="matrix-cell cell-competitor">{dim.agent}</div>
              <div className="matrix-cell cell-aerial highlight-aerial">{dim.aerial}</div>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
