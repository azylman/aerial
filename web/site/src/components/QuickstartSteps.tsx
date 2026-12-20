import { useId, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';
import { useCopyToClipboard } from '../useCopyToClipboard';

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
  const { copy, isCopied, isFailed } = useCopyToClipboard<QuickstartPlatformId>();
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
    <div className="quickstart-container" data-testid="quickstart-steps">
      <div className="quickstart-header">
        <div className="section-eyebrow">Local & Cloud Deployment</div>
        <h2 className="section-title">Setup Guide</h2>
        <p className="section-subtitle">
          Install Aerial on macOS, Windows, Linux, or Google Cloud to launch the browser-based Setup Wizard.
        </p>
      </div>

      {/* Setup Wizard Launch Guide */}
      <div className="terminal-steps-list">
        {QUICKSTART_STEPS.map((step) => {
          const isCopiedPlatform = isCopied(activePlatform.id);
          const isFailedPlatform = isFailed(activePlatform.id);

          return (
            <div key={step.id} className="terminal-step-card" data-testid={`step-card-${step.id}`}>
              <div className="terminal-card-header">
                <div className="terminal-title-group">
                  <h3 className="terminal-step-title">{step.title}</h3>
                  <span className="badge badge-accent">{step.badge}</span>
                </div>
              </div>

              <p className="terminal-summary">{step.summary}</p>

              {step.hasPlatformSelector && (
                <div className="quickstart-platform-selector" data-testid="quickstart-deploy-options">
                  <div
                    className="quickstart-platform-tabs"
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
                          className={`quickstart-platform-tab ${isActive ? 'active' : ''}`}
                          onClick={() => selectPlatform(platform.id)}
                          onKeyDown={(event) => handleTabKeyDown(event, idx)}
                          data-testid={`quickstart-tab-${platform.id}`}
                        >
                          {platform.label}
                        </button>
                      );
                    })}
                  </div>

                  <div
                    role="tabpanel"
                    id={`${idPrefix}-panel-${activePlatform.id}`}
                    aria-labelledby={`${idPrefix}-tab-${activePlatform.id}`}
                    className={`deploy-option-card ${activePlatform.id === 'gcp' ? 'deploy-option-gcp' : ''}`}
                    data-testid={`quickstart-panel-${activePlatform.id}`}
                  >
                    <div className="deploy-option-header">
                      <div className="deploy-option-title-group">
                        <h4 className="deploy-option-title">{activePlatform.title}</h4>
                        <span className="badge badge-accent">{activePlatform.badge}</span>
                      </div>
                      {activePlatform.id !== 'gcp' && (
                        <button
                          type="button"
                          className={`copy-code-btn ${isCopiedPlatform ? 'copied' : ''} ${isFailedPlatform ? 'failed' : ''}`}
                          onClick={() => copy(activePlatform.command, activePlatform.id)}
                          aria-label={`Copy command for ${activePlatform.label}`}
                          data-testid={`copy-btn-${step.id}`}
                        >
                          <span className="copy-btn-icon" aria-hidden="true">
                            {isCopiedPlatform ? CHECK_ICON : isFailedPlatform ? ALERT_ICON : COPY_ICON}
                          </span>
                          <span>
                            {isCopiedPlatform
                              ? 'Copied to Clipboard!'
                              : isFailedPlatform
                                ? 'Copy failed, select manually'
                                : 'Copy Command'}
                          </span>
                        </button>
                      )}
                    </div>

                    <p className="deploy-option-desc">{activePlatform.summary}</p>
                    <p className="deploy-option-reqs">
                      <strong>Requirements:</strong> {activePlatform.requirements}
                    </p>

                    {activePlatform.ctaUrl && activePlatform.ctaLabel && (
                      <div className="deploy-option-actions">
                        <a
                          href={activePlatform.ctaUrl}
                          className="btn-primary deploy-option-cta"
                          target="_blank"
                          rel="noopener noreferrer"
                          data-testid="quickstart-gcp-cta"
                        >
                          {activePlatform.ctaLabel}
                        </a>
                      </div>
                    )}

                    {activePlatform.id !== 'gcp' && (
                      <div className="terminal-code-block">
                        <div className="terminal-shell-bar">
                          <span className="shell-lang">{activePlatform.shell}</span>
                          <span className="shell-tag">terminal</span>
                        </div>
                        <pre>
                          <code>{activePlatform.command}</code>
                        </pre>
                      </div>
                    )}

                    <div className="terminal-notes">
                      <span className="notes-label">What It Automates:</span>
                      <ul className="notes-list">
                        {activePlatform.automates.map((item, idx) => (
                          <li key={idx}>{item}</li>
                        ))}
                      </ul>
                    </div>

                    <div className="terminal-notes">
                      <span className="notes-label">Next Steps:</span>
                      <ul className="notes-list">
                        {activePlatform.nextSteps.map((item, idx) => (
                          <li key={idx}>{item}</li>
                        ))}
                      </ul>
                    </div>
                  </div>
                </div>
              )}

              <div className="terminal-notes">
                <span className="notes-label">
                  {step.hasPlatformSelector ? 'After the Setup Wizard Opens:' : 'Notes:'}
                </span>
                <ul className="notes-list">
                  {step.notes.map((note, idx) => (
                    <li key={idx}>{note}</li>
                  ))}
                </ul>
              </div>

              {step.verify && (
                <div className="terminal-notes">
                  <span className="notes-label">Verify:</span>
                  <ul className="notes-list">
                    <li>{step.verify}</li>
                  </ul>
                </div>
              )}
            </div>
          );
        })}
      </div>

      {/* Scaling Callout */}
      <div className="scaling-callout" data-testid="scaling-callout">
        <div className="callout-icon" aria-hidden="true">
          {LIGHTBULB_ICON}
        </div>
        <div className="callout-text">
          <strong>Need a bare-host Linux server or multi-node cluster?</strong> See the{' '}
          <strong>Prerequisites &amp; Cluster Bootstrap</strong> guide in the Docs for direct Linux server installs,
          high-availability PostgreSQL, and dedicated GPU nodes.
        </div>
      </div>
    </div>
  );
}
