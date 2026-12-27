import { useId, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';
import { Badge, Card, CopyButton, cn } from '@aerial/ui';

export type QuickstartPlatformId = 'macos' | 'windows' | 'linux' | 'gcp';
export type CliQuickstartPlatformId = Exclude<QuickstartPlatformId, 'gcp'>;

export interface QuickstartPlatform {
  id: QuickstartPlatformId;
  label: string;
  badge: string;
  title: string;
  summary: string;
  requirements: string;
  shell: 'bash' | 'powershell';
  prompt: '$' | 'PS>';
  shortLabel: string;
  command: string;
  ctaUrl?: string;
  ctaLabel?: string;
  automates: readonly ReactNode[];
  nextSteps: readonly ReactNode[];
}

export interface CliQuickstartPlatform extends QuickstartPlatform {
  id: CliQuickstartPlatformId;
  pillLabel: string;
  pillTitle: string;
}

export interface SetupGuideStep {
  id: number;
  title: string;
  badge: string;
  summary: string;
  hasPlatformSelector?: boolean;
  notes: readonly ReactNode[];
  verify?: ReactNode;
}

export const MACOS_INSTALL_COMMAND =
  'curl -fsSL https://aerial.zylman.com/install.sh | bash';

export const WINDOWS_INSTALL_COMMAND =
  'irm https://aerial.zylman.com/install.ps1 | iex';

export const LINUX_INSTALL_COMMAND =
  'curl -fsSL https://aerial.zylman.com/install.sh | bash';

export const GCP_LAUNCH_COMMAND = './deploy/gcp/cloudshell/launch.sh';

export const CLOUD_SHELL_URL =
  'https://shell.cloud.google.com/cloudshell/editor?cloudshell_git_repo=https://github.com/azylman/aerial&cloudshell_tutorial=deploy/gcp/cloudshell/tutorial.md&cloudshell_print=deploy/gcp/cloudshell/welcome.txt';

export const COPY_ICON = (
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <rect x="9" y="9" width="13" height="13" rx="2" ry="2" />
    <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
  </svg>
);

export const CHECK_ICON = (
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <polyline points="20 6 9 17 4 12" />
  </svg>
);

export const ALERT_ICON = (
  <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0Z" />
    <line x1="12" y1="9" x2="12" y2="13" />
    <line x1="12" y1="17" x2="12.01" y2="17" />
  </svg>
);

const LIGHTBULB_ICON = (
  <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M15 14c.2-1 .7-1.7 1.5-2.5 1-.9 1.5-2.2 1.5-3.5A6 6 0 0 0 6 8c0 1 .2 2.2 1.5 3.5.7.7 1.3 1.5 1.5 2.5" />
    <path d="M9 18h6" />
    <path d="M10 22h4" />
  </svg>
);

export const CLI_QUICKSTART_PLATFORMS: readonly CliQuickstartPlatform[] = [
  {
    id: 'macos',
    label: 'macOS',
    pillLabel: 'macOS',
    pillTitle: 'macOS Desktop',
    badge: 'Desktop App',
    title: 'Install on macOS',
    summary:
      'Installs the Aerial desktop app so you can run a local cluster with one click.',
    requirements: 'macOS 13.5+ (Apple Silicon or Intel).',
    shell: 'bash',
    prompt: '$',
    shortLabel: MACOS_INSTALL_COMMAND,
    command: MACOS_INSTALL_COMMAND,
    automates: [
      'Downloads, verifies, and installs the Aerial desktop app.',
      'Launches the app, boots the local cluster, and opens the Setup Wizard automatically.',
    ],
    nextSteps: [
      'Complete the Setup Wizard in your browser.',
    ],
  },
  {
    id: 'windows',
    label: 'Windows',
    pillLabel: 'Windows',
    pillTitle: 'Windows Desktop',
    badge: 'Desktop App + WSL2',
    title: 'Install on Windows',
    summary:
      'Installs the Aerial desktop app backed by WSL2 for a local cluster with no manual VM setup.',
    requirements: 'Windows 10/11 x64 with WSL2 (ARM64 is not supported).',
    shell: 'powershell',
    prompt: 'PS>',
    shortLabel: WINDOWS_INSTALL_COMMAND,
    command: WINDOWS_INSTALL_COMMAND,
    automates: [
      'Verifies WSL2, downloads, and installs the Aerial desktop app.',
      'Launches the app, boots the local cluster, and opens the Setup Wizard automatically.',
    ],
    nextSteps: [
      'Complete the Setup Wizard in your browser.',
    ],
  },
  {
    id: 'linux',
    label: 'Linux',
    pillLabel: 'Linux',
    pillTitle: 'Linux CLI',
    badge: 'CLI',
    title: 'Install on Linux',
    summary:
      'Installs the headless Aerial CLI for running a local cluster on a Linux host.',
    requirements: 'Linux (x86_64 or arm64).',
    shell: 'bash',
    prompt: '$',
    shortLabel: LINUX_INSTALL_COMMAND,
    command: LINUX_INSTALL_COMMAND,
    automates: [
      <>
        Checks host prerequisites (and prints actionable errors if anything is missing), then downloads and installs
        the <code>aerial</code> CLI.
      </>,
    ],
    nextSteps: [
      <>
        Run <code>aerial up</code> and open the printed Setup Wizard URL (run <code>aerial service install</code> to
        auto-start on boot).
      </>,
    ],
  },
] as const;

const GCP_QUICKSTART_PLATFORM: QuickstartPlatform = {
  id: 'gcp',
  label: 'Google Cloud',
  badge: 'Zero Hardware',
  title: 'Deploy on Google Cloud (1-Click)',
  summary:
    'Opens Google Cloud Shell with a guided launch that provisions a private single-node VM—no local hardware required.',
  requirements: 'A Google Cloud project with billing enabled (~$103/mo on-demand).',
  shell: 'bash',
  prompt: '$',
  shortLabel: GCP_LAUNCH_COMMAND,
  command: GCP_LAUNCH_COMMAND,
  ctaUrl: CLOUD_SHELL_URL,
  ctaLabel: 'Open in Cloud Shell ↗',
  automates: [
    'Runs a guided launch in Cloud Shell that provisions a private single-node VM (zero public ports) with k3s, the Setup Wizard, and all supported AI engines ready.',
    'Includes one-command teardown when you want to remove the VM and cloud resources.',
  ],
  nextSteps: [
    <>
      Click <strong>Web Preview → Preview on port 8080</strong> in Cloud Shell (or open the printed Setup Wizard
      link) once the tunnel opens.
    </>,
  ],
};

export const QUICKSTART_PLATFORMS: readonly QuickstartPlatform[] = [
  ...CLI_QUICKSTART_PLATFORMS,
  GCP_QUICKSTART_PLATFORM,
] as const;

export const CLI_PLATFORM_BY_ID: Readonly<Record<CliQuickstartPlatformId, CliQuickstartPlatform>> = {
  macos: CLI_QUICKSTART_PLATFORMS[0]!,
  windows: CLI_QUICKSTART_PLATFORMS[1]!,
  linux: CLI_QUICKSTART_PLATFORMS[2]!,
};

const PLATFORM_BY_ID: Readonly<Record<QuickstartPlatformId, QuickstartPlatform>> = {
  ...CLI_PLATFORM_BY_ID,
  gcp: GCP_QUICKSTART_PLATFORM,
};

export function detectDefaultPlatform(
  userAgent = typeof navigator !== 'undefined' ? navigator.userAgent : '',
): CliQuickstartPlatformId {
  const ua = userAgent.toLowerCase();
  if (/\bwin(dows|32|64|nt)\b/.test(ua)) {
    return 'windows';
  }
  if (ua.includes('linux') && !ua.includes('android')) {
    return 'linux';
  }
  return 'macos';
}

export const QUICKSTART_STEPS: readonly SetupGuideStep[] = [
  {
    id: 1,
    title: 'Install & Launch the Setup Wizard',
    badge: 'Local or Cloud',
    summary:
      'Pick your platform below to install Aerial and open the browser-based Setup Wizard.',
    hasPlatformSelector: true,
    notes: [
      'The Setup Wizard walks you inline through naming your assistant, creating and connecting a Discord bot, creating your private config repository from the template with a scoped GitHub App, choosing and signing into an AI engine, and wiring up automatic deploys.',
      'You can switch between Google Antigravity, Claude Code, OpenAI Codex, and Muse Code in the Setup Wizard at any time.',
    ],
    verify: 'Finish the wizard, then mention your bot in Discord to confirm it replies.',
  },
];

export interface QuickstartStepsProps {
  selectedPlatform?: QuickstartPlatformId;
  onSelectPlatform?: (platform: QuickstartPlatformId) => void;
}

export function QuickstartSteps({ selectedPlatform, onSelectPlatform }: QuickstartStepsProps = {}) {
  const [internalPlatform, setInternalPlatform] = useState<QuickstartPlatformId>(() => detectDefaultPlatform());
  const activePlatformId = selectedPlatform ?? internalPlatform;
  const selectPlatform = onSelectPlatform ?? setInternalPlatform;
  const idPrefix = useId();
  const tabRefs = useRef<Partial<Record<QuickstartPlatformId, HTMLButtonElement | null>>>({});

  const activePlatform = PLATFORM_BY_ID[activePlatformId];

  const handleTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>, currentIndex: number) => {
    const count = QUICKSTART_PLATFORMS.length;
    let nextIndex: number | null = null;
    if (event.key === 'ArrowRight') {
      nextIndex = (currentIndex + 1) % count;
    } else if (event.key === 'ArrowLeft') {
      nextIndex = (currentIndex - 1 + count) % count;
    } else if (event.key === 'Home') {
      nextIndex = 0;
    } else if (event.key === 'End') {
      nextIndex = count - 1;
    }
    if (nextIndex === null) {
      return;
    }
    event.preventDefault();
    const nextPlatform = QUICKSTART_PLATFORMS[nextIndex]!;
    selectPlatform(nextPlatform.id);
    tabRefs.current[nextPlatform.id]?.focus();
  };

  return (
    <div className="flex flex-col gap-6" data-testid="quickstart-steps">
      <div>
        <div className="mb-2 text-[0.8125rem] font-bold uppercase tracking-[0.1em] text-accent">
          Local & Cloud Deployment
        </div>
        <h2 className="mb-3 text-[clamp(1.75rem,3.5vw,2.5rem)] font-extrabold leading-[1.2] text-ink">
          Setup Guide
        </h2>
        <p className="mb-8 max-w-[760px] text-[1.0625rem] leading-[1.6] text-ink-muted">
          Install Aerial on macOS, Windows, Linux, or Google Cloud to launch the browser-based Setup Wizard.
        </p>
      </div>

      {/* Setup Wizard Launch Guide */}
      <div className="flex flex-col gap-5">
        {QUICKSTART_STEPS.map((step) => (
          <Card
            key={step.id}
            variant="glass"
            size="md"
            className="gap-5 rounded-xl border-[0.5px] border-[var(--ae-glass-hairline)] bg-[var(--ae-glass-card)] p-5 backdrop-blur-md sm:p-8"
            data-testid={`step-card-${step.id}`}
          >
            <div className="flex flex-wrap items-center justify-between gap-4">
              <div className="flex flex-wrap items-center gap-3">
                <h3 className="text-xl font-extrabold text-ink">{step.title}</h3>
                <Badge
                  tone="accent"
                  size="sm"
                  className="rounded border-accent/30 bg-accent/15 px-2 py-[0.2rem] font-mono text-xs font-bold text-accent dark:bg-accent/15"
                >
                  {step.badge}
                </Badge>
              </div>
            </div>

            <p className="text-[0.9375rem] leading-[1.55] text-ink">{step.summary}</p>

            {step.hasPlatformSelector && (
              <div className="flex flex-col gap-[0.85rem]" data-testid="quickstart-deploy-options">
                <div
                  className="flex flex-wrap items-center gap-[0.4rem]"
                  role="tablist"
                  aria-label="Deployment platforms"
                  data-testid="quickstart-platform-tablist"
                >
                  {QUICKSTART_PLATFORMS.map((platform, idx) => {
                    const isActive = platform.id === activePlatform.id;
                    return (
                      <button
                        key={platform.id}
                        ref={(el) => {
                          tabRefs.current[platform.id] = el;
                        }}
                        type="button"
                        role="tab"
                        id={`${idPrefix}-tab-${platform.id}`}
                        aria-selected={isActive}
                        aria-controls={`${idPrefix}-panel-${platform.id}`}
                        tabIndex={isActive ? 0 : -1}
                        className={cn(
                          'cursor-pointer whitespace-nowrap rounded-lg border px-[0.9rem] py-[0.45rem] text-sm font-semibold transition-[background-color,border-color,color] duration-150 ease-out',
                          isActive
                            ? 'active border-accent bg-accent text-canvas'
                            : 'border-border bg-surface-elevated text-ink-muted hover:border-accent hover:text-ink',
                        )}
                        onClick={() => selectPlatform(platform.id)}
                        onKeyDown={(event) => handleTabKeyDown(event, idx)}
                        data-testid={`quickstart-tab-${platform.id}`}
                      >
                        {platform.label}
                      </button>
                    );
                  })}
                </div>

                <Card
                  variant="surface"
                  size="md"
                  role="tabpanel"
                  id={`${idPrefix}-panel-${activePlatform.id}`}
                  aria-labelledby={`${idPrefix}-tab-${activePlatform.id}`}
                  className={cn(
                    'gap-[0.85rem] rounded-[0.625rem] border bg-canvas p-5',
                    activePlatform.id === 'gcp' ? 'border-accent/45' : 'border-border',
                  )}
                  data-testid={`quickstart-panel-${activePlatform.id}`}
                >
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="flex flex-wrap items-center gap-[0.6rem]">
                      <h4 className="m-0 text-base font-bold text-ink">{activePlatform.title}</h4>
                      <Badge
                        tone="accent"
                        size="sm"
                        className="rounded border-accent/30 bg-accent/15 px-2 py-[0.2rem] font-mono text-xs font-bold text-accent dark:bg-accent/15"
                      >
                        {activePlatform.badge}
                      </Badge>
                    </div>
                    {activePlatform.id !== 'gcp' && (
                      <CopyButton
                        key={activePlatform.id}
                        value={activePlatform.command}
                        variant="secondary"
                        size="sm"
                        label="Copy Command"
                        copiedLabel="Copied to Clipboard!"
                        failedLabel="Copy failed, select manually"
                        aria-label={`Copy command for ${activePlatform.label}`}
                        data-testid={`copy-btn-${step.id}`}
                        className="h-auto rounded-md border-border bg-surface-elevated px-[0.85rem] py-2 text-[0.8125rem] font-semibold text-ink hover:border-accent hover:text-accent data-[copied=true]:border-ok data-[copied=true]:bg-ok data-[copied=true]:text-canvas data-[copied=true]:hover:text-canvas data-[failed=true]:border-danger data-[failed=true]:text-danger"
                      />
                    )}
                  </div>

                  <p className="m-0 text-sm leading-[1.55] text-ink-muted">{activePlatform.summary}</p>
                  <p className="m-0 rounded-lg border border-border bg-surface px-[0.85rem] py-[0.6rem] text-[0.8125rem] leading-[1.5] text-ink">
                    <strong>Requirements:</strong> {activePlatform.requirements}
                  </p>

                  {activePlatform.ctaUrl && activePlatform.ctaLabel && (
                    <div className="mt-auto pt-1">
                      <a
                        href={activePlatform.ctaUrl}
                        className="inline-flex items-center gap-[0.4rem] rounded-lg bg-accent px-6 py-3 font-bold text-canvas no-underline shadow-[0_4px_14px_rgba(0,0,0,0.15)] transition-[transform,opacity] duration-150 ease-out hover:-translate-y-px hover:text-canvas hover:no-underline hover:opacity-[0.92]"
                        target="_blank"
                        rel="noopener noreferrer"
                        data-testid="quickstart-gcp-cta"
                      >
                        {activePlatform.ctaLabel}
                      </a>
                    </div>
                  )}

                  {activePlatform.id !== 'gcp' && (
                    <div className="terminal-code-block overflow-hidden rounded-lg border border-border bg-canvas">
                      <div className="terminal-shell-bar flex items-center justify-between border-b border-border bg-[rgb(var(--ae-surface-elevated-rgb)/0.5)] px-[0.85rem] py-[0.4rem] font-mono text-xs text-ink-muted">
                        <span>{activePlatform.shell}</span>
                        <span>terminal</span>
                      </div>
                      <pre className="overflow-x-auto p-5 font-mono text-sm leading-[1.6] text-ink">
                        <code>{activePlatform.command}</code>
                      </pre>
                    </div>
                  )}

                  <div className="flex flex-col gap-[0.35rem] border-t border-border pt-4">
                    <span className="text-xs font-bold uppercase text-ink-muted">What It Automates:</span>
                    <ul className="list-none text-[0.8125rem] text-ink [&_a]:text-accent [&_a]:underline [&_a]:underline-offset-2 [&_a:hover]:opacity-85 [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
                      {activePlatform.automates.map((item, idx) => (
                        <li key={idx}>{item}</li>
                      ))}
                    </ul>
                  </div>

                  <div className="flex flex-col gap-[0.35rem] border-t border-border pt-4">
                    <span className="text-xs font-bold uppercase text-ink-muted">Next Steps:</span>
                    <ul className="list-none text-[0.8125rem] text-ink [&_a]:text-accent [&_a]:underline [&_a]:underline-offset-2 [&_a:hover]:opacity-85 [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
                      {activePlatform.nextSteps.map((item, idx) => (
                        <li key={idx}>{item}</li>
                      ))}
                    </ul>
                  </div>
                </Card>
              </div>
            )}

            <div className="flex flex-col gap-[0.35rem] border-t border-border pt-4">
              <span className="text-xs font-bold uppercase text-ink-muted">
                {step.hasPlatformSelector ? 'After the Setup Wizard Opens:' : 'Notes:'}
              </span>
              <ul className="list-none text-[0.8125rem] text-ink [&_a]:text-accent [&_a]:underline [&_a]:underline-offset-2 [&_a:hover]:opacity-85 [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
                {step.notes.map((note, idx) => (
                  <li key={idx}>{note}</li>
                ))}
              </ul>
            </div>

            {step.verify && (
              <div className="flex flex-col gap-[0.35rem] border-t border-border pt-4">
                <span className="text-xs font-bold uppercase text-ink-muted">Verify:</span>
                <ul className="list-none text-[0.8125rem] text-ink [&_a]:text-accent [&_a]:underline [&_a]:underline-offset-2 [&_a:hover]:opacity-85 [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
                  <li>{step.verify}</li>
                </ul>
              </div>
            )}
          </Card>
        ))}
      </div>

      {/* Scaling Callout */}
      <Card
        variant="glass"
        size="md"
        className="flex-row items-center gap-4 rounded-xl border-[0.5px] border-info bg-info/10 p-4 text-[0.9375rem] text-ink backdrop-blur-md sm:px-6 sm:py-5"
        data-testid="scaling-callout"
      >
        <div className="shrink-0 text-2xl" aria-hidden="true">
          {LIGHTBULB_ICON}
        </div>
        <div>
          <strong>Need a bare-host Linux server or multi-node cluster?</strong> See the{' '}
          <strong>Prerequisites &amp; Cluster Bootstrap</strong> guide in the Docs for direct Linux server installs,
          high-availability PostgreSQL, and dedicated GPU nodes.
        </div>
      </Card>
    </div>
  );
}
