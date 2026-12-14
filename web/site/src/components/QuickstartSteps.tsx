import type { ReactNode } from 'react';
import { useCopyToClipboard } from '../useCopyToClipboard';

export interface SetupGuideStep {
  id: number;
  title: string;
  badge: string;
  summary: string;
  checklist?: readonly ReactNode[];
  command?: string;
  notes: readonly ReactNode[];
  verify?: ReactNode;
}

export const QUICKSTART_COMMAND =
  'curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/quickstart.sh | bash';

export const CLOUD_SHELL_URL =
  'https://shell.cloud.google.com/cloudshell/editor?cloudshell_git_repo=https://github.com/azylman/aerial&cloudshell_tutorial=deploy/gcp/cloudshell/tutorial.md&cloudshell_print=deploy/gcp/cloudshell/welcome.txt';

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
    badge: 'Cloud or Linux',
    summary:
      'Choose a zero-hardware 1-Click deployment on Google Cloud or run the single bootstrap script on your own Linux host to reach the First-Boot Setup Wizard.',
    command: QUICKSTART_COMMAND,
    notes: [
      <>
        Inspect{' '}
        <a
          href="https://github.com/azylman/aerial/blob/main/scripts/quickstart.sh"
          target="_blank"
          rel="noopener noreferrer"
        >
          scripts/quickstart.sh
        </a>{' '}
        before running: installs single-node k3s (with Traefik disabled so NGINX Gateway Fabric handles ingress) and
        the Flux CLI if missing, runs <code>flux install</code>, and applies <code>k8s/bootstrap/</code>.
      </>,
      <>
        Open the printed tokenized URL (<code>http://&lt;lan-ip&gt;:30090/?token=...</code>, or the{' '}
        <code>kubectl port-forward</code> fallback on firewalled cloud VMs) for the Setup
        Wizard to create your least-privilege GitHub App, install it on your config repo, verify your Discord bot
        token, configure your LLM engine, and bootstrap Flux CD in the browser.
      </>,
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

export function QuickstartSteps() {
  const { copy, isCopied, isFailed } = useCopyToClipboard<number>();

  return (
    <div className="quickstart-container" data-testid="quickstart-steps">
      <div className="quickstart-header">
        <div className="section-eyebrow">Cloud & Homelab Deployment</div>
        <h2 className="section-title">Full Setup Guide</h2>
        <p className="section-subtitle">
          Complete the two one-time credential steps below, then deploy on Google Cloud in 1-Click or self-host on a single Linux host.
        </p>
      </div>

      {/* Sequential Full Setup Guide */}
      <div className="terminal-steps-list">
        {QUICKSTART_STEPS.map((step) => {
          const isCopiedStep = isCopied(step.id);
          const isFailedStep = isFailed(step.id);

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

              {step.command && (
                <div className="deploy-options-grid" data-testid="quickstart-deploy-options">
                  <div className="deploy-option-card deploy-option-gcp" data-testid="quickstart-gcp-card">
                    <div className="deploy-option-header">
                      <h4 className="deploy-option-title">Deploy on Google Cloud (1-Click)</h4>
                      <span className="badge badge-accent">Zero Hardware</span>
                    </div>
                    <p className="deploy-option-desc">
                      Requires only a GCP project with billing enabled—no local hardware or manual Packer builds.
                      Opens Cloud Shell with the repo cloned and guided walkthrough ready—run{' '}
                      <code>./deploy/gcp/cloudshell/launch.sh</code> to boot the public pre-baked
                      golden image (<code>aerial-public/aerial-k3s-ubuntu-2604-amd64</code> with k3s, Setup Wizard, and
                      all 4 CLI harnesses pre-loaded), secure SSH via IAP with zero public ingress ports, and open the
                      Setup Wizard over Web Preview in ~5–6 minutes (~$43/mo on-demand or ~$30.50/mo 1-year CUD).
                    </p>
                    <div className="deploy-option-actions">
                      <a
                        href={CLOUD_SHELL_URL}
                        className="btn-primary deploy-option-cta"
                        target="_blank"
                        rel="noopener noreferrer"
                        data-testid="quickstart-gcp-cta"
                      >
                        Open in Cloud Shell ↗
                      </a>
                    </div>
                  </div>

                  <div className="deploy-option-card" data-testid="quickstart-linux-card">
                    <div className="deploy-option-header">
                      <h4 className="deploy-option-title">Self-Host on Linux</h4>
                      <button
                        type="button"
                        className={`copy-code-btn ${isCopiedStep ? 'copied' : ''} ${isFailedStep ? 'failed' : ''}`}
                        onClick={() => copy(step.command!, step.id)}
                        aria-label={`Copy command for Step ${step.id}`}
                        data-testid={`copy-btn-${step.id}`}
                      >
                        <span aria-hidden="true">{isCopiedStep ? '✓' : isFailedStep ? '⚠️' : '📋'}</span>
                        <span>
                          {isCopiedStep
                            ? 'Copied to Clipboard!'
                            : isFailedStep
                              ? 'Copy failed, select manually'
                              : 'Copy Command'}
                        </span>
                      </button>
                    </div>
                    <p className="deploy-option-desc">
                      Run the single bootstrap command on a fresh Linux host (minimum 4 vCPUs, 12 GiB RAM, 40 GB disk)
                      to install k3s and Flux and launch the Setup Wizard.
                    </p>
                    <div className="terminal-code-block">
                      <div className="terminal-shell-bar">
                        <span className="shell-lang">bash</span>
                        <span className="shell-tag">terminal</span>
                      </div>
                      <pre>
                        <code>{step.command}</code>
                      </pre>
                    </div>
                  </div>
                </div>
              )}

              <div className="terminal-notes">
                <span className="notes-label">{step.command ? 'What the Script Automates:' : 'Notes:'}</span>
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
          💡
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
