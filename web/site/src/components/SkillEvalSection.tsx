import { useState, type ReactNode } from 'react';

export interface SkillEvalStage {
  id: string;
  title: string;
  badge: string;
  summary: string;
  bullets: readonly string[];
}

export type SkillCategoryId = 'all' | 'code-arch' | 'delivery-ops' | 'ui-docs';

export interface SkillCategoryFilter {
  id: SkillCategoryId;
  label: string;
}

export interface BattleTestedSkill {
  id: string;
  name: string;
  category: Exclude<SkillCategoryId, 'all'>;
  categoryLabel: string;
  suites: string;
  summary: string;
  skillUrl: string;
  benchmarksUrl: string;
}

export const SKILL_CATEGORIES: readonly SkillCategoryFilter[] = [
  { id: 'all', label: 'All Skills' },
  { id: 'code-arch', label: 'Code & Architecture' },
  { id: 'delivery-ops', label: 'Delivery & Ops' },
  { id: 'ui-docs', label: 'UI & Docs' },
] as const;

export const BATTLE_TESTED_SKILLS: readonly BattleTestedSkill[] = [
  {
    id: 'system-design-resilience',
    name: 'System Design & Resilience',
    category: 'code-arch',
    categoryLabel: 'Architecture',
    suites: '7 active suites',
    summary: 'Durable workflows, idempotent APIs, crash recovery, and multi-replica state invariants.',
    skillUrl: 'https://github.com/azylman/aerial/blob/main/.agents/skills/discord/system-design-resilience/SKILL.md',
    benchmarksUrl: 'https://github.com/azylman/aerial-rrsi-domains/tree/main/domains/system-design-resilience',
  },
  {
    id: 'writing-go',
    name: 'Go Service Architecture',
    category: 'code-arch',
    categoryLabel: 'Backend',
    suites: '3 suites',
    summary: 'Idiomatic Go services, declarative PostgreSQL schemas, constructor injection, and hermetic tests.',
    skillUrl: 'https://github.com/azylman/aerial/blob/main/.agents/skills/discord/writing-go/SKILL.md',
    benchmarksUrl: 'https://github.com/azylman/aerial-rrsi-domains/tree/main/domains/writing-go',
  },
  {
    id: 'mcp-builder',
    name: 'MCP Server Design',
    category: 'code-arch',
    categoryLabel: 'Protocol',
    suites: '3 suites',
    summary: 'Streamable HTTP MCP servers with typed tool schemas, pagination contracts, and input guards.',
    skillUrl: 'https://github.com/azylman/aerial/blob/main/.agents/skills/discord/mcp-builder/SKILL.md',
    benchmarksUrl: 'https://github.com/azylman/aerial-rrsi-domains/tree/main/domains/mcp-builder',
  },
  {
    id: 'vanadis-build-orchestration',
    name: 'Multi-PR Build Orchestration',
    category: 'delivery-ops',
    categoryLabel: 'Delivery',
    suites: '3 suites',
    summary: 'Cross-repo DAG build plans, four-phase cutovers, and safe chunk dependency sequencing.',
    skillUrl: 'https://github.com/azylman/aerial/blob/main/.agents/skills/discord/vanadis-build-orchestration/SKILL.md',
    benchmarksUrl: 'https://github.com/azylman/aerial-rrsi-domains/tree/main/domains/vanadis-build-orchestration',
  },
  {
    id: 'incident-triage',
    name: 'Forensic Incident Triage',
    category: 'delivery-ops',
    categoryLabel: 'Operations',
    suites: '4 suites',
    summary: 'Metrics, logs, and trace correlation across the Victoria stack and Kubernetes for root-cause analysis.',
    skillUrl: 'https://github.com/azylman/aerial/blob/main/.agents/skills/discord/incident-triage/SKILL.md',
    benchmarksUrl: 'https://github.com/azylman/aerial-rrsi-domains/tree/main/domains/incident-triage',
  },
  {
    id: 'codebase-sweep',
    name: 'Codebase Cleanup Sweeps',
    category: 'delivery-ops',
    categoryLabel: 'Maintenance',
    suites: '3 suites',
    summary: 'Dead-code removal, test compaction, and cross-service deduplication with strict coverage floors.',
    skillUrl: 'https://github.com/azylman/aerial/blob/main/.agents/skills/discord/codebase-sweep/SKILL.md',
    benchmarksUrl: 'https://github.com/azylman/aerial-rrsi-domains/tree/main/domains/codebase-sweep',
  },
  {
    id: 'frontend-design',
    name: 'React Frontend Design',
    category: 'ui-docs',
    categoryLabel: 'Frontend',
    suites: '5 suites',
    summary: 'React 19 and Vite UIs with render isolation, WCAG AA contrast, and vision-checked screenshots.',
    skillUrl: 'https://github.com/azylman/aerial/blob/main/.agents/skills/discord/frontend-design/SKILL.md',
    benchmarksUrl: 'https://github.com/azylman/aerial-rrsi-domains/tree/main/domains/frontend-design',
  },
  {
    id: 'technical-writing',
    name: 'Technical Documentation',
    category: 'ui-docs',
    categoryLabel: 'Docs',
    suites: '3 suites',
    summary: 'Diátaxis docs-as-code, WCAG 2.2 AA web portals, concise prose, and source-verified references.',
    skillUrl: 'https://github.com/azylman/aerial/blob/main/.agents/skills/discord/technical-writing/SKILL.md',
    benchmarksUrl: 'https://github.com/azylman/aerial-rrsi-domains/tree/main/domains/technical-writing',
  },
] as const;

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
  const [activeCategory, setActiveCategory] = useState<SkillCategoryId>('all');

  const visibleSkills =
    activeCategory === 'all'
      ? BATTLE_TESTED_SKILLS
      : BATTLE_TESTED_SKILLS.filter((skill) => skill.category === activeCategory);

  return (
    <div className="skill-eval-section-container" data-testid="skill-eval-section">
      <div className="skill-eval-section-header">
        <div className="section-eyebrow">Battle-Tested Skills &amp; RRSI</div>
        <h2 className="section-title">Battle-Tested Engineering Skills, Hardened via RRSI</h2>
        <p className="section-subtitle">
          Aerial ships eight engineering skills for coding, system design, frontend UI, MCP servers, docs, and
          operations. Built on{' '}
          <a
            href="https://github.com/google-research/rrsi"
            className="skill-eval-rrsi-link"
            target="_blank"
            rel="noopener noreferrer"
            data-testid="skill-eval-rrsi-link"
          >
            Google&apos;s RRSI process ↗
          </a>
          , each skill is hardened through clean-room A/B trials and bounded edits that generalize across engines.
        </p>
      </div>

      {/* Featured Battle-Tested Skills Catalog */}
      <div className="skill-eval-catalog" data-testid="skill-eval-catalog">
        <div className="skill-eval-catalog-header">
          <div className="skill-eval-catalog-headings">
            <span className="skill-eval-suites-eyebrow">
              Built-in Skills · 31 Active Benchmark Suites in{' '}
              <a
                href="https://github.com/azylman/aerial-rrsi-domains"
                className="skill-eval-rrsi-link"
                target="_blank"
                rel="noopener noreferrer"
                data-testid="skill-eval-domains-link"
              >
                aerial-rrsi-domains ↗
              </a>
            </span>
            <p className="skill-eval-catalog-lead">
              Every worker loads these skills on demand via progressive disclosure — inspect any{' '}
              <code>SKILL.md</code> or its benchmark suites directly on GitHub.
            </p>
          </div>

          <div className="skill-eval-filter-bar" role="tablist" aria-label="Filter battle-tested skills by discipline">
            {SKILL_CATEGORIES.map((category) => {
              const isActive = activeCategory === category.id;
              const count =
                category.id === 'all'
                  ? BATTLE_TESTED_SKILLS.length
                  : BATTLE_TESTED_SKILLS.filter((s) => s.category === category.id).length;

              return (
                <button
                  key={category.id}
                  type="button"
                  role="tab"
                  aria-selected={isActive}
                  className={`skill-eval-filter-btn ${isActive ? 'active' : ''}`}
                  onClick={() => setActiveCategory(category.id)}
                  data-testid={`skill-filter-${category.id}`}
                >
                  <span>{category.label}</span>
                  <span className="skill-eval-filter-count">{count}</span>
                </button>
              );
            })}
          </div>
        </div>

        <div className="skill-eval-catalog-grid" data-testid="skill-eval-catalog-grid">
          {visibleSkills.map((skill) => (
            <article key={skill.id} className="skill-eval-skill-card" data-testid={`skill-card-${skill.id}`}>
              <div className="skill-eval-skill-top">
                <div className="skill-eval-skill-titles">
                  <span className="skill-eval-skill-category">{skill.categoryLabel}</span>
                  <h3 className="skill-eval-skill-name">{skill.name}</h3>
                  <code className="skill-eval-skill-slug">{skill.id}</code>
                </div>
                <span className="skill-eval-suite-scenarios">{skill.suites}</span>
              </div>

              <p className="skill-eval-suite-desc">{skill.summary}</p>

              <div className="skill-eval-skill-links">
                <a
                  href={skill.skillUrl}
                  className="skill-eval-action-link"
                  target="_blank"
                  rel="noopener noreferrer"
                  data-testid={`skill-doc-link-${skill.id}`}
                >
                  Read SKILL.md ↗
                </a>
                <a
                  href={skill.benchmarksUrl}
                  className="skill-eval-action-link"
                  target="_blank"
                  rel="noopener noreferrer"
                  data-testid={`skill-bench-link-${skill.id}`}
                >
                  Benchmark suites ↗
                </a>
              </div>
            </article>
          ))}
        </div>
      </div>

      {/* How the RRSI Refinement Loop Works */}
      <div className="skill-eval-loop-block">
        <div className="skill-eval-loop-header">
          <span className="skill-eval-suites-eyebrow">How RRSI Hardens Every Skill</span>
          <p className="skill-eval-catalog-lead">
            Aerial also ships a built-in{' '}
            <a
              href="https://github.com/azylman/aerial/tree/main/rrsi"
              className="skill-eval-rrsi-link"
              target="_blank"
              rel="noopener noreferrer"
              data-testid="skill-eval-harness-link"
            >
              RRSI harness ↗
            </a>{' '}
            so you can run this same sandboxed A/B loop to evolve your own custom skills against your own benchmark
            suites.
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
      </div>
    </div>
  );
}
