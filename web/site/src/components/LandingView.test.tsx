import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AERIAL_LOOP_STAGES, CATEGORY_BOUNDARIES, ComparisonMatrix } from './ComparisonMatrix';
import { FACTORY_STAGES, FactoryStepper } from './FactoryStepper';
import {
  ENGINEERING_SKILLS,
  FAQ_ITEMS,
  FaqSection,
  LandingView,
  PILLAR_CARDS,
  SecuritySection,
  SKILL_CATEGORIES,
  SKILL_EVAL_STAGES,
  SkillEvalSection,
  WORKS_WITH_GROUPS,
} from './LandingView';
import {
  CLOUD_SHELL_URL,
  detectDefaultPlatform,
  LINUX_INSTALL_COMMAND,
  MACOS_INSTALL_COMMAND,
  QUICKSTART_PLATFORMS,
  QuickstartSteps,
  WINDOWS_INSTALL_COMMAND,
} from './QuickstartSteps';
import { USE_CASE_SCENARIOS, UseCaseGallery } from './UseCaseGallery';

describe('LandingView Component', () => {
  afterEach(() => {
    cleanup();
  });

  it('renders landing hero, spec-sheet pillar cards with capability rows, and all showcase sections', () => {
    render(<LandingView />);

    expect(screen.queryByTestId('hero-cta-quickstart')).toBeNull();
    const handbookCta = screen.getByTestId('hero-cta-handbook');
    expect(handbookCta.getAttribute('href')).toBe('#/docs');
    expect(screen.getByTestId('hero-cta-github')).toBeTruthy();
    const gcpCta = screen.getByTestId('hero-cta-gcp');
    expect(gcpCta.getAttribute('href')).toBe(
      'https://shell.cloud.google.com/cloudshell/editor?cloudshell_git_repo=https://github.com/azylman/aerial&cloudshell_tutorial=deploy/gcp/cloudshell/tutorial.md&cloudshell_print=deploy/gcp/cloudshell/welcome.txt',
    );
    expect(gcpCta.getAttribute('target')).toBe('_blank');
    expect(gcpCta.getAttribute('rel')).toBe('noopener noreferrer');

    const worksWithStrip = screen.getByTestId('works-with-strip');
    for (const group of WORKS_WITH_GROUPS) {
      const groupEl = within(worksWithStrip).getByTestId(`works-with-group-${group.id}`);
      expect(groupEl.textContent).toContain(group.label);
      for (const item of group.items) {
        expect(groupEl.textContent).toContain(item);
      }
    }

    const bottomCta = screen.getByTestId('bottom-cta');
    const bottomGithub = within(bottomCta).getByTestId('bottom-cta-github');
    expect(bottomGithub.getAttribute('href')).toBe('https://github.com/azylman/aerial');
    expect(bottomGithub.getAttribute('target')).toBe('_blank');
    expect(bottomGithub.getAttribute('rel')).toBe('noopener noreferrer');
    const bottomHandbook = within(bottomCta).getByTestId('bottom-cta-handbook');
    expect(bottomHandbook.getAttribute('href')).toBe('#/docs');
    const pillarGrid = screen.getByTestId('pillar-cards');
    expect(PILLAR_CARDS).toHaveLength(3);
    for (const pillar of PILLAR_CARDS) {
      const card = within(pillarGrid).getByTestId(`pillar-card-${pillar.id}`);
      expect(within(card).getByRole('heading', { level: 2, name: pillar.title })).toBeTruthy();
      expect(card.textContent).toContain(pillar.description);
      for (const spec of pillar.specs) {
        const row = within(card).getByTestId(`pillar-spec-${spec.id}`);
        expect(row.textContent).toContain(spec.capability);
        expect(row.textContent).toContain(spec.tech);
        expect(row.textContent).toContain(spec.detail);
      }
    }

    expect(within(screen.getByTestId('section-use-cases')).getByTestId('use-case-gallery')).toBeTruthy();
    expect(within(screen.getByTestId('section-comparison')).getByTestId('comparison-matrix')).toBeTruthy();
    expect(within(screen.getByTestId('section-factory')).getByTestId('factory-stepper')).toBeTruthy();
    expect(within(screen.getByTestId('section-skill-refinement')).getByTestId('skill-eval-section')).toBeTruthy();
    expect(within(screen.getByTestId('section-security')).getByTestId('security-section')).toBeTruthy();
    expect(within(screen.getByTestId('section-tech-stack')).getByTestId('tech-stack-section')).toBeTruthy();
    expect(within(screen.getByTestId('section-quickstart')).getByTestId('quickstart-steps')).toBeTruthy();
    expect(within(screen.getByTestId('section-faq')).getByTestId('faq-section')).toBeTruthy();
    expect(screen.getByRole('region', { name: 'Other tools stop halfway. Aerial closes the loop.' })).toBe(
      screen.getByTestId('section-comparison'),
    );
    expect(screen.getByRole('region', { name: 'What Aerial Does in Practice' })).toBe(
      screen.getByTestId('section-use-cases'),
    );
    expect(screen.getByRole('region', { name: 'Autonomous Software Factory' })).toBe(
      screen.getByTestId('section-factory'),
    );
    expect(screen.getByRole('region', { name: 'Engineering Skills, Refined via RRSI' })).toBe(
      screen.getByTestId('section-skill-refinement'),
    );
    expect(screen.getByRole('region', { name: 'Setup Guide' })).toBe(
      screen.getByTestId('section-quickstart'),
    );
    expect(screen.getByRole('region', { name: 'Frequently Asked Questions' })).toBe(
      screen.getByTestId('section-faq'),
    );
    const sectionOrder = Array.from(
      document.querySelectorAll('[data-testid="landing-view"] > section'),
    ).map((el) => el.id);
    expect(sectionOrder).toEqual([
      'comparison',
      'use-cases',
      'software-factory',
      'skill-refinement',
      'security',
      'tech-stack',
      'quickstart',
      'faq',
    ]);
    const docsLinks = screen.getAllByRole('link', { name: /Read the Docs/ });
    expect(docsLinks).toHaveLength(2);
    expect(docsLinks[0]).toBe(handbookCta);
    expect(docsLinks[1]).toBe(bottomHandbook);
    expect(screen.getByRole('link', { name: /GitHub Repository/ })).toBe(
      screen.getByTestId('hero-cta-github'),
    );
    expect(screen.getByRole('link', { name: /Deploy on Google Cloud/ })).toBe(
      screen.getByTestId('hero-cta-gcp'),
    );
    expect(screen.getByRole('link', { name: /View on GitHub/ })).toBe(
      screen.getByTestId('bottom-cta-github'),
    );
  });
});

describe('FactoryStepper Component', () => {
  afterEach(() => {
    cleanup();
  });

  it('navigates through all 5 stages using step buttons and navigation arrows', () => {
    render(<FactoryStepper />);

    const detail = screen.getByTestId('stage-detail-content');
    const whatHappensCol = screen.getByTestId('stage-what-happens');
    const guardrailsCol = screen.getByTestId('stage-guardrails');
    const [stage1, stage2] = FACTORY_STAGES;
    if (!stage1 || !stage2) {
      throw new Error('Expected at least 2 factory stages');
    }

    expect(detail.textContent).toContain('Stage 1: Shared Task List');
    for (const item of stage1.whatHappens) {
      expect(whatHappensCol.textContent).toContain(item);
    }
    for (const item of stage1.guardrails) {
      expect(guardrailsCol.textContent).toContain(item);
    }

    const nextBtn = screen.getByTestId('next-stage-btn');
    const prevBtn = screen.getByTestId('prev-stage-btn');

    // Previous is initially disabled at Stage 1
    expect(prevBtn.hasAttribute('disabled')).toBe(true);

    // Navigate Forward: 1 -> 2 -> 3 -> 4 -> 5
    fireEvent.click(nextBtn);
    expect(detail.textContent).toContain('Stage 2: Isolated Branch & Pre-PR Review');
    for (const item of stage2.whatHappens) {
      expect(whatHappensCol.textContent).toContain(item);
    }
    for (const item of stage1.whatHappens) {
      expect(whatHappensCol.textContent).not.toContain(item);
    }
    for (const item of stage2.guardrails) {
      expect(guardrailsCol.textContent).toContain(item);
    }
    for (const item of stage1.guardrails) {
      expect(guardrailsCol.textContent).not.toContain(item);
    }
    expect(prevBtn.hasAttribute('disabled')).toBe(false);

    fireEvent.click(nextBtn);
    expect(detail.textContent).toContain('Stage 3: Parallel Multi-PR Pipeline');

    fireEvent.click(nextBtn);
    expect(detail.textContent).toContain('Stage 4: CI & Adversarial Review');

    fireEvent.click(nextBtn);
    expect(detail.textContent).toContain('Stage 5: Continuous Deployment & Self-Healing');
    expect(nextBtn.hasAttribute('disabled')).toBe(true);

    // Navigate Backward: 5 -> 4
    fireEvent.click(prevBtn);
    expect(detail.textContent).toContain('Stage 4: CI & Adversarial Review');

    // Jump directly to Stage 2
    fireEvent.click(screen.getByRole('button', { name: /Isolated Branch & Pre-PR Review/i }));
    expect(detail.textContent).toContain('Stage 2: Isolated Branch & Pre-PR Review');

    // Verify single outer Card with zero nested Cards
    const root = screen.getByTestId('factory-stepper');
    expect(root.querySelectorAll('[data-padding]')).toHaveLength(1);
    expect(root.querySelectorAll('[data-padding] [data-padding]')).toHaveLength(0);
    expect(whatHappensCol.getAttribute('data-padding')).toBeNull();
    expect(guardrailsCol.getAttribute('data-padding')).toBeNull();
    expect(screen.getByTestId('factory-stepper-scroll').querySelectorAll('[data-padding]')).toHaveLength(0);
  });

  it('toggles self-healing remediation flow callout banner', () => {
    render(<FactoryStepper />);

    expect(screen.queryByTestId('remediation-banner')).toBeNull();

    const toggleBtn = screen.getByTestId('toggle-remediation');
    expect(toggleBtn.getAttribute('aria-expanded')).toBe('false');
    expect(toggleBtn.getAttribute('aria-controls')).toBe('remediation-banner');
    fireEvent.click(toggleBtn);
    expect(toggleBtn.getAttribute('aria-expanded')).toBe('true');

    const banner = screen.getByTestId('remediation-banner');
    expect(banner).toBeTruthy();
    expect(banner.id).toBe('remediation-banner');
    expect(within(banner).getByRole('heading', { level: 3, name: 'Autonomous Self-Healing Loop' })).toBeTruthy();

    fireEvent.click(toggleBtn);
    expect(toggleBtn.getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByTestId('remediation-banner')).toBeNull();

    const skillsLink = screen.getByRole('link', { name: /Explore 8 Engineering Skills/ });
    expect(skillsLink.getAttribute('href')).toBe('#skill-refinement');
  });

  it('scrolls the active stage into view inside the horizontal stepper container on narrow viewports', () => {
    const origClientWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientWidth');
    const origGetBoundingClientRect = HTMLElement.prototype.getBoundingClientRect;
    const pageGutter = 16;
    const stepWidth = 160;
    let scrollBoxRef: HTMLElement | null = null;

    Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 200 });
    HTMLElement.prototype.getBoundingClientRect = function (this: HTMLElement): DOMRect {
      const scrollLeft = scrollBoxRef?.scrollLeft ?? 0;
      const stepId = this.dataset.stepId;
      if (stepId) {
        const left = pageGutter + (Number(stepId) - 1) * stepWidth - scrollLeft;
        return {
          x: left,
          y: 0,
          left,
          right: left + stepWidth,
          top: 0,
          bottom: 48,
          width: stepWidth,
          height: 48,
          toJSON: () => ({}),
        };
      }
      if (this.dataset.testid === 'factory-stepper-scroll') {
        return {
          x: pageGutter,
          y: 0,
          left: pageGutter,
          right: pageGutter + 200,
          top: 0,
          bottom: 48,
          width: 200,
          height: 48,
          toJSON: () => ({}),
        };
      }
      return origGetBoundingClientRect.call(this);
    };

    try {
      render(<FactoryStepper />);
      const scrollBox = screen.getByTestId('factory-stepper-scroll');
      scrollBoxRef = scrollBox;
      scrollBox.scrollLeft = 0;

      // Advance to Stage 3 (container-relative 320..480 > viewport 0..200) -> scrolls right to 280
      fireEvent.click(screen.getByTestId('next-stage-btn'));
      fireEvent.click(screen.getByTestId('next-stage-btn'));
      expect(scrollBox.scrollLeft).toBe(280);

      // Jump back to Stage 1 (container-relative 0 < scrollLeft 280) -> scrolls left to 0 (ignoring 16px gutter)
      fireEvent.click(screen.getByTestId('prev-stage-btn'));
      fireEvent.click(screen.getByTestId('prev-stage-btn'));
      expect(scrollBox.scrollLeft).toBe(0);
    } finally {
      if (origClientWidth) Object.defineProperty(HTMLElement.prototype, 'clientWidth', origClientWidth);
      HTMLElement.prototype.getBoundingClientRect = origGetBoundingClientRect;
    }
  });
});

describe('SkillEvalSection Component', () => {
  afterEach(() => {
    cleanup();
  });

  it('renders all 8 engineering skills with links, filters by category, shows all 4 RRSI stages, and zero handbook links', () => {
    render(<SkillEvalSection />);

    expect(ENGINEERING_SKILLS).toHaveLength(8);
    expect(SKILL_CATEGORIES).toHaveLength(4);

    const catalog = screen.getByTestId('skill-eval-catalog');
    for (const skill of ENGINEERING_SKILLS) {
      const card = within(catalog).getByTestId(`skill-card-${skill.id}`);
      expect(within(card).getByRole('heading', { level: 3, name: skill.name })).toBeTruthy();
      expect(card.textContent).toContain(skill.id);
      expect(card.textContent).toContain(skill.suites);
      expect(card.textContent).toContain(skill.summary);

      const docLink = within(card).getByTestId(`skill-doc-link-${skill.id}`);
      expect(docLink.getAttribute('href')).toBe(
        `https://github.com/azylman/aerial/blob/main/.agents/skills/discord/${skill.id}/SKILL.md`,
      );
      expect(docLink.getAttribute('rel')).toBe('noopener noreferrer');
      expect(docLink.getAttribute('aria-label')).toBe(`Read SKILL.md for ${skill.name}`);

      const benchLink = within(card).getByTestId(`skill-bench-link-${skill.id}`);
      expect(benchLink.getAttribute('href')).toBe(
        `https://github.com/azylman/aerial-rrsi-domains/tree/main/domains/${skill.id}`,
      );
      expect(benchLink.getAttribute('rel')).toBe('noopener noreferrer');
      expect(benchLink.getAttribute('aria-label')).toBe(`Benchmark suites for ${skill.name}`);
    }

    // Category filter tabs narrow visible skills cleanly
    fireEvent.click(screen.getByTestId('skill-filter-code-arch'));
    expect(screen.getByTestId('skill-filter-code-arch').getAttribute('aria-selected')).toBe('true');
    expect(screen.queryByTestId('skill-card-system-design-resilience')).toBeTruthy();
    expect(screen.queryByTestId('skill-card-writing-go')).toBeTruthy();
    expect(screen.queryByTestId('skill-card-mcp-builder')).toBeTruthy();
    expect(screen.queryByTestId('skill-card-frontend-design')).toBeNull();

    fireEvent.click(screen.getByTestId('skill-filter-ui-docs'));
    expect(screen.queryByTestId('skill-card-frontend-design')).toBeTruthy();
    expect(screen.queryByTestId('skill-card-technical-writing')).toBeTruthy();
    expect(screen.queryByTestId('skill-card-writing-go')).toBeNull();

    fireEvent.click(screen.getByTestId('skill-filter-all'));
    expect(within(screen.getByTestId('skill-eval-catalog-grid')).getAllByRole('article')).toHaveLength(8);

    expect(SKILL_EVAL_STAGES).toHaveLength(4);
    for (const stage of SKILL_EVAL_STAGES) {
      const card = screen.getByTestId(`skill-eval-stage-${stage.id}`);
      expect(within(card).getByRole('heading', { level: 3, name: stage.title })).toBeTruthy();
      expect(card.textContent).toContain(stage.badge);
      expect(card.textContent).toContain(stage.summary);
      for (const bullet of stage.bullets) {
        expect(card.textContent).toContain(bullet);
      }
    }

    const rrsiLink = screen.getByTestId('skill-eval-rrsi-link');
    expect(rrsiLink.getAttribute('href')).toBe('https://github.com/google-research/rrsi');
    expect(rrsiLink.getAttribute('target')).toBe('_blank');
    expect(rrsiLink.getAttribute('rel')).toBe('noopener noreferrer');

    const domainsLink = screen.getByTestId('skill-eval-domains-link');
    expect(domainsLink.getAttribute('href')).toBe('https://github.com/azylman/aerial-rrsi-domains');
    expect(domainsLink.getAttribute('rel')).toBe('noopener noreferrer');

    const harnessLink = screen.getByTestId('skill-eval-harness-link');
    expect(harnessLink.getAttribute('href')).toBe('https://github.com/azylman/aerial/tree/main/rrsi');
    expect(harnessLink.getAttribute('target')).toBe('_blank');
    expect(harnessLink.getAttribute('rel')).toBe('noopener noreferrer');

    const docsLinks = Array.from(document.querySelectorAll('a[href^="#/docs"]'));
    expect(docsLinks).toHaveLength(0);
  });
});

describe('SecuritySection Component', () => {
  afterEach(() => {
    cleanup();
  });

  it('renders without handbook links', () => {
    render(<SecuritySection />);

    expect(screen.queryByTestId('security-handbook-cta')).toBeNull();
    expect(screen.queryAllByRole('link', { name: /Read specification/i })).toHaveLength(0);
  });
});

describe('ComparisonMatrix Component', () => {
  afterEach(() => {
    cleanup();
  });

  it('renders the 3 category boundary cards, Aerial closed-loop stages, and footer without legacy table or filter controls', () => {
    render(<ComparisonMatrix />);

    const grid = screen.getByTestId('comparison-category-grid');
    expect(CATEGORY_BOUNDARIES.map((cat) => cat.id)).toEqual(['agents', 'runners', 'homelab']);
    for (const cat of CATEGORY_BOUNDARIES) {
      const card = within(grid).getByTestId(`comparison-category-${cat.id}`);
      expect(within(card).getByRole('heading', { level: 3, name: cat.name })).toBeTruthy();
      expect(card.textContent).toContain(cat.examples);
      expect(card.textContent).toContain(`Great at: ${cat.greatAt}`);
      expect(card.textContent).toContain(`Stops at: ${cat.stopsAt}`);
      expect(card.textContent).toContain('Keep if:');
      expect(card.textContent).toContain(cat.keepIf);
    }

    const loopCard = screen.getByTestId('comparison-aerial-loop');
    expect(loopCard.textContent).toContain('Aerial Closed-Loop');
    expect(loopCard.textContent).toContain(
      'One self-hosted agent for everyday tasks and your own apps, covering the full software-development lifecycle',
    );
    expect(AERIAL_LOOP_STAGES).toHaveLength(4);
    for (const stage of AERIAL_LOOP_STAGES) {
      const stageEl = within(loopCard).getByTestId(`comparison-loop-stage-${stage.step}`);
      expect(stageEl.textContent).toContain(String(stage.step));
      expect(stageEl.textContent).toContain(stage.title);
      expect(stageEl.textContent).toContain(stage.detail);
    }

    expect(screen.queryByTestId('comparison-table')).toBeNull();
    expect(screen.queryByTestId('competitor-cards')).toBeNull();
    expect(screen.queryByTestId('comp-search-input')).toBeNull();
    expect(screen.queryByTestId('view-matrix-btn')).toBeNull();
  });
});

describe('detectDefaultPlatform helper', () => {
  it('detects Windows, Linux, and defaults to macOS for macOS, mobile, or unknown user agents', () => {
    expect(detectDefaultPlatform('Mozilla/5.0 (Windows NT 10.0; Win64; x64)')).toBe('windows');
    expect(detectDefaultPlatform('Mozilla/5.0 (X11; Linux x86_64)')).toBe('linux');
    expect(detectDefaultPlatform('Mozilla/5.0 (Linux; Android 14; Pixel 8)')).toBe('macos');
    expect(detectDefaultPlatform('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)')).toBe('macos');
    expect(detectDefaultPlatform('Aerial/1.0 Darwin/24.0.0')).toBe('macos');
    expect(detectDefaultPlatform('Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)')).toBe('macos');
    expect(detectDefaultPlatform('')).toBe('macos');
  });
});

describe('QuickstartSteps Component', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  });

  afterEach(() => {
    vi.useRealTimers();
    cleanup();
  });

  it('renders streamlined setup guide with all 4 platform tabs, keyboard nav, GCP CTA, and per-platform clipboard copy', async () => {
    const writeTextMock = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, {
      clipboard: {
        writeText: writeTextMock,
      },
    });

    render(<QuickstartSteps />);

    expect(screen.getByTestId('step-card-1')).toBeTruthy();
    expect(screen.queryByTestId('step-card-2')).toBeNull();
    expect(screen.queryByTestId('step-card-3')).toBeNull();
    expect(screen.queryByTestId('step-checklist-1')).toBeNull();
    expect(screen.queryByTestId('step-checklist-2')).toBeNull();

    // Verify all 4 platform tabs render and switch panels cleanly
    expect(QUICKSTART_PLATFORMS).toHaveLength(4);
    for (const platform of QUICKSTART_PLATFORMS) {
      const tab = screen.getByTestId(`quickstart-tab-${platform.id}`);
      fireEvent.click(tab);
      expect(tab.getAttribute('aria-selected')).toBe('true');
      expect(tab.getAttribute('tabindex')).toBe('0');
      const panel = screen.getByTestId(`quickstart-panel-${platform.id}`);
      expect(panel.textContent).toContain(platform.title);
      expect(panel.textContent).toContain(platform.requirements);
      if (platform.id === 'gcp') {
        expect(panel.textContent).not.toContain(platform.command);
        expect(within(panel).queryByTestId('copy-btn-1')).toBeNull();
        expect(panel.querySelector('[data-slot="code-block"]')).toBeNull();
      } else {
        expect(panel.textContent).toContain(platform.command);
        expect(within(panel).getByTestId('copy-btn-1')).toBeTruthy();
      }
    }

    // Verify GCP CTA link when GCP tab is active
    const gcpPanel = screen.getByTestId('quickstart-panel-gcp');
    const gcpLink = within(gcpPanel).getByRole('link', { name: /Open in Cloud Shell/ });
    expect(gcpLink.getAttribute('href')).toBe(CLOUD_SHELL_URL);
    expect(gcpLink.getAttribute('target')).toBe('_blank');
    expect(gcpLink.getAttribute('rel')).toBe('noopener noreferrer');

    // WAI-ARIA keyboard navigation: ArrowRight wraps from last (gcp) to first (macos)
    const gcpTab = screen.getByTestId('quickstart-tab-gcp');
    gcpTab.focus();
    fireEvent.keyDown(gcpTab, { key: 'ArrowRight' });
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.getByTestId('quickstart-tab-macos').getAttribute('aria-selected')).toBe('true');

    // ArrowLeft wraps from first (macos) to last (gcp)
    fireEvent.keyDown(screen.getByTestId('quickstart-tab-macos'), { key: 'ArrowLeft' });
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.getByTestId('quickstart-tab-gcp').getAttribute('aria-selected')).toBe('true');

    // Home jumps to first (macos), End jumps to last (gcp), unhandled key is ignored
    fireEvent.keyDown(screen.getByTestId('quickstart-tab-gcp'), { key: 'Home' });
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.getByTestId('quickstart-tab-macos').getAttribute('aria-selected')).toBe('true');
    fireEvent.keyDown(screen.getByTestId('quickstart-tab-macos'), { key: 'End' });
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.getByTestId('quickstart-tab-gcp').getAttribute('aria-selected')).toBe('true');
    fireEvent.keyDown(screen.getByTestId('quickstart-tab-gcp'), { key: 'a' });
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.getByTestId('quickstart-tab-gcp').getAttribute('aria-selected')).toBe('true');

    // Copy macOS command, then switch to Linux and verify copied state is isolated per platform
    fireEvent.click(screen.getByTestId('quickstart-tab-macos'));
    const copyBtn1 = screen.getByTestId('copy-btn-1');
    await act(async () => {
      fireEvent.click(copyBtn1);
    });
    expect(writeTextMock).toHaveBeenCalledWith(MACOS_INSTALL_COMMAND);
    expect(screen.getByTestId('copy-btn-1').textContent).toContain('Copied to Clipboard!');

    fireEvent.click(screen.getByTestId('quickstart-tab-linux'));
    expect(screen.getByTestId('copy-btn-1').textContent).toContain('Copy Command');

    // Verify setup notes use product names and scaling callout omits raw file paths
    const stepCardText = screen.getByTestId('step-card-1').textContent ?? '';
    expect(stepCardText).toContain('Google Antigravity, Claude Code, OpenAI Codex, and Muse Code');
    expect(stepCardText).not.toContain('scripts/install-macos.sh');
    expect(stepCardText).not.toContain('http://127.0.0.1:30090/setup');
    const scalingText = screen.getByTestId('scaling-callout').textContent ?? '';
    expect(scalingText).not.toContain('scripts/quickstart.sh');
    expect(scalingText).not.toContain('cluster-overrides.yaml');

    // Click copy button on Linux tab
    await act(async () => {
      fireEvent.click(screen.getByTestId('copy-btn-1'));
    });
    expect(writeTextMock).toHaveBeenCalledWith(LINUX_INSTALL_COMMAND);
    expect(screen.getByTestId('copy-btn-1').textContent).toContain('Copied to Clipboard!');

    // Click copy again after 2000ms (resets timer for full 2500ms)
    act(() => {
      vi.advanceTimersByTime(2000);
    });
    await act(async () => {
      fireEvent.click(screen.getByTestId('copy-btn-1'));
    });

    // 1000ms later (3000ms after first click), should STILL be copied
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByTestId('copy-btn-1').textContent).toContain('Copied to Clipboard!');

    // Advance remaining 1500ms -> reverts to Copy Command
    act(() => {
      vi.advanceTimersByTime(1500);
    });
    expect(screen.getByTestId('copy-btn-1').textContent).toContain('Copy Command');
  });

  it('handles clipboard failure gracefully and cleans up timer on unmount', async () => {
    const writeTextMock = vi.fn().mockRejectedValue(new Error('Permission denied'));
    Object.assign(navigator, {
      clipboard: {
        writeText: writeTextMock,
      },
    });

    const { unmount } = render(<QuickstartSteps />);

    const copyBtn = screen.getByTestId('copy-btn-1');
    await act(async () => {
      fireEvent.click(copyBtn);
    });

    expect(screen.queryByText('Copied to Clipboard!')).toBeNull();
    expect(copyBtn.textContent).toContain('Copy failed, select manually');

    // Advance 2500ms -> reverts to Copy Command
    act(() => {
      vi.advanceTimersByTime(2500);
    });
    expect(copyBtn.textContent).toContain('Copy Command');

    // Trigger failure again to test unmount cleanup
    await act(async () => {
      fireEvent.click(copyBtn);
    });
    expect(copyBtn.textContent).toContain('Copy failed, select manually');

    // Verify timer is registered before unmount
    expect(vi.getTimerCount()).toBe(1);

    // Unmount cancels pending timer via effect cleanup
    unmount();
    expect(vi.getTimerCount()).toBe(0);
  });
});

describe('LandingView Hero Quick-Install Pill', () => {
  afterEach(() => {
    cleanup();
  });

  it('switches platforms across Hero pill, QuickstartSteps, and Bottom CTA pill while keeping CLI pill on GCP selection', async () => {
    const writeTextMock = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, {
      clipboard: {
        writeText: writeTextMock,
      },
    });

    render(<LandingView />);

    const pill = screen.getByTestId('hero-install-pill');
    const jumpLink = screen.getByTestId('hero-install-jump');
    expect(jumpLink.getAttribute('href')).toBe('#quickstart');

    // Switch to macOS
    fireEvent.click(screen.getByTestId('hero-install-pill-platform-macos'));
    expect(pill.querySelector('[data-prompt="true"]')?.textContent).toBe('$');
    expect(pill.querySelector('[data-slot="inline-code"]')?.textContent).toBe(MACOS_INSTALL_COMMAND);
    expect(screen.getByTestId('quickstart-tab-macos').getAttribute('aria-selected')).toBe('true');

    // Switch to Windows (PowerShell prompt)
    fireEvent.click(screen.getByTestId('hero-install-pill-platform-windows'));
    expect(pill.querySelector('[data-prompt="true"]')?.textContent).toBe('PS>');
    expect(pill.querySelector('[data-slot="inline-code"]')?.textContent).toBe(WINDOWS_INSTALL_COMMAND);
    expect(screen.getByTestId('quickstart-tab-windows').getAttribute('aria-selected')).toBe('true');

    await act(async () => {
      fireEvent.click(screen.getByTestId('hero-install-copy-btn'));
    });
    expect(writeTextMock).toHaveBeenCalledWith(WINDOWS_INSTALL_COMMAND);
    expect(screen.getByTestId('hero-install-copy-btn').textContent).toContain('Copied!');

    // Switch to Linux and verify copied state resets
    fireEvent.click(screen.getByTestId('hero-install-pill-platform-linux'));
    expect(pill.querySelector('[data-slot="inline-code"]')?.textContent).toBe(LINUX_INSTALL_COMMAND);
    expect(screen.getByTestId('hero-install-copy-btn').textContent).toContain('Copy');

    // Selecting GCP in QuickstartSteps keeps InstallPill on last CLI platform (linux)
    fireEvent.click(screen.getByTestId('quickstart-tab-gcp'));
    expect(screen.getByTestId('quickstart-panel-gcp')).toBeTruthy();
    expect(pill.querySelector('[data-slot="inline-code"]')?.textContent).toBe(LINUX_INSTALL_COMMAND);
  });

  it('handles hero install clipboard failure gracefully', async () => {
    const writeTextMock = vi.fn().mockRejectedValue(new Error('Permission denied'));
    Object.assign(navigator, {
      clipboard: {
        writeText: writeTextMock,
      },
    });

    render(<LandingView />);

    const copyBtn = screen.getByTestId('hero-install-copy-btn');
    await act(async () => {
      fireEvent.click(copyBtn);
    });

    expect(copyBtn.textContent).toContain('Copy failed');
  });
});

describe('LandingView Bottom CTA Quick-Install Pill', () => {
  afterEach(() => {
    cleanup();
  });

  it('copies selected platform install command from bottom CTA and updates button label', async () => {
    const writeTextMock = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, {
      clipboard: {
        writeText: writeTextMock,
      },
    });

    render(<LandingView />);

    fireEvent.click(screen.getByTestId('bottom-install-pill-platform-linux'));
    const copyBtn = screen.getByTestId('bottom-install-copy-btn');
    expect(copyBtn.textContent).toContain('Copy');

    await act(async () => {
      fireEvent.click(copyBtn);
    });

    expect(writeTextMock).toHaveBeenCalledWith(LINUX_INSTALL_COMMAND);
    expect(copyBtn.textContent).toContain('Copied!');
  });
});

describe('UseCaseGallery Component', () => {
  afterEach(() => {
    cleanup();
  });

  it('renders all 7 scenario tabs and updates thread card, 5 checklist steps, tags, badges, and reply on click', () => {
    render(<UseCaseGallery />);

    expect(USE_CASE_SCENARIOS.map((s) => s.id)).toEqual([
      'portal-watch-phone',
      'web-checkout',
      'proactive-email-restock',
      'self-modify-agent',
      'ship-homelab-app',
      'proactive-cluster-triage',
      'refine-skill-evals',
    ]);

    for (const scenario of USE_CASE_SCENARIOS) {
      expect(screen.getByTestId(`usecase-tab-${scenario.id}`).textContent).toContain(scenario.pill);
    }

    expect(screen.getByTestId('usecase-tab-portal-watch-phone').getAttribute('aria-selected')).toBe('true');

    for (const scenario of USE_CASE_SCENARIOS) {
      const tab = screen.getByTestId(`usecase-tab-${scenario.id}`);
      fireEvent.click(tab);

      expect(tab.getAttribute('aria-selected')).toBe('true');

      const panel = screen.getByTestId('usecase-active-panel');
      expect(panel.textContent).toContain(scenario.channel);
      expect(panel.textContent).toContain(scenario.threadTitle);
      expect(panel.textContent).toContain(scenario.cardTitle);
      expect(panel.textContent).toContain(scenario.category);
      if (scenario.proactive) {
        expect(panel.textContent).toContain(scenario.proactive.badge);
        expect(panel.textContent).toContain(scenario.proactive.meta);
        expect(screen.getByTestId('usecase-prompt').textContent).toContain(scenario.prompt);
        const optionsBox = screen.getByTestId('usecase-approval-options');
        expect(optionsBox.getAttribute('role')).toBe('group');
        expect(optionsBox.getAttribute('aria-label')).toBe('Action options');
        for (const opt of scenario.proactive.options) {
          const optEl = within(optionsBox).getByTestId(`usecase-option-${opt.id}`);
          expect(optEl.textContent).toContain(opt.label);
          if (opt.selected) {
            expect(optEl.textContent).toContain('Selected: ');
          }
        }
        expect(screen.getByTestId('usecase-user-choice').textContent).toBe(scenario.proactive.userChoice);
      } else {
        expect(panel.textContent).toContain('You');
        expect(screen.getByTestId('usecase-prompt').textContent).toBe(scenario.prompt);
      }

      expect(panel.textContent).toContain('Done — 5 of 5 completed');
      expect(scenario.steps).toHaveLength(5);
      scenario.steps.forEach((step, idx) => {
        const stepEl = screen.getByTestId(`usecase-step-${idx}`);
        expect(stepEl.textContent).toContain(step.text);
        if (step.tag) {
          expect(stepEl.textContent).toContain(step.tag);
        }
        if (step.repo) {
          expect(stepEl.textContent).toContain(step.repo);
        }
        if (step.prLabel) {
          expect(stepEl.textContent).toContain(step.prLabel);
        }
        if (step.duration) {
          expect(stepEl.textContent).toContain(step.duration);
        }
      });

      expect(panel.querySelector('.usecase-step-subline')).toBeNull();
      expect(panel.querySelector('.usecase-embed-quote')).toBeNull();
      expect(panel.textContent).toContain(`Duration ${scenario.duration}`);
      expect(panel.textContent).not.toContain('5 of 5 done');
      for (const badge of scenario.stackBadges) {
        expect(panel.textContent).toContain(badge);
      }

      expect(screen.getByTestId('usecase-outcome').textContent).toBe(scenario.reply);
      expect(screen.getByTestId('usecase-outcome').getAttribute('role')).toBe('note');
    }
  });

  it('renders check-circle icons with distinct tones for tagged steps', () => {
    render(<UseCaseGallery />);
    fireEvent.click(screen.getByTestId('usecase-tab-web-checkout'));

    const panel = screen.getByTestId('usecase-active-panel');
    const okBadges = Array.from(panel.querySelectorAll('[data-testid^="usecase-step-"] [data-step-tone="ok"]'));
    const warnBadges = Array.from(panel.querySelectorAll('[data-testid^="usecase-step-"] [data-step-tone="warn"]'));

    expect(okBadges.length).toBeGreaterThan(0);
    expect(warnBadges.length).toBeGreaterThan(0);

    for (const badge of [...okBadges, ...warnBadges]) {
      const icon = badge.querySelector('[data-slot="icon"]');
      expect(icon?.getAttribute('data-name')).toBe('check-circle');
      expect(icon?.getAttribute('aria-hidden')).toBe('true');
    }

    expect(okBadges[0]!.classList.contains('text-ok')).toBe(true);
    expect(okBadges[0]!.classList.contains('text-warn')).toBe(false);
    expect(warnBadges[0]!.classList.contains('text-warn')).toBe(true);
    expect(warnBadges[0]!.classList.contains('text-ok')).toBe(false);
  });

  it('keeps a single outer Card with flat message containers and an accented progress rail', () => {
    render(<UseCaseGallery />);

    for (const scenarioId of ['portal-watch-phone', 'proactive-email-restock']) {
      fireEvent.click(screen.getByTestId(`usecase-tab-${scenarioId}`));
      const panel = screen.getByTestId('usecase-active-panel');
      expect(panel.querySelectorAll('[data-padding]')).toHaveLength(1);
      expect(panel.querySelectorAll('[data-padding] [data-padding]')).toHaveLength(0);

      const promptEl = screen.getByTestId('usecase-prompt');
      expect(promptEl.getAttribute('data-padding')).toBeNull();
      expect(promptEl.classList.contains('bg-canvas')).toBe(true);

      const stepList = panel.querySelector('ul')!;
      const embedContainer = stepList.parentElement!;
      expect(embedContainer.classList.contains('border-l-2')).toBe(true);
      expect(embedContainer.classList.contains('border-accent')).toBe(true);
      expect(embedContainer.classList.contains('bg-canvas')).toBe(true);
    }
  });
});

describe('FaqSection Component', () => {
  afterEach(() => {
    cleanup();
  });

  it('renders FAQ section and handles accordion toggle state across all items', () => {
    render(<FaqSection />);

    const section = screen.getByTestId('faq-section');
    expect(section).toBeTruthy();

    // First item is expanded by default with proper heading trigger + labelled region
    const firstBtn = screen.getByTestId(`faq-btn-${FAQ_ITEMS[0]!.id}`);
    expect(firstBtn.getAttribute('aria-expanded')).toBe('true');
    expect(firstBtn.closest('h3')).toBeTruthy();
    const firstPanel = screen.getByTestId(`faq-answer-${FAQ_ITEMS[0]!.id}`);
    expect(firstPanel).toBeTruthy();
    expect(firstPanel.getAttribute('aria-labelledby')).toBe(firstBtn.id);
    expect(firstPanel.textContent).toContain(FAQ_ITEMS[0]!.answer);

    // Clicking first item collapses it
    fireEvent.click(firstBtn);
    expect(firstBtn.getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByTestId(`faq-answer-${FAQ_ITEMS[0]!.id}`)).toBeNull();

    // Re-expanding first item
    fireEvent.click(firstBtn);
    expect(firstBtn.getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByTestId(`faq-answer-${FAQ_ITEMS[0]!.id}`)).toBeTruthy();

    // Clicking through remaining items: each expands when clicked
    for (let i = 1; i < FAQ_ITEMS.length; i++) {
      const item = FAQ_ITEMS[i]!;
      const btn = screen.getByTestId(`faq-btn-${item.id}`);
      expect(btn.getAttribute('aria-expanded')).toBe('false');
      expect(screen.queryByTestId(`faq-answer-${item.id}`)).toBeNull();

      fireEvent.click(btn);
      expect(btn.getAttribute('aria-expanded')).toBe('true');
      const answerPanel = screen.getByTestId(`faq-answer-${item.id}`);
      expect(answerPanel).toBeTruthy();
      expect(answerPanel.textContent).toContain(item.answer);
    }
  });
});
