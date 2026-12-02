import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { parseRouteHash } from '../App';
import { HANDBOOK_CHAPTERS } from '../data/chapters';
import { ComparisonMatrix } from './ComparisonMatrix';
import { FACTORY_STAGES, FactoryStepper } from './FactoryStepper';
import { GlassBoxShowcase } from './GlassBoxShowcase';
import {
  FAQ_ITEMS,
  FaqSection,
  HERO_INSTALL_COMMAND,
  LandingView,
  PILLAR_CARDS,
  SecuritySection,
} from './LandingView';
import { QuickstartSteps } from './QuickstartSteps';
import { USE_CASE_SCENARIOS, UseCaseGallery } from './UseCaseGallery';

describe('LandingView Component', () => {
  afterEach(() => {
    cleanup();
  });

  it('renders landing hero, spec-sheet pillar cards with capability rows, and all showcase sections', () => {
    render(<LandingView />);

    expect(screen.queryByTestId('hero-cta-quickstart')).toBeNull();
    expect(screen.getByTestId('hero-cta-handbook')).toBeTruthy();
    expect(screen.getByTestId('hero-cta-github')).toBeTruthy();
    expect(screen.queryByTestId('integration-strip')).toBeNull();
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
    expect(within(screen.getByTestId('section-factory')).getByTestId('factory-stepper')).toBeTruthy();
    expect(within(screen.getByTestId('section-security')).getByTestId('security-section')).toBeTruthy();
    expect(within(screen.getByTestId('section-showcase')).getByTestId('glassbox-showcase')).toBeTruthy();
    expect(within(screen.getByTestId('section-comparison')).getByTestId('comparison-matrix')).toBeTruthy();
    expect(within(screen.getByTestId('section-quickstart')).getByTestId('quickstart-steps')).toBeTruthy();
    expect(within(screen.getByTestId('section-faq')).getByTestId('faq-section')).toBeTruthy();
  });
});

describe('GlassBoxShowcase Component', () => {
  afterEach(() => {
    cleanup();
  });

  it('switches between all 5 showcase tabs and renders their mockups', () => {
    render(<GlassBoxShowcase />);

    // Default tab: Console
    expect(screen.getByTestId('view-console')).toBeTruthy();
    expect(screen.getByTestId('console-turn-content')).toBeTruthy();

    // Toggle Console sub-view to Builds
    fireEvent.click(screen.getByTestId('console-btn-builds'));
    expect(screen.getByTestId('console-builds-content')).toBeTruthy();
    fireEvent.click(screen.getByTestId('console-btn-turn'));
    expect(screen.getByTestId('console-turn-content')).toBeTruthy();

    // Switch to AgentsView tab
    fireEvent.click(screen.getByTestId('tab-agentsview'));
    expect(screen.getByTestId('view-agentsview')).toBeTruthy();

    // Click through steps in AgentsView
    for (let i = 0; i < 5; i++) {
      fireEvent.click(screen.getByTestId(`step-btn-${i}`));
      expect(screen.getByTestId('step-details').textContent).toContain(`STEP #${i + 1}`);
    }

    // Switch to Restate tab
    fireEvent.click(screen.getByTestId('tab-restate'));
    expect(screen.getByTestId('view-restate')).toBeTruthy();
    expect(screen.getByTestId('restate-journal-content')).toBeTruthy();

    // Switch Restate view mode to RocksDB state
    fireEvent.click(screen.getByTestId('restate-btn-state'));
    expect(screen.getByTestId('restate-state-content')).toBeTruthy();
    fireEvent.click(screen.getByTestId('restate-btn-journal'));
    expect(screen.getByTestId('restate-journal-content')).toBeTruthy();

    // Switch to Vikunja tab
    fireEvent.click(screen.getByTestId('tab-vikunja'));
    expect(screen.getByTestId('view-vikunja')).toBeTruthy();

    // Test selection changes
    fireEvent.click(screen.getByTestId('card-task-102'));
    expect(screen.getByTestId('card-task-102').classList.contains('selected')).toBe(true);

    fireEvent.click(screen.getByTestId('card-task-101'));
    expect(screen.getByTestId('card-task-101').classList.contains('selected')).toBe(true);

    fireEvent.click(screen.getByTestId('card-task-103'));
    expect(screen.getByTestId('card-task-103').classList.contains('selected')).toBe(true);

    // Switch to Observability tab
    fireEvent.click(screen.getByTestId('tab-observability'));
    expect(screen.getByTestId('view-observability')).toBeTruthy();
    expect(screen.getByTestId('obs-metrics-content')).toBeTruthy();

    // Toggle Observability modes
    fireEvent.click(screen.getByTestId('obs-btn-logs'));
    expect(screen.getByTestId('obs-logs-content')).toBeTruthy();

    fireEvent.click(screen.getByTestId('obs-btn-traces'));
    expect(screen.getByTestId('obs-traces-content')).toBeTruthy();

    fireEvent.click(screen.getByTestId('obs-btn-metrics'));
    expect(screen.getByTestId('obs-metrics-content')).toBeTruthy();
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
    expect(detail.textContent).toContain('Stage 5: Self-Healing & Push GitOps');
    expect(nextBtn.hasAttribute('disabled')).toBe(true);

    // Navigate Backward: 5 -> 4
    fireEvent.click(prevBtn);
    expect(detail.textContent).toContain('Stage 4: CI & Adversarial Review');

    // Jump directly to Stage 2
    fireEvent.click(screen.getByTestId('stage-btn-2'));
    expect(detail.textContent).toContain('Stage 2: Isolated Branch & Pre-PR Review');
  });

  it('toggles self-healing remediation flow callout banner', () => {
    render(<FactoryStepper />);

    expect(screen.queryByTestId('remediation-banner')).toBeNull();

    const toggleBtn = screen.getByTestId('toggle-remediation');
    fireEvent.click(toggleBtn);

    expect(screen.getByTestId('remediation-banner')).toBeTruthy();

    fireEvent.click(toggleBtn);
    expect(screen.queryByTestId('remediation-banner')).toBeNull();
  });
});

describe('SecuritySection Component', () => {
  afterEach(() => {
    cleanup();
  });

  it('resolves all rendered card links and handbook CTA to valid handbook chapters and sections', () => {
    render(<SecuritySection />);

    const cardLinks = screen.getAllByRole('link', { name: /Read specification/i });
    expect(cardLinks.length).toBeGreaterThan(0);

    for (const link of cardLinks) {
      const route = parseRouteHash(link.getAttribute('href') ?? '');
      expect(route.view).toBe('docs');
      const chapter = HANDBOOK_CHAPTERS.find((ch) => ch.id === route.chapterId);
      expect(chapter).toBeDefined();
      expect(route.sectionId).toBeDefined();
      expect(chapter?.sections.some((sec) => sec.id === route.sectionId)).toBe(true);
    }

    const cta = screen.getByTestId('security-handbook-cta');
    const ctaRoute = parseRouteHash(cta.getAttribute('href') ?? '');
    expect(ctaRoute.view).toBe('docs');
    expect(HANDBOOK_CHAPTERS.some((ch) => ch.id === ctaRoute.chapterId)).toBe(true);
  });
});

describe('ComparisonMatrix Component', () => {
  afterEach(() => {
    cleanup();
  });

  it('filters competitors by category and search keyword in cards view', () => {
    render(<ComparisonMatrix />);

    // Default: all categories
    expect(screen.getByTestId('comp-card-home-ops')).toBeTruthy();
    expect(screen.getByTestId('comp-card-gas-town-beads')).toBeTruthy();
    expect(screen.getByTestId('comp-card-hermes-openclaw')).toBeTruthy();

    // Filter: Homelab & PaaS
    fireEvent.click(screen.getByTestId('comp-filter-homelab'));
    expect(screen.getByTestId('comp-card-home-ops')).toBeTruthy();
    expect(screen.queryByTestId('comp-card-gas-town-beads')).toBeNull();

    // Filter: Software Factories
    fireEvent.click(screen.getByTestId('comp-filter-factory'));
    expect(screen.getByTestId('comp-card-gas-town-beads')).toBeTruthy();
    expect(screen.queryByTestId('comp-card-home-ops')).toBeNull();

    // Filter: AI Agents
    fireEvent.click(screen.getByTestId('comp-filter-agent'));
    expect(screen.getByTestId('comp-card-hermes-openclaw')).toBeTruthy();
    expect(screen.queryByTestId('comp-card-gas-town-beads')).toBeNull();

    // Filter back to all
    fireEvent.click(screen.getByTestId('comp-filter-all'));

    // Search query
    const searchInput = screen.getByTestId('comp-search-input');
    fireEvent.change(searchInput, { target: { value: 'coolify' } });
    expect(screen.getByTestId('comp-card-coolify-dokploy')).toBeTruthy();
    expect(screen.queryByTestId('comp-card-home-ops')).toBeNull();

    // Empty search match
    fireEvent.change(searchInput, { target: { value: 'nonexistent-software-tool' } });
    expect(screen.getByText(/No competitors matched your search query/i)).toBeTruthy();
  });

  it('switches between Cards and Matrix table view modes with category and search filtering', () => {
    render(<ComparisonMatrix />);

    expect(screen.getByTestId('competitor-cards')).toBeTruthy();
    expect(screen.queryByTestId('comparison-table')).toBeNull();

    // Switch to Matrix view
    fireEvent.click(screen.getByTestId('view-matrix-btn'));
    expect(screen.getByTestId('comparison-table')).toBeTruthy();
    expect(screen.queryByTestId('competitor-cards')).toBeNull();
    expect(screen.getByTestId('matrix-row-0')).toBeTruthy();
    expect(screen.getByTestId('comp-search-input').getAttribute('placeholder')).toBe(
      'Filter comparison dimensions by keyword...'
    );

    // In Matrix view, filter by category
    fireEvent.click(screen.getByTestId('comp-filter-homelab'));
    const table = screen.getByTestId('comparison-table');
    expect(within(table).getByText('Homelab & PaaS')).toBeTruthy();
    expect(within(table).queryByText('Software Factories')).toBeNull();

    // In Matrix view, filter by search keyword
    const searchInput = screen.getByTestId('comp-search-input');
    fireEvent.change(searchInput, { target: { value: 'orchestration' } });
    expect(screen.getByText('Stateful Orchestration')).toBeTruthy();
    expect(screen.queryByText('Primary Architecture')).toBeNull();

    // Category-scoped search: 'sqlite' is only present in the AI Agents column, hidden under homelab filter
    fireEvent.change(searchInput, { target: { value: 'sqlite' } });
    expect(screen.getByText(/No comparison dimensions matched your search query/i)).toBeTruthy();

    // Reset filter to all: now 'sqlite' matches
    fireEvent.click(screen.getByTestId('comp-filter-all'));
    expect(screen.getByText('Stateful Orchestration')).toBeTruthy();

    // Unmatched search in Matrix view
    fireEvent.change(searchInput, { target: { value: 'unmatched-matrix-query' } });
    expect(screen.getByText(/No comparison dimensions matched your search query/i)).toBeTruthy();

    // Switch back to Cards view
    fireEvent.click(screen.getByTestId('view-cards-btn'));
    expect(screen.getByTestId('competitor-cards')).toBeTruthy();
    expect(screen.getByTestId('comp-search-input').getAttribute('placeholder')).toBe(
      'Filter by keyword or competitor...'
    );
  });
});

describe('QuickstartSteps Component', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
    cleanup();
  });

  it('renders full setup guide with PAT, Discord bot, and copyable bootstrap script', async () => {
    const writeTextMock = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, {
      clipboard: {
        writeText: writeTextMock,
      },
    });

    render(<QuickstartSteps />);

    expect(screen.getByTestId('step-card-1')).toBeTruthy();
    expect(screen.getByTestId('step-checklist-1').textContent).toContain('Personal access tokens');
    expect(screen.getByTestId('step-card-2')).toBeTruthy();
    expect(screen.getByTestId('step-checklist-2').textContent).toContain('Discord Developer Portal');
    expect(screen.getByTestId('step-card-3')).toBeTruthy();
    expect(screen.queryByTestId('copy-btn-1')).toBeNull();
    expect(screen.queryByTestId('copy-btn-2')).toBeNull();

    // Click copy button on Step 3 (bootstrap command)
    const copyBtn3 = screen.getByTestId('copy-btn-3');
    await act(async () => {
      fireEvent.click(copyBtn3);
    });

    expect(writeTextMock).toHaveBeenCalledWith(
      'curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/quickstart.sh | bash'
    );
    expect(screen.getByText('Copied to Clipboard!')).toBeTruthy();

    // Click copy again after 2000ms (resets timer for full 2500ms)
    act(() => {
      vi.advanceTimersByTime(2000);
    });
    await act(async () => {
      fireEvent.click(copyBtn3);
    });

    // 1000ms later (3000ms after first click), should STILL be copied
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByText('Copied to Clipboard!')).toBeTruthy();

    // Advance remaining 1500ms -> reverts to Copy Command
    act(() => {
      vi.advanceTimersByTime(1500);
    });
    expect(screen.getByText('Copy Command')).toBeTruthy();
  });

  it('handles clipboard failure gracefully and cleans up timer on unmount', async () => {
    const writeTextMock = vi.fn().mockRejectedValue(new Error('Permission denied'));
    Object.assign(navigator, {
      clipboard: {
        writeText: writeTextMock,
      },
    });

    const { unmount } = render(<QuickstartSteps />);

    const copyBtn = screen.getByTestId('copy-btn-3');
    await act(async () => {
      fireEvent.click(copyBtn);
    });

    expect(screen.queryByText('Copied to Clipboard!')).toBeNull();
    expect(screen.getByText('Copy failed, select manually')).toBeTruthy();

    // Advance 2500ms -> reverts to Copy Command
    act(() => {
      vi.advanceTimersByTime(2500);
    });
    expect(screen.getByText('Copy Command')).toBeTruthy();

    // Trigger failure again to test unmount cleanup
    await act(async () => {
      fireEvent.click(copyBtn);
    });
    expect(screen.getByText('Copy failed, select manually')).toBeTruthy();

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

  it('renders quick-install pill with bootstrap command without env vars, copy button, and full guide jump', () => {
    render(<LandingView />);

    const pill = screen.getByTestId('hero-install-pill');
    expect(pill.textContent).toContain(HERO_INSTALL_COMMAND);
    expect(HERO_INSTALL_COMMAND).not.toContain('GITHUB_PAT');
    expect(HERO_INSTALL_COMMAND).not.toContain('DISCORD_BOT_TOKEN');

    const jumpLink = screen.getByTestId('hero-install-jump');
    expect(jumpLink.getAttribute('href')).toBe('#quickstart');
    expect(jumpLink.textContent).toContain('Full Guide');
  });

  it('copies hero install command to clipboard and updates button label', async () => {
    const writeTextMock = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, {
      clipboard: {
        writeText: writeTextMock,
      },
    });

    render(<LandingView />);

    const copyBtn = screen.getByTestId('hero-install-copy-btn');
    expect(copyBtn.textContent).toContain('Copy');

    await act(async () => {
      fireEvent.click(copyBtn);
    });

    expect(writeTextMock).toHaveBeenCalledWith(HERO_INSTALL_COMMAND);
    expect(copyBtn.textContent).toContain('Copied!');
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

describe('UseCaseGallery Component', () => {
  afterEach(() => {
    cleanup();
  });

  it('renders all 5 scenario tabs and updates thread card, 5 checklist steps, tags, badges, and reply on click', () => {
    render(<UseCaseGallery />);

    expect(USE_CASE_SCENARIOS.map((s) => s.id)).toEqual([
      'portal-watch-phone',
      'web-checkout',
      'self-modify-agent',
      'ship-homelab-app',
      'triage-auto-fix',
    ]);

    for (const scenario of USE_CASE_SCENARIOS) {
      expect(screen.getByTestId(`usecase-tab-${scenario.id}`).textContent).toContain(scenario.pill);
    }

    expect(screen.getByTestId('usecase-tab-portal-watch-phone').classList.contains('active')).toBe(true);
    expect(screen.getByTestId('usecase-tab-portal-watch-phone').getAttribute('aria-selected')).toBe('true');

    for (const scenario of USE_CASE_SCENARIOS) {
      const tab = screen.getByTestId(`usecase-tab-${scenario.id}`);
      fireEvent.click(tab);

      expect(tab.classList.contains('active')).toBe(true);
      expect(tab.getAttribute('aria-selected')).toBe('true');

      const panel = screen.getByTestId('usecase-active-panel');
      expect(panel.textContent).toContain(scenario.channel);
      expect(panel.textContent).toContain(scenario.category);
      expect(screen.getByTestId('usecase-prompt').textContent).toBe(scenario.prompt);

      expect(scenario.steps).toHaveLength(5);
      scenario.steps.forEach((step, idx) => {
        const stepEl = screen.getByTestId(`usecase-step-${idx}`);
        expect(stepEl.textContent).toContain(step.text);
        if (step.tag) {
          expect(stepEl.textContent).toContain(step.tag);
        }
      });

      expect(panel.textContent).toContain(scenario.quote);
      expect(panel.textContent).toContain('5 of 5 done');
      for (const badge of scenario.stackBadges) {
        expect(panel.textContent).toContain(badge);
      }

      expect(screen.getByTestId('usecase-outcome').textContent).toBe(scenario.reply);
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

    // First item is expanded by default
    const firstBtn = screen.getByTestId(`faq-btn-${FAQ_ITEMS[0]!.id}`);
    expect(firstBtn.getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByTestId(`faq-answer-${FAQ_ITEMS[0]!.id}`)).toBeTruthy();
    expect(screen.getByTestId(`faq-answer-${FAQ_ITEMS[0]!.id}`).textContent).toContain(FAQ_ITEMS[0]!.answer);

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
