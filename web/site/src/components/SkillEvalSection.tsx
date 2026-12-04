import type { ReactNode } from 'react';

export interface SkillEvalStage {
  id: string;
  title: string;
  badge: string;
  summary: string;
  bullets: readonly string[];
}

export interface ChaosSuite {
  id: string;
  name: string;
  subtitle: string;
  scenarios: string;
  description: string;
}

export const SKILL_EVAL_STAGES: readonly SkillEvalStage[] = [
  {
    id: 'sterile-sandbox',
    title: 'Clean-Room A/B Trials',
    badge: 'Evaluator · Control vs. Treatment',
    summary: 'The Evaluator runs every baseline and candidate skill trial in an isolated sandbox on operator-configured OCI images.',
    bullets: [
      'Fresh isolated workspaces, disposable dependencies, and injected rrsi-trial runners spin up for every run.',
      'Zero state, history, or credentials leak between trials or from the host cluster.',
      'Every improvement is measured head-to-head against the baseline — never guessed.',
    ],
  },
  {
    id: 'chaos-grading',
    title: 'Black-Box Behavioral Grading',
    badge: 'Evaluator · Behavioral Verification',
    summary: 'Pluggable domain verifiers test outputs against real end-to-end checks, grading whether the work holds up.',
    bullets: [
      'External domain suites verify runtime behavior, edge cases, and failure resilience instead of string-matching code.',
      'Each skill brings its own reproducible scenarios, from API correctness to fault injection.',
      'Structured failure traces pinpoint root causes so revisions fix real engineering gaps.',
    ],
  },
  {
    id: 'targeted-revision',
    title: 'Regularized Skill Proposals',
    badge: 'Proposer & Critic · Non-Overfitting Edits',
    summary: 'The Proposer drafts tight, bounded skill edits from clustered failures while the Critic blocks domain leakage.',
    bullets: [
      'Missing invariants, edge-case traps, and ordering bugs turn directly into clearer guidance.',
      'The Critic enforces domain denylists and diff guards on an isolated, reviewable branch.',
      'Operators trigger and inspect sweeps on demand — skills are refined with evidence, never silently mutated.',
    ],
  },
  {
    id: 'pareto-promotion',
    title: 'Cross-Engine Promotion Gate',
    badge: 'Selector · Claude · Codex · Antigravity · Muse',
    summary: 'The Selector only promotes a skill update when it advances the Pareto frontier without regressing another engine.',
    bullets: [
      'Benchmarks every candidate across Claude Code, OpenAI Codex, Google Antigravity, and Muse Code.',
      'Changes must advance the multi-engine Pareto frontier — preventing overfitting to one model.',
      'Winning revisions open a normal pull request with full per-engine trial artifacts attached.',
    ],
  },
];

export const SKILL_EVAL_SUITES: readonly ChaosSuite[] = [
  {
    id: 'pulse-chaos',
    name: 'Pulse',
    subtitle: 'Durable Job Scheduler',
    scenarios: '9 chaos tests',
    description: 'Tested under mid-flight restarts, duplicate deliveries, and clock skew.',
  },
  {
    id: 'forge-chaos',
    name: 'Forge',
    subtitle: 'Build & DAG Orchestrator',
    scenarios: '11 chaos tests',
    description: 'Tested under event replay, parallel fan-out contention, and worker crashes.',
  },
  {
    id: 'crucible-chaos',
    name: 'Crucible',
    subtitle: 'Multi-Repo Release Train',
    scenarios: '10 chaos tests',
    description: 'Tested under bursty webhooks, rate-limited status cards, and concurrent locks.',
  },
];

const SKILL_EVAL_ICONS: Readonly<Record<string, ReactNode>> = {
  'sterile-sandbox': (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z" />
      <polyline points="3.27 6.96 12 12.01 20.73 6.96" />
      <line x1="12" y1="22.08" x2="12" y2="12" />
    </svg>
  ),
  'chaos-grading': (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="22 12 18 12 15 21 9 3 6 12 2 12" />
    </svg>
  ),
  'targeted-revision': (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <circle cx="18" cy="18" r="3" />
      <circle cx="6" cy="6" r="3" />
      <path d="M13 6h3a2 2 0 0 1 2 2v7" />
      <line x1="6" y1="9" x2="6" y2="21" />
    </svg>
  ),
  'pareto-promotion': (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <line x1="18" y1="20" x2="18" y2="10" />
      <line x1="12" y1="20" x2="12" y2="4" />
      <line x1="6" y1="20" x2="6" y2="14" />
    </svg>
  ),
};

export function SkillEvalSection() {
  return (
    <div className="skill-eval-section-container" data-testid="skill-eval-section">
      <div className="skill-eval-section-header">
        <div className="section-eyebrow">Regularized Recursive Self-Improvement (RRSI)</div>
        <h2 className="section-title">Self-Improving Skills via RRSI</h2>
        <p className="section-subtitle">
          Most AI tools ship static prompt files and hope they generalize. Based on{' '}
          <a
            href="https://github.com/google-research/rrsi"
            className="skill-eval-rrsi-link"
            target="_blank"
            rel="noopener noreferrer"
            data-testid="skill-eval-rrsi-link"
          >
            Google&apos;s RRSI process ↗
          </a>
          , Aerial evolves skills through clean-room A/B evals and bounded failure-driven edits. Only changes that
          generalize across engines ship — the same loop used to harden built-in skills like system design.
        </p>
      </div>

      <div className="skill-eval-stages-grid">
        {SKILL_EVAL_STAGES.map((stage) => (
          <article key={stage.id} className="skill-eval-stage-card" data-testid={`skill-eval-stage-${stage.id}`}>
            <div className="skill-eval-card-top">
              <span className="skill-eval-icon-box" aria-hidden="true">
                {SKILL_EVAL_ICONS[stage.id]}
              </span>
              <div className="skill-eval-card-headings">
                <span className="skill-eval-card-badge">{stage.badge}</span>
                <h3 className="skill-eval-card-title">{stage.title}</h3>
              </div>
            </div>

            <p className="skill-eval-card-summary">{stage.summary}</p>

            <ul className="stage-item-list">
              {stage.bullets.map((bullet) => (
                <li key={bullet}>{bullet}</li>
              ))}
            </ul>
          </article>
        ))}
      </div>

      <div className="skill-eval-suites-strip" data-testid="skill-eval-suites">
        <div className="skill-eval-suites-header">
          <span className="skill-eval-suites-eyebrow">
            In Practice · Pluggable External RRSI Domains (
            <a
              href="https://github.com/azylman/aerial-rrsi-domains"
              className="skill-eval-rrsi-link"
              target="_blank"
              rel="noopener noreferrer"
              data-testid="skill-eval-domains-link"
            >
              aerial-rrsi-domains ↗
            </a>
            )
          </span>
        </div>
        <div className="skill-eval-suites-grid">
          {SKILL_EVAL_SUITES.map((suite) => (
            <div key={suite.id} className="skill-eval-suite-card" data-testid={`skill-eval-suite-${suite.id}`}>
              <div className="skill-eval-suite-top">
                <span className="skill-eval-suite-spec">{suite.name}</span>
                <span className="skill-eval-suite-scenarios">{suite.scenarios}</span>
              </div>
              <div className="skill-eval-suite-runner">{suite.subtitle}</div>
              <p className="skill-eval-suite-desc">{suite.description}</p>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
