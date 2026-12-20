import { useState, type ReactNode } from 'react';

export interface FactoryStage {
  id: number;
  title: string;
  subtitle: string;
  component: string;
  whatHappens: readonly string[];
  guardrails: readonly string[];
}

export const FACTORY_STAGES: readonly FactoryStage[] = [
  {
    id: 1,
    title: 'Shared Task List',
    subtitle: 'Dependency-aware backlog and atomic agent claims',
    component: 'Vikunja + PostgreSQL 19',
    whatHappens: [
      'Worker agents claim ready tasks atomically from a shared dependency graph.',
      'Hybrid text and vector search (pgvector) matches related epics, bugs, and prior context.',
      'Out-of-scope findings park back into the task list without losing lineage across sessions.',
    ],
    guardrails: [
      'Atomic claims prevent two workers from editing the same task.',
      'Backlog state and dependency links survive daemon restarts and session rotations.',
    ],
  },
  {
    id: 2,
    title: 'Isolated Branch & Pre-PR Review',
    subtitle: 'Disposable worktrees, domain skills, and parallel pre-PR audits',
    component: 'Worktrees + Engineering Skills + Review Panel',
    whatHappens: [
      'Workers load domain skills for Go, system design, React UI, MCP, and docs in a disposable clone.',
      'A parallel subagent panel audits architecture, security, and test coverage before any push.',
      'Local lint, build, and test checks must pass before the worker opens a pull request.',
    ],
    guardrails: [
      'Live cluster repositories stay mounted strictly read-only.',
      'Secrets are scrubbed from child-process environments before any agent spawns.',
    ],
  },
  {
    id: 3,
    title: 'Parallel Multi-PR Pipeline',
    subtitle: 'Durable cross-repo orchestration with live steering',
    component: 'Restate + NATS JetStream',
    whatHappens: [
      'Build orchestration skills fan large features into dependency-ordered pull requests across repositories.',
      'Restate virtual objects coordinate parallel worker agents and allow live steering mid-build.',
      'Pull request events automatically start downstream chunks as soon as upstream PRs merge.',
    ],
    guardrails: [
      'Durable RocksDB state machines prevent duplicate chunk runs across pod restarts.',
      'Replay-safe execution resumes in-flight builds without manual operator handoffs.',
    ],
  },
  {
    id: 4,
    title: 'CI & Adversarial Review',
    subtitle: 'Automated test suites and an independent code review panel',
    component: 'GitHub Actions + RoboRev',
    whatHappens: [
      'GitHub Actions runs unit tests, coverage gates, and declarative schema linting on every pull request.',
      'An independent CI code review panel inspects the diff for bugs, regressions, and policy gaps.',
      'Green status checks and review approval authorize automatic squash-merge.',
    ],
    guardrails: [
      'Branch protection rulesets enforce required status checks on every repository.',
      'Image publishing and secret-bearing jobs stay restricted to same-repo branches and main.',
    ],
  },
  {
    id: 5,
    title: 'Continuous Deployment & Self-Healing',
    subtitle: 'Automatic GitOps rollout on merge or autonomous branch repair',
    component: 'Webhooks + Flux + Restate',
    whatHappens: [
      'Merged pull requests update image tags and trigger an immediate cluster rollout.',
      'When CI or review fails, webhooks wake a worker with the failure logs and file coordinates.',
      'The worker patches the branch in an isolated worktree and pushes a verified fix automatically.',
    ],
    guardrails: [
      'Zero plaintext tokens are written to disk or exposed in deployment logs.',
      'Last Known Good Configuration stays active in memory if a bad config ever lands.',
    ],
  },
];

const STAGE_ICONS: Readonly<Record<number, ReactNode>> = {
  1: (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="3" y="4" width="18" height="16" rx="2" />
      <line x1="8" y1="9" x2="16" y2="9" />
      <line x1="8" y1="13" x2="16" y2="13" />
      <line x1="8" y1="17" x2="12" y2="17" />
    </svg>
  ),
  2: (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <circle cx="6" cy="6" r="3" />
      <circle cx="18" cy="18" r="3" />
      <path d="M6 9v6a3 3 0 0 0 3 3h6" />
      <path d="M18 15V9a3 3 0 0 0-3-3h-3" />
    </svg>
  ),
  3: (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2" />
    </svg>
  ),
  4: (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
      <polyline points="9 12 11 14 15 10" />
    </svg>
  ),
  5: (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="23 4 23 10 17 10" />
      <polyline points="1 20 1 14 7 14" />
      <path d="M3.51 9a9 9 0 0 1 14.85-3.36L23 10M1 14l4.64 4.36A9 9 0 0 0 20.49 15" />
    </svg>
  ),
};

const LOOP_ICON: ReactNode = (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <polyline points="23 4 23 10 17 10" />
    <polyline points="1 20 1 14 7 14" />
    <path d="M3.51 9a9 9 0 0 1 14.85-3.36L23 10M1 14l4.64 4.36A9 9 0 0 0 20.49 15" />
  </svg>
);

export function FactoryStepper() {
  const [activeStageId, setActiveStageId] = useState<number>(1);
  const [remediationMode, setRemediationMode] = useState<boolean>(false);

  const currentStage = FACTORY_STAGES.find((s) => s.id === activeStageId) ?? FACTORY_STAGES[0]!;

  const handleNext = () => {
    setActiveStageId((prev) => Math.min(prev + 1, FACTORY_STAGES.length));
  };

  const handlePrev = () => {
    setActiveStageId((prev) => Math.max(prev - 1, 1));
  };

  return (
    <div className="factory-stepper-container" data-testid="factory-stepper">
      <div className="factory-stepper-header">
        <div className="section-eyebrow">Software Factory · Continuous CI/CD Pipeline</div>
        <h2 className="section-title">Autonomous Software Factory</h2>
        <p className="section-subtitle">
          Every change Aerial authors—from a new homelab service or sidecar to a config update—moves through the same
          five-stage CI/CD pipeline from shared task list to live Flux rollout on your cluster, with automatic branch repair when CI or review fails.
        </p>

        <div className="stepper-mode-controls">
          <button
            type="button"
            className={`btn-secondary mode-toggle-btn ${remediationMode ? 'active-remediation' : ''}`}
            onClick={() => setRemediationMode(!remediationMode)}
            data-testid="toggle-remediation"
            aria-pressed={remediationMode}
          >
            {LOOP_ICON}
            <span>{remediationMode ? 'Hide Self-Healing Loop' : 'Show Self-Healing Loop'}</span>
          </button>
          <a
            href="#skill-refinement"
            className="btn-secondary mode-toggle-btn"
            data-testid="factory-skills-link"
          >
            <span>Explore 8 Engineering Skills ↓</span>
          </a>
        </div>
      </div>

      {/* Remediation Flow Callout Banner */}
      {remediationMode ? (
        <div className="remediation-banner" data-testid="remediation-banner">
          <div className="banner-icon" aria-hidden="true">
            {STAGE_ICONS[5]}
          </div>
          <div className="banner-content">
            <h3 className="banner-title">Autonomous Self-Healing Loop</h3>
            <p className="banner-text">
              When CI or the code review panel flags an issue, a webhook wakes a worker with the failure logs to patch
              the branch, re-run checks, and roll out via Flux automatically.
            </p>
            <div className="remediation-diagram-pills">
              <span className="diagram-pill pill-fail">CI / Review Fails</span>
              <span className="diagram-arrow" aria-hidden="true">➔</span>
              <span className="diagram-pill pill-wake">Webhook Wake</span>
              <span className="diagram-arrow" aria-hidden="true">➔</span>
              <span className="diagram-pill pill-scratch">Isolated Fix</span>
              <span className="diagram-arrow" aria-hidden="true">➔</span>
              <span className="diagram-pill pill-retry">Auto Re-Verify</span>
              <span className="diagram-arrow" aria-hidden="true">➔</span>
              <span className="diagram-pill pill-success">Flux Rollout</span>
            </div>
          </div>
        </div>
      ) : null}

      {/* Stepper Progress Bar */}
      <div className="stepper-progress-bar" role="tablist" aria-label="Software Factory Stages">
        {FACTORY_STAGES.map((stage) => {
          const isActive = stage.id === activeStageId;
          const isDone = stage.id < activeStageId;

          return (
            <button
              key={stage.id}
              type="button"
              role="tab"
              aria-selected={isActive}
              aria-controls="stage-detail-content"
              className={`stage-step-btn ${isActive ? 'active' : ''} ${isDone ? 'completed' : ''}`}
              onClick={() => setActiveStageId(stage.id)}
              data-testid={`stage-btn-${stage.id}`}
            >
              <div className="step-circle" aria-hidden="true">
                {isDone ? '✓' : stage.id}
              </div>
              <div className="step-info">
                <span className="step-number">STAGE {stage.id}</span>
                <span className="step-label">{stage.title}</span>
              </div>
            </button>
          );
        })}
      </div>

      {/* Stage Inspection Details Card */}
      <div
        className="stage-detail-card"
        id="stage-detail-content"
        role="tabpanel"
        data-testid="stage-detail-content"
      >
        <div className="stage-detail-header">
          <div className="stage-header-title-group">
            <span className="stage-big-icon" aria-hidden="true">
              {STAGE_ICONS[currentStage.id]}
            </span>
            <div>
              <span className="stage-component-tag">{currentStage.component}</span>
              <h3 className="stage-card-title">
                Stage {currentStage.id}: {currentStage.title}
              </h3>
              <p className="stage-card-subtitle">{currentStage.subtitle}</p>
            </div>
          </div>

          <div className="stage-nav-actions">
            <button
              type="button"
              className="btn-secondary nav-btn"
              onClick={handlePrev}
              disabled={activeStageId === 1}
              aria-label="Previous Stage"
              data-testid="prev-stage-btn"
            >
              ← Previous
            </button>
            <button
              type="button"
              className="btn-primary nav-btn"
              onClick={handleNext}
              disabled={activeStageId === FACTORY_STAGES.length}
              aria-label="Next Stage"
              data-testid="next-stage-btn"
            >
              Next →
            </button>
          </div>
        </div>

        <div className="stage-grid-sections">
          <div className="stage-grid-col" data-testid="stage-what-happens">
            <h4 className="col-heading">What Happens</h4>
            <ul className="stage-item-list">
              {currentStage.whatHappens.map((item) => (
                <li key={item}>{item}</li>
              ))}
            </ul>
          </div>

          <div className="stage-grid-col highlight-col" data-testid="stage-guardrails">
            <h4 className="col-heading">Guardrails</h4>
            <ul className="stage-item-list">
              {currentStage.guardrails.map((item) => (
                <li key={item}>{item}</li>
              ))}
            </ul>
          </div>
        </div>
      </div>
    </div>
  );
}
