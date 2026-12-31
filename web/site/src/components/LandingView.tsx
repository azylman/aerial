import { useState, type ReactNode } from 'react';
import {
  Badge,
  Button,
  Card,
  CopyButton,
  Heading,
  Icon,
  IconBadge,
  InlineCode,
  Link,
  Text,
  Toggle,
  ToggleGroup,
  Tooltip,
  cn,
} from '@aerial/ui';
import { FactoryStepper } from './FactoryStepper';
import {
  ENGINEERING_SKILLS,
  SKILL_CATEGORIES,
  SKILL_EVAL_STAGES,
  SkillEvalSection,
} from './SkillEvalSection';
import { SecuritySection, SECURITY_PILLARS } from './SecuritySection';
import { TechStackSection } from './TechStackSection';
import { ComparisonMatrix } from './ComparisonMatrix';
import {
  CLI_PLATFORM_BY_ID,
  CLI_QUICKSTART_PLATFORMS,
  CLOUD_SHELL_URL,
  detectDefaultPlatform,
  QuickstartSteps,
  type CliQuickstartPlatformId,
  type QuickstartPlatformId,
} from './QuickstartSteps';
import { UseCaseGallery, USE_CASE_SCENARIOS } from './UseCaseGallery';
import { FaqSection, FAQ_ITEMS, type FaqItem } from './FaqSection';

export interface PillarSpecRow { id: string; capability: string; tech: string; detail: string }
export interface PillarCard { id: string; title: string; description: string; specs: readonly PillarSpecRow[] }
export interface WorksWithGroup { id: string; label: string; items: readonly string[] }

export const WORKS_WITH_GROUPS: readonly WorksWithGroup[] = [
  { id: 'harnesses', label: 'Harnesses', items: ['Claude Code', 'OpenAI Codex', 'Google Antigravity', 'Muse Code'] },
  { id: 'models', label: 'Models', items: ['Claude', 'GPT', 'Gemini', 'Muse'] },
  { id: 'runtime', label: 'Runs On', items: ['Single-node or multi-node Kubernetes', 'Apache-2.0'] },
] as const;

export const PILLAR_CARDS: readonly PillarCard[] = [
  { id: 'agent', title: 'Daily-Driver Personal Agent', description: 'Always-on chat, voice, and phone operator—or multiple sibling agents across separate harnesses and personas—with memory, watches, and browser tools.', specs: [
    { id: 'chat-voice-phone', capability: 'Chat, Voice & Phone', tech: 'Discord + Voice + Phone', detail: 'Concurrent threads, optional sibling bots, room audio & outbound calls' },
    { id: 'cognitive-memory', capability: 'Cross-Session Memory', tech: 'Hybrid Search + Dreaming', detail: 'Cross-session fact extraction, reinforcement & dreaming consolidation' },
    { id: 'proactive-schedules', capability: 'Schedules & Event Watches', tech: 'Durable Cron + Watches', detail: 'Recurring routines, silent API heartbeats & event triggers' },
    { id: 'web-errand-tools', capability: 'Web & Errand Tools', tech: 'Browser + Vault + Cards', detail: 'Real browser sessions, scoped vault logins & one-time payment cards' },
  ] },
  { id: 'factory', title: 'Autonomous Software Factory', description: 'Continuous CI/CD for every line of code it authors—dependency-ordered PRs, automated review, branch auto-fix, and GitOps rollout to your cluster.', specs: [
    { id: 'multi-agent-task-tracker', capability: 'Shared Task Graph', tech: 'Dependency Queue', detail: 'Dependency-aware backlog with atomic multi-agent task claims' },
    { id: 'adversarial-review', capability: 'CI & Automated Review', tech: 'CI + Diff Review', detail: 'Pre-PR subagent audits plus independent CI code review on every diff' },
    { id: 'dag-build-pipelines', capability: 'Multi-PR Build Pipelines', tech: 'Durable Workflows', detail: 'Coordinates dependency-ordered PRs across your app, config, and engine repos' },
    { id: 'ci-self-healing', capability: 'GitOps Rollout & Auto-Fix', tech: 'GitOps + Self-Heal', detail: 'Reconciles merged PRs onto your cluster and patches branches when CI fails' },
  ] },
  { id: 'platform', title: 'Self-Hosted Homelab App Stack', description: 'Apps Aerial builds run directly on your Kubernetes cluster with sandboxed execution, per-agent RBAC, and batteries-included infrastructure.', specs: [
    { id: 'storage-search', capability: 'Storage & Vector Search', tech: 'SQL + Semantic Index', detail: 'Shared relational storage, declarative migrations & hybrid search' },
    { id: 'workflows-events', capability: 'Workflows & Event Bus', tech: 'Durable State + Queues', detail: 'Crash-safe workflow orchestration, work queues & webhook fan-out' },
    { id: 'gitops-secrets', capability: 'Ingress, Secrets & RBAC', tech: 'Gateway + Scoped Auth', detail: 'LAN/edge routing, per-agent RBAC & in-memory secret sync' },
    { id: 'observability', capability: 'Built-in Observability', tech: 'Metrics + Logs + Traces', detail: 'Dashboards, alerts & queryable telemetry for Aerial and your own apps' },
  ] },
] as const;

const PILLAR_ICONS: Readonly<Record<string, ReactNode>> = {
  platform: <Icon name="globe" size={18} />,
  factory: <Icon name="bolt" size={18} />,
  agent: <Icon name="mic" size={18} />,
};

export {
  FactoryStepper,
  SkillEvalSection,
  SKILL_EVAL_STAGES,
  ENGINEERING_SKILLS,
  SKILL_CATEGORIES,
  SecuritySection,
  SECURITY_PILLARS,
  ComparisonMatrix,
  QuickstartSteps,
  UseCaseGallery,
  USE_CASE_SCENARIOS,
  FaqSection,
  FAQ_ITEMS,
  type FaqItem,
};

interface InstallPillProps {
  pillTestId: string;
  copyBtnTestId: string;
  selectedPlatform: CliQuickstartPlatformId;
  onSelectPlatform: (platform: CliQuickstartPlatformId) => void;
  className?: string;
  badge?: string;
  jumpHref?: string;
  jumpTestId?: string;
}

function InstallPill({
  pillTestId,
  copyBtnTestId,
  selectedPlatform,
  onSelectPlatform,
  className = '',
  badge,
  jumpHref,
  jumpTestId,
}: InstallPillProps) {
  const activePlatform = CLI_PLATFORM_BY_ID[selectedPlatform];

  return (
    <Tooltip.Provider delay={150}>
      <Card
        interactive
        className={cn(
          'mx-auto mb-8 max-w-[760px] gap-2.5 sm:gap-2',
          className,
        )}
        data-testid={pillTestId}
      >
        <div className="flex flex-wrap items-center justify-start gap-2.5 sm:justify-between">
          {badge && (
            <Badge
              tone="accent"
              size="sm"
              className="self-start"
            >
              {badge}
            </Badge>
          )}
          <ToggleGroup
            variant="segmented"
            size="sm"
            value={[activePlatform.id]}
            onValueChange={(values) => {
              const next = values[0] as CliQuickstartPlatformId | undefined;
              if (next) {
                onSelectPlatform(next);
              }
            }}
            aria-label="Select install platform"
            data-testid={`${pillTestId}-platforms`}
            className="w-full justify-between sm:w-auto sm:justify-start"
          >
            {CLI_QUICKSTART_PLATFORMS.map((platform) => (
              <Tooltip.Root key={platform.id}>
                <Tooltip.Trigger
                  render={
                    <Toggle
                      value={platform.id}
                      aria-label={platform.pillTitle}
                      data-testid={`${pillTestId}-platform-${platform.id}`}
                      className="flex-1 sm:flex-none"
                    >
                      {platform.pillLabel}
                    </Toggle>
                  }
                />
                <Tooltip.Portal>
                  <Tooltip.Positioner side="top">
                    <Tooltip.Popup>{platform.pillTitle}</Tooltip.Popup>
                  </Tooltip.Positioner>
                </Tooltip.Portal>
              </Tooltip.Root>
            ))}
          </ToggleGroup>
        </div>

        <div className="flex min-w-0 flex-col items-stretch justify-between gap-2.5 sm:flex-row sm:items-center sm:gap-3">
          <Card
            variant="recessed"
            className="min-w-0 flex-1 flex-row items-center gap-2 sm:hidden"
          >
            <Text
              as="span"
              size="sm"
              weight="bold"
              tone="accent"
              mono
              className="install-pill-prompt shrink-0 select-none"
              aria-hidden="true"
            >
              {activePlatform.prompt}
            </Text>
            <Tooltip.Root>
              <Tooltip.Trigger
                render={
                  <InlineCode className="install-pill-code min-w-0 flex-1 whitespace-normal break-words text-left">
                    {activePlatform.shortLabel}
                  </InlineCode>
                }
              />
              <Tooltip.Portal>
                <Tooltip.Positioner side="top">
                  <Tooltip.Popup>{activePlatform.command}</Tooltip.Popup>
                </Tooltip.Positioner>
              </Tooltip.Portal>
            </Tooltip.Root>
          </Card>
          <div className="hidden min-w-0 flex-1 items-center gap-2 sm:flex">
            <Text
              as="span"
              size="sm"
              weight="bold"
              tone="accent"
              mono
              className="install-pill-prompt shrink-0 select-none"
              aria-hidden="true"
            >
              {activePlatform.prompt}
            </Text>
            <Tooltip.Root>
              <Tooltip.Trigger
                render={
                  <InlineCode className="install-pill-code min-w-0 flex-1 truncate whitespace-nowrap text-left">
                    {activePlatform.shortLabel}
                  </InlineCode>
                }
              />
              <Tooltip.Portal>
                <Tooltip.Positioner side="top">
                  <Tooltip.Popup>{activePlatform.command}</Tooltip.Popup>
                </Tooltip.Positioner>
              </Tooltip.Portal>
            </Tooltip.Root>
          </div>
          <div className="flex shrink-0 items-center justify-between gap-2 sm:justify-start">
            <CopyButton
              key={activePlatform.id}
              value={activePlatform.command}
              label="Copy"
              copiedLabel="Copied!"
              failedLabel="Copy failed"
              aria-label={`Copy ${activePlatform.label} install command`}
              data-testid={copyBtnTestId}
            />
            {jumpHref && (
              <Link
                variant="subtle"
                href={jumpHref}
                className="whitespace-nowrap"
                data-testid={jumpTestId}
              >
                <span className="inline-flex items-center gap-1 px-2.5 py-1.5 text-xs font-semibold">
                  <span>Setup Guide</span>
                  <Icon name="arrow-down" size={13} />
                </span>
              </Link>
            )}
          </div>
        </div>
      </Card>
    </Tooltip.Provider>
  );
}

export function LandingView() {
  const [selectedPlatform, setSelectedPlatform] = useState<QuickstartPlatformId>(() => detectDefaultPlatform());
  const [lastCliPlatform, setLastCliPlatform] = useState<CliQuickstartPlatformId>(() => detectDefaultPlatform());

  const handleSelectPlatform = (platform: QuickstartPlatformId) => {
    setSelectedPlatform(platform);
    if (platform !== 'gcp') {
      setLastCliPlatform(platform);
    }
  };

  return (
    <section data-testid="landing-view">
      {/* Hero Section */}
      <div className="mx-auto max-w-[860px] px-0 pt-5 pb-9 text-center sm:px-4 sm:pt-12 sm:pb-16" id="intro" data-testid="landing-hero">
        <Badge
          tone="accent"
          size="md"
          className="mb-4.5 flex-wrap justify-center gap-2 sm:mb-6"
        >
          <span>Apache-2.0 Open Source</span>
          <span>•</span>
          <span>Self-Hosted</span>
        </Badge>
        <h1 className="mb-5 text-2xl font-extrabold leading-tight tracking-tight text-ink sm:text-3xl md:text-4xl lg:text-5xl">
          A Personal AI Agent for Builders
        </h1>
        <p className="mb-8 text-lg sm:text-xl leading-relaxed text-ink-muted">
          A self-hosted personal AI agent in Discord (plus voice and phone calls) paired with its own Kubernetes app stack and closed-loop CI/CD software factory on your hardware.
          Powered under the hood by your existing Claude Code, Codex, Antigravity, or Muse subscription to handle everyday errands and build, review, test, and deploy your own services straight onto your cluster.
        </p>

        {/* Quick-Install Terminal Pill */}
        <InstallPill
          pillTestId="hero-install-pill"
          copyBtnTestId="hero-install-copy-btn"
          selectedPlatform={lastCliPlatform}
          onSelectPlatform={handleSelectPlatform}
          badge="One-Line Install"
          jumpHref="#quickstart"
          jumpTestId="hero-install-jump"
        />

        <div className="flex flex-col flex-wrap items-stretch justify-center gap-3 sm:flex-row sm:items-center sm:gap-4">
          <Button
            nativeButton={false}
            role="link"
            variant="primary"
            size="md"
            className="w-full sm:w-auto"
            render={
              <a
                href="https://github.com/azylman/aerial"
                target="_blank"
                rel="noopener noreferrer"
                data-testid="hero-cta-github"
              />
            }
          >
            <span>GitHub Repository</span>
            <Icon name="arrow-up-right" size={15} />
          </Button>
          <Button
            nativeButton={false}
            role="link"
            variant="secondary"
            size="md"
            className="w-full sm:w-auto"
            render={
              <a
                href={CLOUD_SHELL_URL}
                target="_blank"
                rel="noopener noreferrer"
                data-testid="hero-cta-gcp"
              />
            }
          >
            <span>Deploy on Google Cloud</span>
            <Icon name="arrow-up-right" size={15} />
          </Button>
          <Button
            nativeButton={false}
            role="link"
            variant="secondary"
            size="md"
            className="w-full sm:w-auto"
            render={<a href="#/docs" data-testid="hero-cta-handbook" />}
          >
            <span>Read the Docs</span>
            <Icon name="arrow-right" size={15} />
          </Button>
        </div>
      </div>

      {/* 3 Spec-Sheet Pillar Cards */}
      <div className="mt-8 grid grid-cols-[repeat(auto-fit,minmax(260px,1fr))] gap-5" data-testid="pillar-cards">
        {PILLAR_CARDS.map((pillar) => (
          <Card
            key={pillar.id}
            interactive
            className="gap-0"
            data-testid={`pillar-card-${pillar.id}`}
          >
            <div className="mb-3 flex items-center gap-3">
              <IconBadge tone="accent" size="md" aria-hidden="true">
                {PILLAR_ICONS[pillar.id]}
              </IconBadge>
              <Heading level={2} size="lg">{pillar.title}</Heading>
            </div>
            <Text size="base" tone="muted" className="flex-1">{pillar.description}</Text>
            <div className="mt-4.5 flex flex-col gap-2">
              {pillar.specs.map((spec) => (
                <Card
                  key={spec.id}
                  variant="recessed"
                  className="gap-1"
                  data-testid={`pillar-spec-${spec.id}`}
                >
                  <div className="flex min-w-0 flex-wrap items-center justify-between gap-1.5">
                    <Text as="span" size="xs" weight="bold" className="inline-flex items-center gap-1.5 whitespace-nowrap">
                      <span className="inline-flex text-ok">
                        <Icon name="check" size={13} strokeWidth={2.5} />
                      </span>
                      <span>{spec.capability}</span>
                    </Text>
                    <Badge tone="accent" size="sm">
                      {spec.tech}
                    </Badge>
                  </div>
                  <div className="pl-4">
                    <Text as="div" size="xs" tone="muted">{spec.detail}</Text>
                  </div>
                </Card>
              ))}
            </div>
          </Card>
        ))}
      </div>

      {/* Works With Compatibility Strip */}
      <Card
        className="mt-6 flex-col flex-wrap items-start justify-between gap-4 sm:flex-row sm:items-center sm:gap-x-6 sm:gap-y-4"
        data-testid="works-with-strip"
        role="group"
        aria-label="Supported harnesses, models, and runtime"
      >
        {WORKS_WITH_GROUPS.map((group) => (
          <div
            key={group.id}
            className="flex flex-col flex-wrap items-start gap-2 sm:flex-row sm:items-center"
            data-testid={`works-with-group-${group.id}`}
          >
            <Text as="span" size="xs" tone="muted" weight="bold" uppercase className="mr-1">
              {group.label}
            </Text>
            <div className="flex flex-wrap items-center gap-1.5">
              {group.items.map((item) => (
                <Badge
                  key={item}
                  tone="neutral"
                  size="md"
                >
                  {item}
                </Badge>
              ))}
            </div>
          </div>
        ))}
      </Card>

      {/* Filterable Competitor Comparison Matrix */}
      <section className="landing-section mt-13 scroll-mt-24 sm:mt-20 sm:scroll-mt-28" id="comparison" data-testid="section-comparison">
        <ComparisonMatrix />
      </section>

      {/* Interactive Use-Case Gallery */}
      <section className="landing-section mt-13 scroll-mt-24 sm:mt-20 sm:scroll-mt-28" id="use-cases" data-testid="section-use-cases">
        <UseCaseGallery />
      </section>

      {/* Interactive Factory Stepper */}
      <section className="landing-section mt-13 scroll-mt-24 sm:mt-20 sm:scroll-mt-28" id="software-factory" data-testid="section-factory">
        <FactoryStepper />
      </section>

      {/* Chaos-Benchmarked Skill Refinement */}
      <section className="landing-section mt-13 scroll-mt-24 sm:mt-20 sm:scroll-mt-28" id="skill-refinement" data-testid="section-skill-refinement">
        <SkillEvalSection />
      </section>

      {/* Security & Defense-in-Depth */}
      <section className="landing-section mt-13 scroll-mt-24 sm:mt-20 sm:scroll-mt-28" id="security" data-testid="section-security">
        <SecuritySection />
      </section>

      {/* Under the Hood · Tech Stack */}
      <section className="landing-section mt-13 scroll-mt-24 sm:mt-20 sm:scroll-mt-28" id="tech-stack" data-testid="section-tech-stack">
        <TechStackSection />
      </section>

      {/* Platform Quickstart */}
      <section className="landing-section mt-13 scroll-mt-24 sm:mt-20 sm:scroll-mt-28" id="quickstart" data-testid="section-quickstart">
        <QuickstartSteps selectedPlatform={selectedPlatform} onSelectPlatform={handleSelectPlatform} />
      </section>

      {/* Frequently Asked Questions */}
      <section className="landing-section mt-13 scroll-mt-24 sm:mt-20 sm:scroll-mt-28" id="faq" data-testid="section-faq">
        <FaqSection />
      </section>

      {/* Closing Bottom CTA Band */}
      <Card
        tone="accent"
        className="mt-14 items-center text-center sm:mt-20"
        data-testid="bottom-cta"
      >
        <h2 className="text-2xl sm:text-3xl font-extrabold leading-tight text-ink">
          Ready to run it on your own cluster?
        </h2>
        <Text size="base" tone="muted" className="max-w-[620px]">
          Install locally on macOS, Windows, or Linux, deploy on Google Cloud, or explore the architecture docs first.
        </Text>

        <InstallPill
          pillTestId="bottom-install-pill"
          copyBtnTestId="bottom-install-copy-btn"
          selectedPlatform={lastCliPlatform}
          onSelectPlatform={handleSelectPlatform}
          className="m-0 w-full max-w-[520px]"
        />

        <div className="flex w-full flex-col flex-wrap items-center justify-center gap-4 sm:w-auto sm:flex-row">
          <Button
            nativeButton={false}
            role="link"
            variant="primary"
            size="md"
            className="w-full sm:w-auto"
            render={
              <a
                href="https://github.com/azylman/aerial"
                target="_blank"
                rel="noopener noreferrer"
                data-testid="bottom-cta-github"
              />
            }
          >
            <span>View on GitHub</span>
            <Icon name="arrow-up-right" size={15} />
          </Button>
          <Button
            nativeButton={false}
            role="link"
            variant="secondary"
            size="md"
            className="w-full sm:w-auto"
            render={<a href="#/docs" data-testid="bottom-cta-handbook" />}
          >
            <span>Read the Docs</span>
            <Icon name="arrow-right" size={15} />
          </Button>
        </div>
      </Card>
    </section>
  );
}
