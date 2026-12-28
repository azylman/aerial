import { useState, type ReactNode } from 'react';
import { Badge, Card, Tabs, cn } from '@aerial/ui';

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

export interface EngineeringSkill {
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

export const ENGINEERING_SKILLS: readonly EngineeringSkill[] = [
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
      'Fresh isolated workspaces, disposable dependencies, and isolated trial runners spin up for every run.',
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

  return (
    <div className="flex flex-col gap-7" data-testid="skill-eval-section">
      <div>
        <div className="mb-2 text-[0.8125rem] font-bold uppercase tracking-[0.1em] text-accent">
          Engineering Skills &amp; RRSI
        </div>
        <h2 className="mb-3 text-[clamp(1.75rem,3.5vw,2.5rem)] font-extrabold leading-[1.2] text-ink">
          Engineering Skills, Refined via RRSI
        </h2>
        <p className="mb-8 max-w-[760px] text-[1.0625rem] leading-[1.6] text-ink-muted">
          Aerial ships eight engineering skills for coding, system design, frontend UI, MCP servers, docs, and
          operations. Built on{' '}
          <a
            href="https://github.com/google-research/rrsi"
            className="font-medium text-accent underline underline-offset-[3px] hover:opacity-85"
            target="_blank"
            rel="noopener noreferrer"
            data-testid="skill-eval-rrsi-link"
          >
            Google&apos;s RRSI process ↗
          </a>
          , each skill is refined through clean-room A/B trials and bounded edits that generalize across engines.
        </p>
      </div>

      {/* Featured Engineering Skills Catalog */}
      <Card
        variant="glass"
        size="md"
        className="gap-5 rounded-xl border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-6 backdrop-blur-md"
        data-testid="skill-eval-catalog"
      >
        <Tabs.Root
          value={activeCategory}
          onValueChange={(value) => setActiveCategory(value as SkillCategoryId)}
          className="gap-5"
        >
          <div className="flex flex-wrap items-end justify-between gap-4">
            <div className="flex min-w-0 max-w-[38rem] flex-col gap-[0.35rem]">
              <span className="font-mono text-[0.72rem] font-bold uppercase tracking-[0.06em] text-accent">
                Built-in Skills · 31 Active Benchmark Suites in{' '}
                <a
                  href="https://github.com/azylman/aerial-rrsi-domains"
                  className="font-medium text-accent underline underline-offset-[3px] hover:opacity-85"
                  target="_blank"
                  rel="noopener noreferrer"
                  data-testid="skill-eval-domains-link"
                >
                  aerial-rrsi-domains ↗
                </a>
              </span>
              <p className="text-sm leading-[1.5] text-ink-muted">
                Every worker loads these skills on demand via progressive disclosure — inspect any{' '}
                <code className="font-mono text-[0.8125rem] text-ink">SKILL.md</code> or its benchmark suites directly on GitHub.
              </p>
            </div>

            <Tabs.List
              activateOnFocus
              aria-label="Filter engineering skills by discipline"
              className="flex flex-wrap gap-[0.45rem] border-b-0"
            >
              {SKILL_CATEGORIES.map((category) => {
                const isActive = activeCategory === category.id;
                const count =
                  category.id === 'all'
                    ? ENGINEERING_SKILLS.length
                    : ENGINEERING_SKILLS.filter((s) => s.category === category.id).length;

                return (
                  <Tabs.Tab
                    key={category.id}
                    value={category.id}
                    className={cn(
                      'inline-flex h-auto items-center gap-[0.4rem] rounded-full border px-3 py-[0.4rem] text-[0.8125rem] font-semibold transition-[border-color,background-color,color] duration-150 ease-out',
                      isActive
                        ? 'active border-accent/55 bg-accent/14 text-ink'
                        : 'border-border bg-canvas text-ink-muted hover:border-accent/55 hover:text-ink',
                    )}
                    data-testid={`skill-filter-${category.id}`}
                  >
                    <span>{category.label}</span>
                    <span className="font-mono text-[0.72rem] font-bold tabular-nums text-accent">{count}</span>
                  </Tabs.Tab>
                );
              })}
            </Tabs.List>
          </div>

          {SKILL_CATEGORIES.map((category) => {
            const categorySkills =
              category.id === 'all'
                ? ENGINEERING_SKILLS
                : ENGINEERING_SKILLS.filter((skill) => skill.category === category.id);
            return (
              <Tabs.Panel
                key={category.id}
                value={category.id}
                className="grid grid-cols-1 gap-4 min-[769px]:grid-cols-2"
                data-testid="skill-eval-catalog-grid"
              >
                {categorySkills.map((skill) => (
                  <Card
                    key={skill.id}
                    variant="surface"
                    size="sm"
                    role="article"
                    className="gap-[0.65rem] rounded-[0.65rem] border border-border bg-canvas px-5 py-[1.15rem] transition-[border-color] duration-150 ease-out hover:border-accent/55"
                    data-testid={`skill-card-${skill.id}`}
                  >
                    <div className="flex items-start justify-between gap-3">
                      <div className="flex min-w-0 flex-col gap-[0.15rem]">
                        <span className="font-mono text-[0.7rem] font-bold uppercase tracking-[0.05em] text-accent">
                          {skill.categoryLabel}
                        </span>
                        <h3 className="text-[0.975rem] font-extrabold leading-[1.3] text-ink">{skill.name}</h3>
                        <code className="break-words font-mono text-xs text-ink-muted">{skill.id}</code>
                      </div>
                      <Badge
                        tone="accent"
                        size="sm"
                        className="shrink-0 border-accent/30 bg-accent/12 px-[0.55rem] py-[0.15rem] font-mono text-[0.72rem] font-bold text-accent dark:bg-accent/12"
                      >
                        {skill.suites}
                      </Badge>
                    </div>

                    <p className="text-[0.84rem] leading-[1.5] text-ink-muted">{skill.summary}</p>

                    <div className="mt-auto flex flex-wrap items-center gap-4 border-t border-border pt-[0.35rem]">
                      <a
                        href={skill.skillUrl}
                        className="font-mono text-[0.78rem] font-semibold text-accent no-underline hover:underline hover:underline-offset-[3px]"
                        target="_blank"
                        rel="noopener noreferrer"
                        data-testid={`skill-doc-link-${skill.id}`}
                      >
                        Read SKILL.md ↗
                      </a>
                      <a
                        href={skill.benchmarksUrl}
                        className="font-mono text-[0.78rem] font-semibold text-accent no-underline hover:underline hover:underline-offset-[3px]"
                        target="_blank"
                        rel="noopener noreferrer"
                        data-testid={`skill-bench-link-${skill.id}`}
                      >
                        Benchmark suites ↗
                      </a>
                    </div>
                  </Card>
                ))}
              </Tabs.Panel>
            );
          })}
        </Tabs.Root>
      </Card>

      {/* How the RRSI Refinement Loop Works */}
      <div className="flex flex-col gap-[0.85rem]">
        <div className="flex max-w-[46rem] flex-col gap-[0.35rem]">
          <span className="font-mono text-[0.72rem] font-bold uppercase tracking-[0.06em] text-accent">
            How RRSI Hardens Every Skill
          </span>
          <p className="text-sm leading-[1.5] text-ink-muted">
            Aerial also ships a built-in{' '}
            <a
              href="https://github.com/azylman/aerial/tree/main/rrsi"
              className="font-medium text-accent underline underline-offset-[3px] hover:opacity-85"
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

        <div className="grid grid-cols-1 gap-5 min-[769px]:grid-cols-2">
          {SKILL_EVAL_STAGES.map((stage) => (
            <Card
              key={stage.id}
              variant="glass"
              size="md"
              role="article"
              className="gap-[0.9rem] rounded-xl border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-6 backdrop-blur-md transition-[border-color,background-color] duration-150 ease-out hover:border-accent/55"
              data-testid={`skill-eval-stage-${stage.id}`}
            >
              <div className="flex items-center gap-[0.85rem]">
                <span
                  className="inline-flex size-10 shrink-0 items-center justify-center rounded-[0.55rem] border border-accent/35 bg-accent/12 text-accent"
                  aria-hidden="true"
                >
                  {SKILL_EVAL_ICONS[stage.id]}
                </span>
                <div className="flex min-w-0 flex-col gap-[0.15rem]">
                  <span className="font-mono text-[0.72rem] font-bold text-accent">{stage.badge}</span>
                  <h3 className="text-[1.0625rem] font-extrabold leading-[1.25] text-ink">{stage.title}</h3>
                </div>
              </div>

              <p className="text-sm font-semibold leading-[1.45] text-ink">{stage.summary}</p>

              <ul className="flex list-none flex-col gap-2 text-sm leading-[1.45] text-ink [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
                {stage.bullets.map((bullet) => (
                  <li key={bullet}>{bullet}</li>
                ))}
              </ul>
            </Card>
          ))}
        </div>
      </div>
    </div>
  );
}
