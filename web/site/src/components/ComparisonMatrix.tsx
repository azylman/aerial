export interface CategoryBoundary {
  id: string;
  name: string;
  examples: string;
  greatAt: string;
  stopsAt: string;
  keepIf: string;
}

export interface AerialLoopStage {
  step: number;
  title: string;
  detail: string;
}

export const CATEGORY_BOUNDARIES: readonly CategoryBoundary[] = [
  {
    id: 'agents',
    name: 'Personal AI Agents',
    examples: 'e.g. OpenClaw · Hermes Agent',
    greatAt: 'Chat & local scripts',
    stopsAt: 'No deployment target (local files only)',
    keepIf: 'Lightweight desktop bot',
  },
  {
    id: 'runners',
    name: 'Coding Agents',
    examples: 'e.g. Devin · Claude Code',
    greatAt: 'Single-repo PR drafts',
    stopsAt: 'Live deploys & ongoing ops',
    keepIf: 'Ad-hoc PR generation',
  },
  {
    id: 'homelab',
    name: 'Homelab & GitOps',
    examples: 'e.g. Coolify · home-ops',
    greatAt: 'Running clusters & alerts',
    stopsAt: 'Bring your own code & triage',
    keepIf: 'Manual-only infra',
  },
];

export const AERIAL_LOOP_STAGES: readonly AerialLoopStage[] = [
  {
    step: 1,
    title: 'Assist & Remember',
    detail: 'Chat, voice, phone & long-term memory',
  },
  {
    step: 2,
    title: 'Automate & Run',
    detail: 'Web errands, schedules & event watches',
  },
  {
    step: 3,
    title: 'Build & Ship',
    detail: 'Multi-part features, continuous deploy & CI auto-fix',
  },
  {
    step: 4,
    title: 'Observe & Guard',
    detail: 'Unified telemetry, push proxy & secret scan',
  },
];

export function ComparisonMatrix() {
  return (
    <div className="comparison-container" data-testid="comparison-matrix">
      <div className="comparison-header">
        <div className="section-eyebrow">Closing the Loop</div>
        <h2 className="section-title">Other tools stop halfway. Aerial closes the loop.</h2>
        <p className="section-subtitle">
          Most setups duct-tape a personal assistant, a coding agent, and a cluster—leaving you to bridge the gaps.
        </p>
      </div>

      <div className="comparison-category-grid" data-testid="comparison-category-grid">
        {CATEGORY_BOUNDARIES.map((cat) => (
          <article key={cat.id} className="comparison-category-card" data-testid={`comparison-category-${cat.id}`}>
            <header className="comparison-category-header">
              <h3 className="comparison-category-title">{cat.name}</h3>
              <p className="comparison-category-examples">{cat.examples}</p>
            </header>

            <div className="comparison-category-rows">
              <div className="comparison-category-row">
                <svg
                  className="comparison-row-icon comparison-row-icon-ok"
                  viewBox="0 0 20 20"
                  fill="none"
                  aria-hidden="true"
                >
                  <circle cx="10" cy="10" r="8" stroke="currentColor" strokeWidth="1.75" />
                  <path
                    d="M6.75 10.25L9 12.5L13.5 7.75"
                    stroke="currentColor"
                    strokeWidth="1.75"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  />
                </svg>
                <p className="comparison-row-text">
                  <strong>Great at:</strong> {cat.greatAt}
                </p>
              </div>

              <div className="comparison-category-row">
                <svg
                  className="comparison-row-icon comparison-row-icon-warn"
                  viewBox="0 0 20 20"
                  fill="none"
                  aria-hidden="true"
                >
                  <circle cx="10" cy="10" r="8" stroke="currentColor" strokeWidth="1.75" />
                  <path d="M5.5 14.5L14.5 5.5" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
                </svg>
                <p className="comparison-row-text">
                  <strong>Stops at:</strong> {cat.stopsAt}
                </p>
              </div>

              <div className="comparison-category-row comparison-category-row-keep">
                <span className="comparison-keep-badge">Keep if:</span>
                <span className="comparison-keep-text">{cat.keepIf}</span>
              </div>
            </div>
          </article>
        ))}
      </div>

      <div className="comparison-connector" aria-hidden="true">
        <svg className="comparison-connector-desktop" viewBox="0 0 900 44" preserveAspectRatio="none">
          <path d="M 150 0 V 18 Q 150 24 156 24 H 444 Q 450 24 450 30 V 40" fill="none" stroke="currentColor" strokeWidth="1.5" />
          <path d="M 450 0 V 40" fill="none" stroke="currentColor" strokeWidth="1.5" />
          <path d="M 750 0 V 18 Q 750 24 744 24 H 456 Q 450 24 450 30 V 40" fill="none" stroke="currentColor" strokeWidth="1.5" />
          <path d="M 444 34 L 450 41 L 456 34" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
        <svg className="comparison-connector-mobile" viewBox="0 0 24 32">
          <path d="M 12 0 V 27" fill="none" stroke="currentColor" strokeWidth="1.5" />
          <path d="M 7 22 L 12 28 L 17 22" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      </div>

      <section className="comparison-aerial-loop" data-testid="comparison-aerial-loop">
        <div className="comparison-aerial-header">
          <span className="comparison-aerial-pill">AERIAL · CLOSED-LOOP</span>
          <h3 className="comparison-aerial-headline">
            One self-hosted agent for everyday tasks and your own apps, covering the full software-development lifecycle
          </h3>
        </div>

        <ol className="comparison-loop-stages">
          {AERIAL_LOOP_STAGES.map((stage, idx) => (
            <li key={stage.step} className="comparison-loop-stage" data-testid={`comparison-loop-stage-${stage.step}`}>
              <div className="comparison-stage-card">
                <span className="comparison-stage-badge" aria-hidden="true">
                  {stage.step}
                </span>
                <div className="comparison-stage-body">
                  <div className="comparison-stage-title">{stage.title}</div>
                  <p className="comparison-stage-detail">{stage.detail}</p>
                </div>
              </div>
              {idx < AERIAL_LOOP_STAGES.length - 1 && (
                <svg className="comparison-stage-arrow" viewBox="0 0 20 20" fill="none" aria-hidden="true">
                  <path
                    d="M4 10H15M15 10L10.5 5.5M15 10L10.5 14.5"
                    stroke="currentColor"
                    strokeWidth="1.75"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  />
                </svg>
              )}
            </li>
          ))}
        </ol>

        <div className="comparison-aerial-footer" data-testid="comparison-aerial-footer">
          Self-hosted on Kubernetes · Crash-safe durable state · Read-only mounts &amp; secret scanning
        </div>
      </section>
    </div>
  );
}
