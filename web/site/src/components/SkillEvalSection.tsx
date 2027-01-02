import { useState, type ReactNode } from 'react';
import { Badge, Card, Heading, Icon, IconBadge, InlineCode, Link, Separator, Tabs, Text } from '@aerial/ui';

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
    badge: 'Evaluator — Control vs. Treatment',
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
    badge: 'Evaluator — Behavioral Verification',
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
    badge: 'Proposer & Critic — Non-Overfitting Edits',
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
    badge: 'Selector — Claude, Codex, Antigravity, Muse',
    summary: 'The Selector only promotes a skill update when it advances the Pareto frontier without regressing another engine.',
    bullets: [
      'Benchmarks every candidate across Claude Code, OpenAI Codex, Google Antigravity, and Muse Code.',
      'Changes must advance the multi-engine Pareto frontier — preventing overfitting to one model.',
      'Winning revisions open a normal pull request with full per-engine trial artifacts attached.',
    ],
  },
];

const SKILL_EVAL_ICONS: Readonly<Record<string, ReactNode>> = {
  'sterile-sandbox': <Icon name="package" size={20} />,
  'chaos-grading': <Icon name="pulse" size={20} />,
  'targeted-revision': <Icon name="git-branch" size={20} />,
  'pareto-promotion': <Icon name="bar-chart" size={20} />,
};

export function SkillEvalSection() {
  const [activeCategory, setActiveCategory] = useState<SkillCategoryId>('all');

  return (
    <div className="flex min-w-0 flex-col gap-7" data-testid="skill-eval-section">
      <div>
        <Text as="div" size="sm" tone="accent" weight="semibold" className="mb-2">
          Engineering Skills &amp; RRSI
        </Text>
        <Heading level={2} id="heading-skill-refinement" size="3xl" className="mb-3">
          Engineering Skills, Refined via RRSI
        </Heading>
        <Text size="base" tone="muted" className="mb-8 max-w-3xl">
          Aerial ships eight engineering skills for coding, system design, frontend UI, MCP servers, docs, and
          operations. Built on{' '}
          <Link
            href="https://github.com/google-research/rrsi"
            external
            data-testid="skill-eval-rrsi-link"
          >
            <span className="inline-flex items-center gap-0.5">
              <span>Google&apos;s RRSI process</span>
              <Icon name="arrow-up-right" size={13} />
            </span>
          </Link>
          , each skill is refined through clean-room A/B trials and bounded edits that generalize across engines.
        </Text>
      </div>

      {/* Featured Engineering Skills Catalog */}
      <Card
        data-testid="skill-eval-catalog"
      >
        <Tabs.Root
          value={activeCategory}
          onValueChange={(value) => setActiveCategory(value as SkillCategoryId)}
          className="gap-5"
        >
          <div className="flex flex-wrap items-end justify-between gap-4">
            <div className="flex min-w-0 max-w-xl flex-col gap-1.5">
              <Text as="span" size="xs" tone="accent" weight="semibold">
                Built-in skills — 31 active benchmark suites in{' '}
                <Link
                  href="https://github.com/azylman/aerial-rrsi-domains"
                  external
                  data-testid="skill-eval-domains-link"
                >
                  <span className="inline-flex items-center gap-0.5">
                    <span>aerial-rrsi-domains</span>
                    <Icon name="arrow-up-right" size={13} />
                  </span>
                </Link>
              </Text>
              <Text size="sm" tone="muted">
                Every worker loads these skills on demand via progressive disclosure — inspect any{' '}
                <InlineCode>SKILL.md</InlineCode> or its benchmark suites directly on GitHub.
              </Text>
            </div>

            <Tabs.List
              activateOnFocus
              aria-label="Filter engineering skills by discipline"
              className="max-w-full overflow-x-auto overscroll-x-contain"
            >
              {SKILL_CATEGORIES.map((category) => {
                const count =
                  category.id === 'all'
                    ? ENGINEERING_SKILLS.length
                    : ENGINEERING_SKILLS.filter((s) => s.category === category.id).length;

                return (
                  <Tabs.Tab
                    key={category.id}
                    value={category.id}
                    aria-label={`${category.label} (${count} skills)`}
                    data-testid={`skill-filter-${category.id}`}
                  >
                    <span>{category.label}</span>
                    <Text as="span" size="xs" tone="accent" weight="bold" mono tabular>{count}</Text>
                  </Tabs.Tab>
                );
              })}
              <Tabs.Indicator />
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
                className="grid grid-cols-1 gap-4 md:grid-cols-2"
                data-testid="skill-eval-catalog-grid"
              >
                {categorySkills.map((skill) => (
                  <Card
                    key={skill.id}
                    variant="recessed"
                    render={<article />}
                    className="gap-2.5"
                    data-testid={`skill-card-${skill.id}`}
                  >
                    <div className="flex flex-wrap items-start justify-between gap-3">
                      <div className="flex min-w-0 flex-col gap-0.5">
                        <Text as="span" size="xs" tone="accent" weight="semibold">
                          {skill.categoryLabel}
                        </Text>
                        <Heading level={3} size="md">{skill.name}</Heading>
                        <InlineCode className="break-words">{skill.id}</InlineCode>
                      </div>
                      <Badge tone="accent" className="shrink-0">
                        {skill.suites}
                      </Badge>
                    </div>

                    <Text size="sm" tone="muted">{skill.summary}</Text>

                    <Separator className="mt-auto" />
                    <div className="flex flex-wrap items-center gap-4">
                      <Link
                        href={skill.skillUrl}
                        external
                        aria-label={`Read SKILL.md for ${skill.name}`}
                        data-testid={`skill-doc-link-${skill.id}`}
                      >
                        <span className="inline-flex items-center gap-1">
                          <Text as="span" size="xs" tone="accent">Read SKILL.md</Text>
                          <Icon name="arrow-up-right" size={14} />
                        </span>
                      </Link>
                      <Link
                        href={skill.benchmarksUrl}
                        external
                        aria-label={`Benchmark suites for ${skill.name}`}
                        data-testid={`skill-bench-link-${skill.id}`}
                      >
                        <span className="inline-flex items-center gap-1">
                          <Text as="span" size="xs" tone="accent">Benchmark suites</Text>
                          <Icon name="arrow-up-right" size={14} />
                        </span>
                      </Link>
                    </div>
                  </Card>
                ))}
              </Tabs.Panel>
            );
          })}
        </Tabs.Root>
      </Card>

      {/* How the RRSI Refinement Loop Works */}
      <div className="flex flex-col gap-3.5">
        <div className="flex max-w-3xl flex-col gap-1.5">
          <Text as="span" size="xs" tone="accent" weight="semibold">
            How RRSI hardens every skill
          </Text>
          <Text size="sm" tone="muted">
            Aerial also ships a built-in{' '}
            <Link
              href="https://github.com/azylman/aerial/tree/main/rrsi"
              external
              data-testid="skill-eval-harness-link"
            >
              <span className="inline-flex items-center gap-0.5">
                <span>RRSI harness</span>
                <Icon name="arrow-up-right" size={13} />
              </span>
            </Link>{' '}
            so you can run this same sandboxed A/B loop to evolve your own custom skills against your own benchmark
            suites.
          </Text>
        </div>

        <div className="grid grid-cols-1 gap-5 md:grid-cols-2">
          {SKILL_EVAL_STAGES.map((stage) => (
            <Card
              key={stage.id}
              render={<article />}
              className="gap-3.5"
              data-testid={`skill-eval-stage-${stage.id}`}
            >
              <div className="flex items-center gap-3.5">
                <IconBadge tone="accent" size="md" aria-hidden="true">
                  {SKILL_EVAL_ICONS[stage.id]}
                </IconBadge>
                <div className="flex min-w-0 flex-col gap-0.5">
                  <Text as="span" size="xs" tone="accent" weight="semibold">{stage.badge}</Text>
                  <Heading level={3} size="md">{stage.title}</Heading>
                </div>
              </div>

              <Text size="sm" weight="semibold">{stage.summary}</Text>

              <ul className="m-0 flex list-none flex-col gap-2 p-0">
                {stage.bullets.map((bullet) => (
                  <li key={bullet} className="flex items-start gap-2">
                    <Text as="span" size="sm" tone="accent" weight="bold" aria-hidden="true">•</Text>
                    <Text as="span" size="sm" className="min-w-0 flex-1">{bullet}</Text>
                  </li>
                ))}
              </ul>
            </Card>
          ))}
        </div>
      </div>
    </div>
  );
}
