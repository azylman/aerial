import { useState, type ReactNode } from 'react';
import { Badge, Banner, Button, Card, CodeBlock, CopyButton, Icon, InlineCode, Tabs } from '@aerial/ui';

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

export const COPY_ICON = <Icon name="copy" size={14} />;

export const CHECK_ICON = <Icon name="check" size={14} strokeWidth={2.5} />;

export const ALERT_ICON = <Icon name="alert" size={14} />;

const LIGHTBULB_ICON = <Icon name="lightbulb" size={20} />;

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
        the <InlineCode>aerial</InlineCode> CLI.
      </>,
    ],
    nextSteps: [
      <>
        Run <InlineCode>aerial up</InlineCode> and open the printed Setup Wizard URL (run <InlineCode>aerial service install</InlineCode> to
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
  ctaLabel: 'Open in Cloud Shell',
  automates: [
    'Runs a guided launch in Cloud Shell that provisions a private single-node VM (zero public ports) with k3s, the Setup Wizard, and all supported AI engines ready.',
    'Includes one-command teardown when you want to remove the VM and cloud resources.',
  ],
  nextSteps: [
    <>
      Click{' '}
      <strong className="inline-flex items-center gap-1 align-middle">
        <span>Web Preview</span>
        <Icon name="arrow-right" size={13} />
        <span>Preview on port 8080</span>
      </strong>{' '}
      in Cloud Shell (or open the printed Setup Wizard link) once the tunnel opens.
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
  const activePlatform = PLATFORM_BY_ID[activePlatformId];

  return (
    <div className="flex flex-col gap-6" data-testid="quickstart-steps">
      <div>
        <div className="mb-2 text-sm font-bold uppercase tracking-widest text-accent">
          Local & Cloud Deployment
        </div>
        <h2 className="mb-3 text-2xl sm:text-4xl font-extrabold leading-tight text-ink">
          Setup Guide
        </h2>
        <p className="mb-8 max-w-[760px] text-base leading-relaxed text-ink-muted">
          Install Aerial on macOS, Windows, Linux, or Google Cloud to launch the browser-based Setup Wizard.
        </p>
      </div>

      {/* Setup Wizard Launch Guide */}
      <div className="flex flex-col gap-5">
        {QUICKSTART_STEPS.map((step) => (
          <Card
            key={step.id}
            data-testid={`step-card-${step.id}`}
          >
            <div className="flex flex-wrap items-center justify-between gap-4">
              <div className="flex flex-wrap items-center gap-3">
                <h3 className="text-xl font-extrabold text-ink">{step.title}</h3>
                <Badge tone="accent" size="sm">
                  {step.badge}
                </Badge>
              </div>
            </div>

            <p className="text-base leading-normal text-ink">{step.summary}</p>

            {step.hasPlatformSelector && (
              <Tabs.Root
                value={activePlatform.id}
                onValueChange={(value) => selectPlatform(value as QuickstartPlatformId)}
                className="gap-3.5"
                data-testid="quickstart-deploy-options"
              >
                <Tabs.List
                  activateOnFocus
                  loopFocus
                  aria-label="Deployment platforms"
                  data-testid="quickstart-platform-tablist"
                  className="max-w-full overflow-x-auto"
                >
                  {QUICKSTART_PLATFORMS.map((platform) => (
                    <Tabs.Tab
                      key={platform.id}
                      value={platform.id}
                      data-testid={`quickstart-tab-${platform.id}`}
                    >
                      {platform.label}
                    </Tabs.Tab>
                  ))}
                  <Tabs.Indicator />
                </Tabs.List>

                {QUICKSTART_PLATFORMS.map((platform) => (
                  <Tabs.Panel
                    key={platform.id}
                    value={platform.id}
                    data-testid={`quickstart-panel-${platform.id}`}
                  >
                    <Card
                      variant="recessed"
                      tone={platform.id === 'gcp' ? 'accent' : 'default'}
                      className="gap-3.5"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-3">
                        <div className="flex flex-wrap items-center gap-2.5">
                          <h4 className="m-0 text-base font-bold text-ink">{platform.title}</h4>
                          <Badge tone="accent" size="sm">
                            {platform.badge}
                          </Badge>
                        </div>
                        {platform.id !== 'gcp' && (
                          <CopyButton
                            key={platform.id}
                            value={platform.command}
                            label="Copy Command"
                            copiedLabel="Copied to Clipboard!"
                            failedLabel="Copy failed, select manually"
                            aria-label={`Copy command for ${platform.label}`}
                            data-testid={`copy-btn-${step.id}`}
                          />
                        )}
                      </div>

                      <p className="m-0 text-sm leading-normal text-ink-muted">{platform.summary}</p>
                      <Banner tone="info" icon={null} role="note">
                        <strong>Requirements:</strong> {platform.requirements}
                      </Banner>

                      {platform.ctaUrl && platform.ctaLabel && (
                        <div className="mt-auto pt-1">
                          <Button
                            nativeButton={false}
                            role="link"
                            variant="primary"
                            size="md"
                            render={
                              <a
                                href={platform.ctaUrl}
                                target="_blank"
                                rel="noopener noreferrer"
                                data-testid="quickstart-gcp-cta"
                              />
                            }
                          >
                            <span>{platform.ctaLabel}</span>
                            <Icon name="arrow-up-right" size={15} />
                          </Button>
                        </div>
                      )}

                      {platform.id !== 'gcp' && (
                        <CodeBlock
                          code={platform.command}
                          language={platform.shell}
                          label="terminal"
                          copyable={false}
                          className="terminal-code-block"
                        />
                      )}

                      <div className="flex flex-col gap-1.5 border-t border-border pt-4">
                        <span className="text-xs font-bold uppercase text-ink-muted">What It Automates:</span>
                        <ul className="list-none text-sm text-ink [&_a]:text-accent [&_a]:underline [&_a]:underline-offset-2 [&_a:hover]:opacity-85 [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
                          {platform.automates.map((item, idx) => (
                            <li key={idx}>{item}</li>
                          ))}
                        </ul>
                      </div>

                      <div className="flex flex-col gap-1.5 border-t border-border pt-4">
                        <span className="text-xs font-bold uppercase text-ink-muted">Next Steps:</span>
                        <ul className="list-none text-sm text-ink [&_a]:text-accent [&_a]:underline [&_a]:underline-offset-2 [&_a:hover]:opacity-85 [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
                          {platform.nextSteps.map((item, idx) => (
                            <li key={idx}>{item}</li>
                          ))}
                        </ul>
                      </div>
                    </Card>
                  </Tabs.Panel>
                ))}
              </Tabs.Root>
            )}

            <div className="flex flex-col gap-1.5 border-t border-border pt-4">
              <span className="text-xs font-bold uppercase text-ink-muted">
                {step.hasPlatformSelector ? 'After the Setup Wizard Opens:' : 'Notes:'}
              </span>
              <ul className="list-none text-sm text-ink [&_a]:text-accent [&_a]:underline [&_a]:underline-offset-2 [&_a:hover]:opacity-85 [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
                {step.notes.map((note, idx) => (
                  <li key={idx}>{note}</li>
                ))}
              </ul>
            </div>

            {step.verify && (
              <div className="flex flex-col gap-1.5 border-t border-border pt-4">
                <span className="text-xs font-bold uppercase text-ink-muted">Verify:</span>
                <ul className="list-none text-sm text-ink [&_a]:text-accent [&_a]:underline [&_a]:underline-offset-2 [&_a:hover]:opacity-85 [&_li]:before:font-bold [&_li]:before:text-accent [&_li]:before:content-['•_']">
                  <li>{step.verify}</li>
                </ul>
              </div>
            )}
          </Card>
        ))}
      </div>

      {/* Scaling Callout */}
      <Banner
        tone="info"
        icon={LIGHTBULB_ICON}
        className="items-center"
        data-testid="scaling-callout"
      >
        <div>
          <strong>Need a bare-host Linux server or multi-node cluster?</strong> See the{' '}
          <strong>Prerequisites &amp; Cluster Bootstrap</strong> guide in the Docs for direct Linux server installs,
          high-availability PostgreSQL, and dedicated GPU nodes.
        </div>
      </Banner>
    </div>
  );
}
