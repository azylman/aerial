import { useCopyToClipboard } from '../useCopyToClipboard';

export interface SetupGuideStep {
  id: number;
  title: string;
  badge: string;
  summary: string;
  checklist?: readonly string[];
  command?: string;
  notes: readonly string[];
}

export const QUICKSTART_COMMAND =
  'curl -fsSL https://raw.githubusercontent.com/azylman/aerial/main/scripts/quickstart.sh | bash';

export const QUICKSTART_STEPS: readonly SetupGuideStep[] = [
  {
    id: 1,
    title: 'Create a GitHub Personal Access Token',
    badge: 'GitHub PAT',
    summary:
      'Generate a GitHub token so the bootstrap script can create your private configuration repository and register Flux CD deploy keys.',
    checklist: [
      'Open GitHub Settings → Developer settings → Personal access tokens.',
      'Create a Classic token with the repo scope, or a Fine-grained token with Repository access set to All repositories and Administration (read/write), Contents (read/write), and Metadata (read-only).',
      'Copy the generated token to provide as GITHUB_PAT when running the bootstrap script.',
    ],
    notes: [
      'The script uses the token in memory to generate your private configuration repository from azylman/aerial-config-example.',
      'Credentials are synced into in-cluster Infisical and never written in plaintext to .git/config.',
    ],
  },
  {
    id: 2,
    title: 'Create & Invite a Discord Bot',
    badge: 'Discord Bot',
    summary:
      'Register a Discord application, enable message content access, and invite the bot to the server where you want to talk to Aerial.',
    checklist: [
      'Open the Discord Developer Portal (discord.com/developers/applications), create a New Application, and open the Bot tab.',
      'Click Reset Token and copy the bot token to provide as DISCORD_BOT_TOKEN.',
      'Under Privileged Gateway Intents, enable Message Content Intent (and Server Members Intent if you use role policies).',
      'Open OAuth2 → URL Generator, select the bot scope, and grant Send Messages, Read Message History, Create Public Threads, Send Messages in Threads, Manage Threads, Attach Files, and Add Reactions.',
      'Open the generated invite URL to add the bot to your server, and copy your Discord User ID (with Developer Mode enabled) to add to admin_users in config.yaml once Step 3 creates your config repo.',
    ],
    notes: [
      'Add your Discord User ID to admin_users in your private configuration repository to unlock privileged engineering and cluster commands.',
    ],
  },
  {
    id: 3,
    title: 'Run the Quickstart Bootstrap Script',
    badge: 'Automated Bootstrap',
    summary:
      'Run the single bootstrap command on a fresh Linux host (4+ vCPU, 8+ GB RAM). The script prompts securely for your GitHub PAT and Discord Bot Token if they are not already exported in your shell.',
    command: QUICKSTART_COMMAND,
    notes: [
      'Installs single-node k3s (with Traefik disabled so NGINX Gateway Fabric handles ingress) and the Flux CLI if missing.',
      'Generates your private configuration repository, seeds Secret/aerial-bootstrap-secrets, and bootstraps Flux CD.',
      'In-cluster Infisical and External Secrets Operator initialize automatically, sync credentials, and delete the temporary bootstrap secret.',
      'Waits for the agent execution worker to become ready and launches interactive CLI authentication.',
    ],
  },
];

export function QuickstartSteps() {
  const { copy, isCopied, isFailed } = useCopyToClipboard<number>();

  return (
    <div className="quickstart-container" data-testid="quickstart-steps">
      <div className="quickstart-header">
        <div className="section-eyebrow">Homelab & Cluster Deployment</div>
        <h2 className="section-title">Full Setup Guide</h2>
        <p className="section-subtitle">
          Complete the two one-time credential steps below, then run the automated bootstrap script on a single Linux host.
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

                {step.command && (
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
                )}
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
                <div className="terminal-code-block">
                  <div className="terminal-shell-bar">
                    <span className="shell-lang">bash</span>
                    <span className="shell-tag">terminal</span>
                  </div>
                  <pre>
                    <code>{step.command}</code>
                  </pre>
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
          <code>aerial-config/k8s/cluster-overrides.yaml</code> to enable high-availability PostgreSQL clusters.
          Pin GPU inference sidecars to compute nodes without altering base manifests, or read the full{' '}
          <a href="#/docs/getting-started">Getting Started & Two-Repo GitOps handbook chapter</a>.
        </div>
      </div>
    </div>
  );
}
