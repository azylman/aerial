import { useId, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';
import { useCopyToClipboard } from '../useCopyToClipboard';

export type QuickstartPlatformId = 'macos' | 'windows' | 'linux-desktop' | 'linux-server' | 'gcp';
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
  checklist?: readonly ReactNode[];
  hasPlatformSelector?: boolean;
  notes: readonly ReactNode[];
  verify?: ReactNode;
}

export const MACOS_INSTALL_COMMAND =
  'curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/install-macos.sh | bash';

export const WINDOWS_INSTALL_COMMAND =
  'irm https://raw.githubusercontent.com/azylman/aerial/main/scripts/install-windows.ps1 | iex';

export const LINUX_DESKTOP_INSTALL_COMMAND =
  'curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/install-linux.sh | bash';

export const QUICKSTART_COMMAND =
  'curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/quickstart.sh | bash';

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
    pillTitle: 'macOS Desktop (Aerial.app + Lima)',
    badge: 'Aerial.app + Lima',
    title: 'Install on macOS',
    summary:
      'Installs the native Aerial desktop app with a bundled Lima VM so you can run a local k3s cluster with one click.',
    requirements: 'macOS 13.5 or newer on Apple Silicon (arm64) or Intel (x86_64). Rosetta installs automatically on Apple Silicon if missing.',
    shell: 'bash',
    prompt: '$',
    shortLabel: './scripts/install-macos.sh',
    command: MACOS_INSTALL_COMMAND,
    automates: [
      <>
        Inspect{' '}
        <a
          href="https://github.com/azylman/aerial/blob/main/scripts/install-macos.sh"
          target="_blank"
          rel="noopener noreferrer"
        >
          scripts/install-macos.sh
        </a>{' '}
        before running: resolves the latest desktop release, downloads <code>Aerial-macos-&lt;arch&gt;.tar.gz</code>,
        and verifies <code>SHA256SUMS</code>.
      </>,
      <>
        Installs <code>Aerial.app</code> (with bundled <code>limactl</code>) to <code>/Applications</code>, applies
        ad-hoc code signing, and launches the app.
      </>,
    ],
    nextSteps: [
      <>
        Click <strong>Start</strong> in <code>Aerial.app</code> to boot the local k3s cluster.
      </>,
      <>
        Open the Setup Wizard at <code>http://127.0.0.1:30090/setup</code> (and the Operator Console at{' '}
        <code>http://127.0.0.1:30080/console/</code> once running).
      </>,
    ],
  },
  {
    id: 'windows',
    label: 'Windows',
    pillLabel: 'Windows',
    pillTitle: 'Windows Desktop (Aerial.exe + WSL2)',
    badge: 'Aerial.exe + WSL2',
    title: 'Install on Windows',
    summary:
      'Installs the native Aerial desktop app backed by Store WSL2 for local k3s execution with zero manual VM setup.',
    requirements:
      'Windows 10 (Build 19041+) or Windows 11 on x64 (amd64) with Store WSL2 (run wsl --install --no-distribution or wsl --update if needed). Windows ARM64 is not supported; Windows 10 below Build 22000 also requires the Microsoft Edge WebView2 Runtime.',
    shell: 'powershell',
    prompt: 'PS>',
    shortLabel: 'install-windows.ps1',
    command: WINDOWS_INSTALL_COMMAND,
    automates: [
      <>
        Inspect{' '}
        <a
          href="https://github.com/azylman/aerial/blob/main/scripts/install-windows.ps1"
          target="_blank"
          rel="noopener noreferrer"
        >
          scripts/install-windows.ps1
        </a>{' '}
        before running: verifies Windows version, x64 architecture, and Store WSL2, then downloads{' '}
        <code>Aerial-windows-amd64.zip</code> and verifies <code>SHA256SUMS</code>.
      </>,
      <>
        Installs <code>Aerial.exe</code> to <code>%LOCALAPPDATA%\Programs\Aerial</code>, creates a Start Menu shortcut,
        and launches the app.
      </>,
    ],
    nextSteps: [
      <>
        Click <strong>Start</strong> in Aerial to boot the local k3s cluster inside WSL2.
      </>,
      <>
        Open the Setup Wizard at <code>http://127.0.0.1:30090/setup</code> (and the Operator Console at{' '}
        <code>http://127.0.0.1:30080/console/</code> once running).
      </>,
    ],
  },
  {
    id: 'linux-desktop',
    label: 'Linux Desktop',
    pillLabel: 'Linux',
    pillTitle: 'Linux Desktop (CLI + Lima VM)',
    badge: 'CLI + Lima VM',
    title: 'Install on Linux Desktop',
    summary:
      'Installs the headless Aerial CLI with a bundled Lima VM for isolated local k3s runs on a KVM-capable Linux workstation.',
    requirements:
      'Linux (x86_64 or arm64) with read/write /dev/kvm (add your user to the kvm group; non-KVM VPS instances are unsupported), QEMU (qemu-system-x86_64 or qemu-system-aarch64 plus AAVMF_CODE.fd / QEMU_EFI.fd on arm64), qemu-img, and ssh.',
    shell: 'bash',
    prompt: '$',
    shortLabel: './scripts/install-linux.sh',
    command: LINUX_DESKTOP_INSTALL_COMMAND,
    automates: [
      <>
        Inspect{' '}
        <a
          href="https://github.com/azylman/aerial/blob/main/scripts/install-linux.sh"
          target="_blank"
          rel="noopener noreferrer"
        >
          scripts/install-linux.sh
        </a>{' '}
        before running: verifies KVM, QEMU, and SSH prerequisites, downloads <code>Aerial-linux-&lt;arch&gt;.tar.gz</code>,
        and verifies <code>SHA256SUMS</code>.
      </>,
      <>
        Installs the CLI and bundled Lima to <code>~/.local/share/aerial-cli</code> and symlinks{' '}
        <code>~/.local/bin/aerial</code> (ensure <code>~/.local/bin</code> is in your <code>PATH</code>).
      </>,
    ],
    nextSteps: [
      <>
        Run <code>aerial up</code> to boot the local k3s cluster (and <code>aerial service install</code> to enable
        auto-start on boot).
      </>,
      <>
        Open the Setup Wizard at <code>http://127.0.0.1:30090/setup</code>.
      </>,
    ],
  },
  {
    id: 'linux-server',
    label: 'Linux Server',
    pillLabel: 'Server',
    pillTitle: 'Linux Server (native k3s host)',
    badge: 'Native k3s',
    title: 'Self-Host on a Linux Server',
    summary:
      'Bootstraps native single-node k3s and Flux directly on a dedicated Linux mini-PC, homelab server, or VPS.',
    requirements:
      'Linux (x86_64 or arm64) with curl, bash, and sudo. Recommended: 4 vCPUs, 12 GiB RAM, and 40 GB disk (preflight warns below 4 GiB RAM or 15 GiB free disk). Pre-installed k3s must be version 1.35 or newer.',
    shell: 'bash',
    prompt: '$',
    shortLabel: './scripts/quickstart.sh',
    command: QUICKSTART_COMMAND,
    automates: [
      <>
        Inspect{' '}
        <a
          href="https://github.com/azylman/aerial/blob/main/scripts/quickstart.sh"
          target="_blank"
          rel="noopener noreferrer"
        >
          scripts/quickstart.sh
        </a>{' '}
        before running: applies AppArmor/inotify sysctls and containerd/kubelet drop-ins, installs single-node k3s
        (&gt;= 1.35, Traefik disabled so NGINX Gateway Fabric owns ingress) and the Flux CLI if missing, runs{' '}
        <code>flux install</code>, and applies <code>k8s/bootstrap/</code>.
      </>,
    ],
    nextSteps: [
      <>
        Open the printed LAN URL (<code>http://&lt;lan-ip&gt;:30090/</code> or <code>http://localhost:30090/</code>).
      </>,
      <>
        On firewalled servers or cloud VMs, forward locally with{' '}
        <code>ssh -L 30090:127.0.0.1:30090 &lt;user&gt;@&lt;host&gt;</code> or{' '}
        <code>kubectl port-forward -n default svc/setup-wizard 8090:8090</code> and open{' '}
        <code>http://localhost:8090/</code>.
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
    'Provisions a zero-trust single-node k3s VM from Cloud Shell using the public pre-baked golden image—no local hardware or manual Packer builds.',
  requirements:
    'A Google Cloud project with billing enabled (provisions an e2-standard-2 VM at ~$58/mo on-demand or ~$40/mo with a 1-year CUD).',
  shell: 'bash',
  prompt: '$',
  shortLabel: GCP_LAUNCH_COMMAND,
  command: GCP_LAUNCH_COMMAND,
  ctaUrl: CLOUD_SHELL_URL,
  ctaLabel: 'Open in Cloud Shell ↗',
  automates: [
    <>
      Opens Cloud Shell with the repo cloned and guided walkthrough ready. Running{' '}
      <code>./deploy/gcp/cloudshell/launch.sh</code> is a zero-prompt <code>gcloud</code> quick-launch that boots the
      public golden image (<code>aerial-public/aerial-k3s-ubuntu-2604-amd64</code> with k3s, Setup Wizard, and all 4
      CLI harnesses pre-loaded).
    </>,
    'Provisions a custom VPC, IAP-only firewall, least-privilege service account, and Shielded VM with zero public ingress ports. Tear down anytime with ./deploy/gcp/cloudshell/teardown.sh, or use deploy/gcp/terraform/ for optional Terraform/OpenTofu IaC.',
  ],
  nextSteps: [
    <>
      Click <strong>Web Preview → Preview on port 8080</strong> in Cloud Shell (or open the printed{' '}
      <code>https://8080-.../setup</code> link) once the IAP tunnel opens.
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
  'linux-desktop': CLI_QUICKSTART_PLATFORMS[2]!,
  'linux-server': CLI_QUICKSTART_PLATFORMS[3]!,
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
    return 'linux-desktop';
  }
  return 'macos';
}

export const QUICKSTART_STEPS: readonly SetupGuideStep[] = [
  {
    id: 1,
    title: 'Create Your Private Config Repository',
    badge: 'Config Repo',
    summary:
      'Create a private configuration repository from the starter template. The Setup Wizard will create a least-privilege GitHub App and open a pull request to wire it up.',
    checklist: [
      <>
        Open{' '}
        <a href="https://github.com/azylman/aerial-config-example" target="_blank" rel="noopener noreferrer">
          azylman/aerial-config-example
        </a>{' '}
        and click <strong>Use this template → Create a new repository</strong>.
      </>,
      <>
        Name it <code>aerial-config</code> (or any name you prefer) and set visibility to <strong>Private</strong>.
      </>,
      'Copy the repository URL to paste into the Setup Wizard after bootstrapping.',
    ],
    notes: [
      'Aerial separates the generic open-source engine from your private configuration, persona rules, and cluster overrides.',
      'During setup, the Setup Wizard uses the GitHub App manifest flow to create a scoped GitHub App in your browser—no long-lived Personal Access Tokens required.',
    ],
  },
  {
    id: 2,
    title: 'Create & Invite a Discord Bot',
    badge: 'Discord Bot',
    summary:
      'Register a Discord application, enable message content access, and invite the bot to the server where you want to talk to Aerial.',
    checklist: [
      <>
        Open the{' '}
        <a href="https://discord.com/developers/applications" target="_blank" rel="noopener noreferrer">
          Discord Developer Portal
        </a>
        , create a <strong>New Application</strong>, and open the <strong>Bot</strong> tab.
      </>,
      <>
        Click <strong>Reset Token</strong> and copy the bot token to paste into the Setup Wizard.
      </>,
      <>
        Under <strong>Privileged Gateway Intents</strong>, enable <strong>Message Content Intent</strong> (and{' '}
        <strong>Server Members Intent</strong> if you use role policies).
      </>,
      <>
        Open <strong>OAuth2 → URL Generator</strong>, select the <code>bot</code> scope, and grant{' '}
        <strong>Send Messages</strong>, <strong>Read Message History</strong>, <strong>Create Public Threads</strong>,{' '}
        <strong>Send Messages in Threads</strong>, <strong>Manage Threads</strong>, <strong>Attach Files</strong>, and{' '}
        <strong>Add Reactions</strong>.
      </>,
      'Open the generated invite URL to add the bot to your server.',
      <>
        Enable <strong>Developer Mode</strong> in Discord and copy your Discord User ID to add to{' '}
        <code>admin_users</code> in <code>config.yaml</code> in your private config repo.
      </>,
    ],
    notes: [
      <>
        Add your Discord User ID to <code>admin_users</code> in your private configuration repository to unlock
        privileged engineering and cluster commands.
      </>,
    ],
  },
  {
    id: 3,
    title: 'Deploy & Launch the Setup Wizard',
    badge: 'Desktop, Server, or Cloud',
    summary:
      'Pick your platform below to install Aerial on macOS, Windows, Linux Desktop, a dedicated Linux Server, or Google Cloud and reach the Setup Wizard.',
    hasPlatformSelector: true,
    notes: [
      'In the Setup Wizard, create your least-privilege GitHub App via the manifest flow, install it on your private config repo, verify your Discord bot token, choose your LLM engine, and bootstrap Flux CD.',
      'Merge the generated bootstrap config PR in your config repository; in-cluster Infisical and External Secrets Operator initialize automatically, sync credentials, and delete the temporary bootstrap secret.',
      <>
        The default engine runs <code>aerial-eri-restate</code> with the Google Antigravity OCI{' '}
        <code>ImageVolume</code> (<code>aerial-harness-agy</code>); switch to <code>claude</code>, <code>codex</code>,
        or <code>muse</code> in the Setup Wizard or by patching the <code>harness</code> volume in{' '}
        <code>aerial-config/k8s/cluster-overrides.yaml</code> and updating <code>engine</code> in{' '}
        <code>config.yaml</code>.
      </>,
    ],
    verify: 'Mention your bot in Discord to confirm it replies.',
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
        <div className="section-eyebrow">Desktop, Homelab & Cloud Deployment</div>
        <h2 className="section-title">Full Setup Guide</h2>
        <p className="section-subtitle">
          Complete the two one-time credential steps below, then install on macOS, Windows, Linux, or Google Cloud.
        </p>
      </div>

      {/* Sequential Full Setup Guide */}
      <div className="terminal-steps-list">
        {QUICKSTART_STEPS.map((step) => {
          const isCopiedPlatform = isCopied(activePlatform.id);
          const isFailedPlatform = isFailed(activePlatform.id);

          return (
            <div key={step.id} className="terminal-step-card" data-testid={`step-card-${step.id}`}>
              <div className="terminal-card-header">
                <div className="terminal-title-group">
                  <span className="step-circle-badge">Step {step.id}</span>
                  <h3 className="terminal-step-title">{step.title}</h3>
                  <span className="badge badge-accent">{step.badge}</span>
                </div>
              </div>

              <p className="terminal-summary">{step.summary}</p>

              {step.checklist && (
                <ol className="setup-checklist" data-testid={`step-checklist-${step.id}`}>
                  {step.checklist.map((item, idx) => (
                    <li key={idx}>{item}</li>
                  ))}
                </ol>
              )}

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

                    <div className="terminal-code-block">
                      <div className="terminal-shell-bar">
                        <span className="shell-lang">{activePlatform.shell}</span>
                        <span className="shell-tag">{activePlatform.id === 'gcp' ? 'cloud shell' : 'terminal'}</span>
                      </div>
                      <pre>
                        <code>{activePlatform.command}</code>
                      </pre>
                    </div>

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
          <strong>Ready to scale to a multi-node cluster?</strong> Layer declarative patches in{' '}
          <code>aerial-config/k8s/cluster-overrides.yaml</code> to enable high-availability PostgreSQL clusters and
          pin GPU inference sidecars to compute nodes without altering base manifests.
        </div>
      </div>
    </div>
  );
}
