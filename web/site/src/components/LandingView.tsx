import { useState, type ReactNode } from 'react';
import { Badge, Card, CopyButton, cn } from '@aerial/ui';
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
  platform: <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="7" /><path d="M3.5 15.5c2 2.5 8.5 1.5 14-2s7.5-8.5 5.5-11" /></svg>,
  factory: <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2" /></svg>,
  agent: <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3Z" /><path d="M19 10v2a7 7 0 0 1-14 0v-2" /><line x1="12" x2="12" y1="19" y2="22" /></svg>,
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

const CTA_PRIMARY_CLASS =
  'inline-flex w-full items-center justify-center gap-2 rounded-lg bg-accent px-6 py-3 font-bold text-canvas no-underline shadow-[0_4px_14px_rgba(0,0,0,0.15)] transition-[transform,opacity] duration-150 ease-out hover:-translate-y-px hover:text-canvas hover:no-underline hover:opacity-[0.92] sm:w-auto';

const CTA_SECONDARY_CLASS =
  'inline-flex w-full items-center justify-center gap-2 rounded-lg border border-border bg-surface px-6 py-3 font-bold text-ink no-underline transition-[background-color,border-color,color] duration-150 ease-out hover:border-accent hover:bg-surface-elevated hover:text-accent hover:no-underline sm:w-auto';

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
    <Card
      variant="glass"
      size="sm"
      className={cn(
        'mx-auto mb-8 max-w-[760px] gap-[0.65rem] rounded-xl border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-[0.85rem] backdrop-blur-md transition-[border-color] duration-150 ease-out hover:border-accent sm:gap-[0.55rem] sm:rounded-[0.875rem] sm:px-[0.9rem] sm:py-[0.65rem]',
        className,
      )}
      data-testid={pillTestId}
    >
      <div className="flex flex-wrap items-center justify-start gap-[0.65rem] sm:justify-between">
        {badge && (
          <Badge
            tone="accent"
            size="sm"
            className="self-start whitespace-nowrap border-border bg-surface-elevated px-[0.45rem] py-[0.15rem] font-mono text-[0.6875rem] font-bold uppercase text-accent dark:bg-surface-elevated"
          >
            {badge}
          </Badge>
        )}
        <div
          className="inline-flex w-full flex-wrap items-center justify-between gap-[0.2rem] rounded-lg border border-border bg-canvas p-[0.15rem] sm:w-auto sm:justify-start sm:rounded-full"
          role="group"
          aria-label="Select install platform"
          data-testid={`${pillTestId}-platforms`}
        >
          {CLI_QUICKSTART_PLATFORMS.map((platform) => {
            const isActive = platform.id === activePlatform.id;
            return (
              <button
                key={platform.id}
                type="button"
                aria-pressed={isActive}
                aria-label={platform.pillTitle}
                title={platform.pillTitle}
                className={cn(
                  'flex-1 cursor-pointer whitespace-nowrap rounded-md border px-1.5 py-[0.3rem] text-center text-xs font-semibold transition-[background-color,color,border-color] duration-150 ease-out sm:flex-none sm:rounded-full sm:px-[0.6rem] sm:py-[0.2rem]',
                  isActive
                    ? 'active border-accent bg-accent text-canvas'
                    : 'border-transparent bg-transparent text-ink-muted hover:text-ink',
                )}
                onClick={() => onSelectPlatform(platform.id)}
                data-testid={`${pillTestId}-platform-${platform.id}`}
              >
                {platform.pillLabel}
              </button>
            );
          })}
        </div>
      </div>

      <div className="flex min-w-0 flex-col items-stretch justify-between gap-[0.65rem] sm:flex-row sm:items-center sm:gap-3">
        <div className="flex min-w-0 flex-1 items-center gap-2 rounded-lg border border-border bg-canvas px-3 py-[0.55rem] sm:rounded-none sm:border-0 sm:bg-transparent sm:p-0">
          <span className="install-pill-prompt shrink-0 select-none font-mono text-sm font-bold text-accent" aria-hidden="true">
            {activePlatform.prompt}
          </span>
          <code
            className="install-pill-code min-w-0 flex-1 whitespace-normal break-words text-left font-mono text-[0.8125rem] text-ink sm:truncate sm:whitespace-nowrap"
            title={activePlatform.command}
          >
            {activePlatform.shortLabel}
          </code>
        </div>
        <div className="flex shrink-0 items-center justify-between gap-2 sm:justify-start">
          <CopyButton
            key={activePlatform.id}
            value={activePlatform.command}
            variant="secondary"
            size="sm"
            label="Copy"
            copiedLabel="Copied!"
            failedLabel="Copy failed"
            aria-label={`Copy ${activePlatform.label} install command`}
            data-testid={copyBtnTestId}
            className="h-auto rounded-full border-border bg-surface-elevated px-3 py-[0.35rem] text-xs font-semibold text-ink hover:border-accent hover:text-accent data-[copied=true]:border-ok data-[copied=true]:bg-ok data-[copied=true]:text-canvas data-[copied=true]:hover:text-canvas data-[failed=true]:border-danger data-[failed=true]:text-danger"
          />
          {jumpHref && (
            <a
              href={jumpHref}
              className="whitespace-nowrap rounded-full px-[0.6rem] py-[0.35rem] text-xs font-semibold text-ink-muted no-underline transition-[color] duration-150 ease-out hover:text-accent hover:underline"
              data-testid={jumpTestId}
            >
              Setup Guide ↓
            </a>
          )}
        </div>
      </div>
    </Card>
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
          className="mb-[1.1rem] flex-wrap justify-center gap-2 border-border bg-surface-elevated px-[0.7rem] py-[0.3rem] text-xs font-semibold text-accent dark:bg-surface-elevated sm:mb-6 sm:px-[0.85rem] sm:py-[0.35rem] sm:text-[0.8125rem]"
        >
          <span>Apache-2.0 Open Source</span>
          <span>•</span>
          <span>Self-Hosted</span>
        </Badge>
        <h1 className="mb-5 text-[1.75rem] font-extrabold leading-[1.15] tracking-[-0.02em] text-ink sm:text-[clamp(2rem,5vw,3.25rem)]">
          A Personal AI Agent for Builders
        </h1>
        <p className="mb-8 text-[clamp(1.0625rem,2.5vw,1.25rem)] leading-[1.6] text-ink-muted">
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
          <a
            href="https://github.com/azylman/aerial"
            className={CTA_PRIMARY_CLASS}
            target="_blank"
            rel="noopener noreferrer"
            data-testid="hero-cta-github"
          >
            GitHub Repository ↗
          </a>
          <a
            href={CLOUD_SHELL_URL}
            className={CTA_SECONDARY_CLASS}
            target="_blank"
            rel="noopener noreferrer"
            data-testid="hero-cta-gcp"
          >
            Deploy on Google Cloud ↗
          </a>
          <a href="#/docs" className={CTA_SECONDARY_CLASS} data-testid="hero-cta-handbook">
            Read the Docs →
          </a>
        </div>
      </div>

      {/* 3 Spec-Sheet Pillar Cards */}
      <div className="mt-8 grid grid-cols-[repeat(auto-fit,minmax(260px,1fr))] gap-5" data-testid="pillar-cards">
        {PILLAR_CARDS.map((pillar) => (
          <Card
            key={pillar.id}
            variant="glass"
            size="md"
            className="gap-0 rounded-xl border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-[1.375rem] backdrop-blur-md transition-[border-color,transform] duration-200 ease-out hover:-translate-y-0.5 hover:border-accent"
            data-testid={`pillar-card-${pillar.id}`}
          >
            <div className="mb-3 flex items-center gap-3">
              <span
                className="inline-flex size-9 shrink-0 items-center justify-center rounded-[0.5625rem] border border-accent/28 bg-accent/12 text-accent"
                aria-hidden="true"
              >
                {PILLAR_ICONS[pillar.id]}
              </span>
              <h2 className="text-lg font-bold text-ink">{pillar.title}</h2>
            </div>
            <p className="flex-1 text-[0.9375rem] leading-[1.55] text-ink-muted">{pillar.description}</p>
            <div className="mt-[1.125rem] flex flex-col gap-2">
              {pillar.specs.map((spec) => (
                <div
                  key={spec.id}
                  className="flex flex-col gap-1 rounded-[0.5625rem] border border-border bg-canvas px-[0.65rem] py-[0.55rem]"
                  data-testid={`pillar-spec-${spec.id}`}
                >
                  <div className="flex min-w-0 flex-wrap items-center justify-between gap-1.5">
                    <span className="inline-flex items-center gap-[0.35rem] whitespace-nowrap text-[0.78125rem] font-bold text-ink">
                      <span className="text-xs font-extrabold text-ok" aria-hidden="true">✓</span>
                      <span>{spec.capability}</span>
                    </span>
                    <span className="whitespace-nowrap rounded-[0.3125rem] border border-accent/28 bg-accent/12 px-[0.4rem] py-[0.125rem] font-mono text-[0.65625rem] font-semibold text-accent">
                      {spec.tech}
                    </span>
                  </div>
                  <div className="pl-[1.05rem] text-xs text-ink-muted">{spec.detail}</div>
                </div>
              ))}
            </div>
          </Card>
        ))}
      </div>

      {/* Works With Compatibility Strip */}
      <Card
        variant="glass"
        size="sm"
        className="mt-6 flex-col flex-wrap items-start justify-between gap-4 rounded-xl border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-4 backdrop-blur-md sm:flex-row sm:items-center sm:gap-x-6 sm:gap-y-4 sm:px-5 sm:py-4"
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
            <span className="mr-1 text-xs font-bold uppercase tracking-[0.08em] text-ink-muted">
              {group.label}
            </span>
            <div className="flex flex-wrap items-center gap-[0.4rem]">
              {group.items.map((item) => (
                <Badge
                  key={item}
                  tone="neutral"
                  size="md"
                  className="border-border bg-canvas px-[0.65rem] py-[0.2rem] text-[0.8125rem] font-semibold text-ink"
                >
                  {item}
                </Badge>
              ))}
            </div>
          </div>
        ))}
      </Card>

      {/* Filterable Competitor Comparison Matrix */}
      <section className="landing-section mt-[3.25rem] scroll-mt-24 sm:mt-20 sm:scroll-mt-[7.5rem]" id="comparison" data-testid="section-comparison">
        <ComparisonMatrix />
      </section>

      {/* Interactive Use-Case Gallery */}
      <section className="landing-section mt-[3.25rem] scroll-mt-24 sm:mt-20 sm:scroll-mt-[7.5rem]" id="use-cases" data-testid="section-use-cases">
        <UseCaseGallery />
      </section>

      {/* Interactive Factory Stepper */}
      <section className="landing-section mt-[3.25rem] scroll-mt-24 sm:mt-20 sm:scroll-mt-[7.5rem]" id="software-factory" data-testid="section-factory">
        <FactoryStepper />
      </section>

      {/* Chaos-Benchmarked Skill Refinement */}
      <section className="landing-section mt-[3.25rem] scroll-mt-24 sm:mt-20 sm:scroll-mt-[7.5rem]" id="skill-refinement" data-testid="section-skill-refinement">
        <SkillEvalSection />
      </section>

      {/* Security & Defense-in-Depth */}
      <section className="landing-section mt-[3.25rem] scroll-mt-24 sm:mt-20 sm:scroll-mt-[7.5rem]" id="security" data-testid="section-security">
        <SecuritySection />
      </section>

      {/* Under the Hood · Tech Stack */}
      <section className="landing-section mt-[3.25rem] scroll-mt-24 sm:mt-20 sm:scroll-mt-[7.5rem]" id="tech-stack" data-testid="section-tech-stack">
        <TechStackSection />
      </section>

      {/* Platform Quickstart */}
      <section className="landing-section mt-[3.25rem] scroll-mt-24 sm:mt-20 sm:scroll-mt-[7.5rem]" id="quickstart" data-testid="section-quickstart">
        <QuickstartSteps selectedPlatform={selectedPlatform} onSelectPlatform={handleSelectPlatform} />
      </section>

      {/* Frequently Asked Questions */}
      <section className="landing-section mt-[3.25rem] scroll-mt-24 sm:mt-20 sm:scroll-mt-[7.5rem]" id="faq" data-testid="section-faq">
        <FaqSection />
      </section>

      {/* Closing Bottom CTA Band */}
      <Card
        variant="glass"
        size="md"
        className="mt-14 items-center gap-5 rounded-2xl border-[0.5px] border-accent/35 bg-[var(--ae-glass-card)] px-5 py-8 text-center shadow-[var(--ae-glass-highlight),var(--ae-glass-shadow)] backdrop-blur-md sm:mt-20 sm:px-8 sm:py-11"
        data-testid="bottom-cta"
      >
        <h2 className="text-[clamp(1.5rem,3vw,2rem)] font-extrabold leading-[1.2] text-ink">
          Ready to run it on your own cluster?
        </h2>
        <p className="max-w-[620px] text-base leading-[1.6] text-ink-muted">
          Install locally on macOS, Windows, or Linux, deploy on Google Cloud, or explore the architecture docs first.
        </p>

        <InstallPill
          pillTestId="bottom-install-pill"
          copyBtnTestId="bottom-install-copy-btn"
          selectedPlatform={lastCliPlatform}
          onSelectPlatform={handleSelectPlatform}
          className="m-0 w-full max-w-[520px]"
        />

        <div className="flex w-full flex-col flex-wrap items-center justify-center gap-4 sm:w-auto sm:flex-row">
          <a
            href="https://github.com/azylman/aerial"
            className={CTA_PRIMARY_CLASS}
            target="_blank"
            rel="noopener noreferrer"
            data-testid="bottom-cta-github"
          >
            View on GitHub ↗
          </a>
          <a href="#/docs" className={CTA_SECONDARY_CLASS} data-testid="bottom-cta-handbook">
            Read the Docs →
          </a>
        </div>
      </Card>
    </section>
  );
}
