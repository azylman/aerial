import { useState, type ReactNode } from 'react';
import { FactoryStepper } from './FactoryStepper';
import {
  ENGINEERING_SKILLS,
  SKILL_CATEGORIES,
  SKILL_EVAL_STAGES,
  SkillEvalSection,
} from './SkillEvalSection';
import { SecuritySection, SECURITY_PILLARS } from './SecuritySection';
import { TechStackSection, TECH_STACK_LAYERS } from './TechStackSection';
import { ComparisonMatrix } from './ComparisonMatrix';
import {
  ALERT_ICON,
  CHECK_ICON,
  CLI_PLATFORM_BY_ID,
  CLI_QUICKSTART_PLATFORMS,
  CLOUD_SHELL_URL,
  COPY_ICON,
  detectDefaultPlatform,
  QuickstartSteps,
  type CliQuickstartPlatformId,
  type QuickstartPlatformId,
} from './QuickstartSteps';
import { UseCaseGallery, USE_CASE_SCENARIOS } from './UseCaseGallery';
import { FaqSection, FAQ_ITEMS, type FaqItem } from './FaqSection';
import { useCopyToClipboard } from '../useCopyToClipboard';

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
    { id: 'gitops-secrets', capability: 'Ingress, Secrets & RBAC', tech: 'Gateway + Scoped Auth', detail: 'LAN/edge routing, per-agent ServiceAccount RBAC & in-memory secret sync' },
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
  TechStackSection,
  TECH_STACK_LAYERS,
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
  const { copy, isCopied, isFailed } = useCopyToClipboard<CliQuickstartPlatformId>();
  const activePlatform = CLI_PLATFORM_BY_ID[selectedPlatform];
  const copied = isCopied(activePlatform.id);
  const failed = isFailed(activePlatform.id);

  return (
    <div className={`hero-install-pill ${className}`.trim()} data-testid={pillTestId}>
      <div className="install-pill-top">
        {badge && <span className="install-pill-badge">{badge}</span>}
        <div
          className="install-pill-platforms"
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
                className={`install-pill-platform-btn ${isActive ? 'active' : ''}`}
                onClick={() => onSelectPlatform(platform.id)}
                data-testid={`${pillTestId}-platform-${platform.id}`}
              >
                {platform.pillLabel}
              </button>
            );
          })}
        </div>
      </div>

      <div className="install-pill-row">
        <div className="install-pill-command">
          <span className="install-pill-prompt" aria-hidden="true">
            {activePlatform.prompt}
          </span>
          <code className="install-pill-code" title={activePlatform.command}>
            {activePlatform.shortLabel}
          </code>
        </div>
        <div className="install-pill-actions">
          <button
            type="button"
            className={`install-copy-btn ${copied ? 'copied' : ''} ${failed ? 'failed' : ''}`}
            onClick={() => copy(activePlatform.command, activePlatform.id)}
            aria-label={`Copy ${activePlatform.label} install command`}
            data-testid={copyBtnTestId}
          >
            <span className="copy-btn-icon" aria-hidden="true">
              {copied ? CHECK_ICON : failed ? ALERT_ICON : COPY_ICON}
            </span>
            <span>{copied ? 'Copied!' : failed ? 'Copy failed' : 'Copy'}</span>
          </button>
          {jumpHref && (
            <a href={jumpHref} className="install-guide-link" data-testid={jumpTestId}>
              Setup Guide ↓
            </a>
          )}
        </div>
      </div>
    </div>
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
    <section className="landing-view" data-testid="landing-view">
      {/* Hero Section */}
      <div className="hero-section" id="intro" data-testid="landing-hero">
        <div className="hero-tag">
          <span>Apache-2.0 Open Source</span>
          <span>•</span>
          <span>Self-Hosted</span>
        </div>
        <h1 className="hero-title">A Personal AI Agent for Builders</h1>
        <p className="hero-subtitle">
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

        <div className="hero-actions">
          <a
            href="https://github.com/azylman/aerial"
            className="btn-primary"
            target="_blank"
            rel="noopener noreferrer"
            data-testid="hero-cta-github"
          >
            GitHub Repository ↗
          </a>
          <a
            href={CLOUD_SHELL_URL}
            className="btn-secondary"
            target="_blank"
            rel="noopener noreferrer"
            data-testid="hero-cta-gcp"
          >
            Deploy on Google Cloud ↗
          </a>
          <a href="#/docs" className="btn-secondary" data-testid="hero-cta-handbook">
            Read the Docs →
          </a>
        </div>
      </div>

      {/* 3 Spec-Sheet Pillar Cards */}
      <div className="features-grid" data-testid="pillar-cards">
        {PILLAR_CARDS.map((pillar) => (
          <div key={pillar.id} className="feature-card" data-testid={`pillar-card-${pillar.id}`}>
            <div className="feature-card-header">
              <span className="feature-icon-box" aria-hidden="true">{PILLAR_ICONS[pillar.id]}</span>
              <h2 className="feature-title">{pillar.title}</h2>
            </div>
            <p className="feature-desc">{pillar.description}</p>
            <div className="pillar-spec-list">
              {pillar.specs.map((spec) => (
                <div key={spec.id} className="pillar-spec-row" data-testid={`pillar-spec-${spec.id}`}>
                  <div className="pillar-spec-top">
                    <span className="pillar-spec-capability"><span className="pillar-spec-check" aria-hidden="true">✓</span><span>{spec.capability}</span></span>
                    <span className="pillar-spec-tech">{spec.tech}</span>
                  </div>
                  <div className="pillar-spec-detail">{spec.detail}</div>
                </div>
              ))}
            </div>
          </div>
        ))}
      </div>

      {/* Works With Compatibility Strip */}
      <div
        className="works-with-strip"
        data-testid="works-with-strip"
        role="group"
        aria-label="Supported harnesses, models, and runtime"
      >
        {WORKS_WITH_GROUPS.map((group) => (
          <div key={group.id} className="works-with-group" data-testid={`works-with-group-${group.id}`}>
            <span className="works-with-label">{group.label}</span>
            <div className="works-with-items">
              {group.items.map((item) => (
                <span key={item} className="works-with-item">
                  {item}
                </span>
              ))}
            </div>
          </div>
        ))}
      </div>

      {/* Filterable Competitor Comparison Matrix */}
      <section className="landing-section" id="comparison" data-testid="section-comparison">
        <ComparisonMatrix />
      </section>

      {/* Interactive Use-Case Gallery */}
      <section className="landing-section" id="use-cases" data-testid="section-use-cases">
        <UseCaseGallery />
      </section>

      {/* Interactive Factory Stepper */}
      <section className="landing-section" id="software-factory" data-testid="section-factory">
        <FactoryStepper />
      </section>

      {/* Chaos-Benchmarked Skill Refinement */}
      <section className="landing-section" id="skill-refinement" data-testid="section-skill-refinement">
        <SkillEvalSection />
      </section>

      {/* Security & Defense-in-Depth */}
      <section className="landing-section" id="security" data-testid="section-security">
        <SecuritySection />
      </section>

      {/* Under the Hood · Tech Stack */}
      <section className="landing-section" id="tech-stack" data-testid="section-tech-stack">
        <TechStackSection />
      </section>

      {/* Platform Quickstart */}
      <section className="landing-section" id="quickstart" data-testid="section-quickstart">
        <QuickstartSteps selectedPlatform={selectedPlatform} onSelectPlatform={handleSelectPlatform} />
      </section>

      {/* Frequently Asked Questions */}
      <section className="landing-section" id="faq" data-testid="section-faq">
        <FaqSection />
      </section>

      {/* Closing Bottom CTA Band */}
      <div className="bottom-cta" data-testid="bottom-cta">
        <h2 className="bottom-cta-title">Ready to run it on your own cluster?</h2>
        <p className="bottom-cta-subtitle">
          Install locally on macOS, Windows, or Linux, deploy on Google Cloud, or explore the architecture docs first.
        </p>

        <InstallPill
          pillTestId="bottom-install-pill"
          copyBtnTestId="bottom-install-copy-btn"
          selectedPlatform={lastCliPlatform}
          onSelectPlatform={handleSelectPlatform}
          className="bottom-cta-pill"
        />

        <div className="bottom-cta-actions">
          <a
            href="https://github.com/azylman/aerial"
            className="btn-primary"
            target="_blank"
            rel="noopener noreferrer"
            data-testid="bottom-cta-github"
          >
            View on GitHub ↗
          </a>
          <a href="#/docs" className="btn-secondary" data-testid="bottom-cta-handbook">
            Read the Docs →
          </a>
        </div>
      </div>
    </section>
  );
}
