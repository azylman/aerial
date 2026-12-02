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
  spec: string;
  name: string;
  runner: string;
  scenarios: string;
  description: string;
}

export const SKILL_EVAL_STAGES: readonly SkillEvalStage[] = [
  {
    id: 'sterile-sandbox',
    title: 'Sterile A/B Sandboxes',
    badge: 'bubblewrap + Ephemeral Sidecars',
    summary: 'Control and treatment runs execute in isolated --clearenv bubblewrap pods with zero state leakage.',
    bullets: [
      'Each trial pairs a baseline run against a candidate SKILL.md revision under identical prompts and budgets.',
      'Disposable emptyDir Postgres, NATS, and Restate sidecars spin up per job so prior runs never contaminate results.',
      'Host repositories and credentials remain unreachable outside the sandbox boundary.',
    ],
  },
  {
    id: 'chaos-grading',
    title: 'Black-Box Chaos Grading',
    badge: 'Pulse · Forge · Crucible',
    summary: 'Generated workspaces are compiled and graded against deterministic black-box chaos scenarios.',
    bullets: [
      'Graders exercise real crash recovery, Restate replay safety, lock contention, and JetStream event coalescing.',
      'Scoring checks observable wire behavior and durability invariants rather than string-matching generated code.',
      'Every failure captures structured diagnostics so revisions target root causes instead of symptoms.',
    ],
  },
  {
    id: 'targeted-revision',
    title: 'Targeted SKILL.md Revisions',
    badge: 'eval-evolve + Loopback Git Proxy',
    summary: 'Cross-engine failure analysis proposes focused skill edits on isolated eval/* branches.',
    bullets: [
      'Failures from all engines are clustered to identify missing runbook guidance, traps, or ordering invariants.',
      'Candidate edits stay scoped to SKILL.md playbooks and push through the loopback git proxy with scrubbed credentials.',
      'Operators trigger and inspect sweeps on demand — skills are empirically refined, never silently self-mutated.',
    ],
  },
  {
    id: 'pareto-promotion',
    title: 'Multi-Engine Pareto Promotion',
    badge: 'Claude · Codex · Antigravity · Muse',
    summary: 'Chained Restate action builds promote candidates only when they advance the frontier without regressions.',
    bullets: [
      'Each candidate is re-benchmarked across Claude Code, Codex, Google Antigravity, and Muse Code.',
      'A revision advances the Pareto frontier only when it improves outcomes across engines without regressing peers.',
      'Winning revisions open a reviewable pull request with full per-engine trial artifacts attached.',
    ],
  },
];

export const SKILL_EVAL_SUITES: readonly ChaosSuite[] = [
  {
    id: 'pulse-chaos',
    spec: 'Spec 01',
    name: 'Pulse',
    runner: 'pulse-chaos',
    scenarios: 'C1–C9',
    description: 'Durable job scheduler & event-watch service tested under restarts, duplicate deliveries, and clock skew.',
  },
  {
    id: 'forge-chaos',
    spec: 'Spec 02',
    name: 'Forge',
    runner: 'forge-chaos',
    scenarios: 'D1–D11',
    description: 'Multi-step build & DAG orchestrator with JetStream event ingestion, fan-out contention, and replay safety.',
  },
  {
    id: 'crucible-chaos',
    spec: 'Spec 04',
    name: 'Crucible',
    runner: 'crucible-chaos',
    scenarios: 'R1–R10',
    description: 'Multi-repo release train & rate-limited live status card orchestrator under bursty webhooks and retries.',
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
        <div className="section-eyebrow">Empirical Skill Refinement</div>
        <h2 className="section-title">Chaos-Benchmarked SKILL.md Runbooks</h2>
        <p className="section-subtitle">
          Built-in operational skills are hardened through an operator-triggered chaos evaluation harness. Every
          proposed SKILL.md revision is A/B tested in sterile sandboxes and promoted only when it improves multi-engine
          outcomes without regressing peers.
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
          <span className="skill-eval-suites-eyebrow">Deterministic Black-Box Chaos Suites</span>
        </div>
        <div className="skill-eval-suites-grid">
          {SKILL_EVAL_SUITES.map((suite) => (
            <div key={suite.id} className="skill-eval-suite-card" data-testid={`skill-eval-suite-${suite.id}`}>
              <div className="skill-eval-suite-top">
                <span className="skill-eval-suite-spec">
                  {suite.spec} · {suite.name}
                </span>
                <span className="skill-eval-suite-scenarios">{suite.scenarios}</span>
              </div>
              <div className="skill-eval-suite-runner">{suite.runner}</div>
              <p className="skill-eval-suite-desc">{suite.description}</p>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
