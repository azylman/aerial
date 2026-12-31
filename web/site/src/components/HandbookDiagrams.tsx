import { Banner, Card, Spinner, useAerialTheme } from '@aerial/ui';
import DOMPurify from 'dompurify';
import { useEffect, useId, useRef, useState } from 'react';
import type { HandbookDiagram, HandbookDiagramId } from '../data/handbook/types';
import { RichInlineText } from './HandbookRichText';

interface DiagramSpec {
  readonly ariaLabel: string;
  readonly definition: string;
}

const MERMAID_FONT =
  '"Geist", -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif';

const DIAGRAM_SPECS: Record<HandbookDiagramId, DiagramSpec> = {
  'two-repo-gitops': {
    ariaLabel:
      'Two-repository GitOps architecture showing engine and config repos syncing via Flux CD to Kubernetes',
    definition: `flowchart LR
  engine["Public Engine Repo<br/>Generic services & manifests"]
  config["Private Config Repo<br/>Persona, rules & overlays"]
  flux["Flux CD + git-sync<br/>Declarative reconciliation"]
  cluster["k3s Cluster Workloads<br/>Read-only mounts (:ro)"]
  engine --> flux
  config --> flux
  flux -->|Reconcile| cluster`,
  },
  'gateway-topology': {
    ariaLabel:
      'Gateway routing topology showing external edge gateway, LAN gateway, CoreDNS, and internal services',
    definition: `flowchart LR
  edge["Edge Gateway<br/>Webhooks & tunnel ingress"]
  lan["LAN Gateway<br/>Console, docs & metrics UI"]
  dns["CoreDNS (*.aerial)<br/>Internal service discovery"]
  services["Cluster Services<br/>HTTP & MCP endpoints"]
  edge --> dns
  lan --> dns
  dns -->|HTTPRoute| services`,
  },
  'restate-nats-flow': {
    ariaLabel:
      'Durable execution flow from ingress events through NATS JetStream and Restate workflows to workers',
    definition: `flowchart LR
  ingress["Ingress Event<br/>Chat, webhook, cron"]
  nats["NATS JetStream<br/>Durable event streams"]
  restate["Restate Engine<br/>Journaled virtual objects"]
  workers["Workers & DB<br/>Idempotent replay"]
  ingress --> nats --> restate --> workers`,
  },
  'factory-pipeline': {
    ariaLabel:
      'Autonomous software factory pipeline from specification and scratch branch through verification, review, and GitOps deploy',
    definition: `flowchart LR
  branch["1. Scratch Branch<br/>Isolated git clone"]
  verify["2. Local Verify<br/>Bazel & verify.sh"]
  review["3. CI & Review<br/>Automated PR gates"]
  deploy["4. Flux Deploy<br/>Auto-merge & sync"]
  branch --> verify --> review --> deploy`,
  },
  'cognitive-memory': {
    ariaLabel:
      'Cognitive memory pipeline from conversation turn through fact extraction, PostgreSQL pgvector storage, and recall',
    definition: `flowchart LR
  turn["Session Turn<br/>Transcript & context"]
  extract["Fact Extraction<br/>Embeddings & scoring"]
  pg["PostgreSQL 19<br/>pgvector + FTS hybrid"]
  recall["Context Recall<br/>Dreaming & retrieval"]
  turn --> extract --> pg --> recall`,
  },
  'security-boundaries': {
    ariaLabel:
      'Security boundaries showing admin authorization, Infisical secret injection, and read-only container isolation',
    definition: `flowchart LR
  gate["User & Channel Gate<br/>Admin allowlist & RBAC"]
  infisical["Infisical + ESO<br/>Scoped per-service secrets"]
  redactor["Log & Token Redactor<br/>Zero plaintext on disk"]
  pods["Hardened Pods<br/>Non-root & read-only rootfs"]
  gate --> redactor
  infisical --> redactor
  redactor -->|Enforce| pods`,
  },
};

type RenderState =
  | { readonly status: 'loading' }
  | { readonly status: 'ready'; readonly svg: string }
  | { readonly status: 'error'; readonly message: string };

function sanitizeSvg(svg: string): string {
  return DOMPurify.sanitize(svg, {
    USE_PROFILES: { svg: true, svgFilters: true, html: true },
    ADD_TAGS: ['foreignObject', 'foreignobject'],
    HTML_INTEGRATION_POINTS: { foreignobject: true },
    FORBID_TAGS: ['script', 'iframe', 'object', 'embed'],
  });
}

export interface HandbookDiagramViewProps {
  readonly diagram: HandbookDiagram;
}

export function HandbookDiagramView({ diagram }: HandbookDiagramViewProps) {
  const { resolvedTheme } = useAerialTheme();
  const spec = DIAGRAM_SPECS[diagram.id];
  const reactId = useId();
  const safeId = reactId.replace(/[^a-zA-Z0-9_-]/g, '');
  const seqRef = useRef(0);
  const [state, setState] = useState<RenderState>({ status: 'loading' });

  useEffect(() => {
    let cancelled = false;
    const renderSeq = ++seqRef.current;
    const svgId = `handbook-mermaid-${safeId}-${renderSeq}`;

    setState({ status: 'loading' });

    void (async () => {
      try {
        const mermaidModule = await import('mermaid');
        const mermaid = mermaidModule.default;
        mermaid.initialize({
          startOnLoad: false,
          securityLevel: 'strict',
          theme: resolvedTheme === 'light' ? 'default' : 'dark',
          fontFamily: MERMAID_FONT,
        });
        const result = await mermaid.render(svgId, spec.definition);
        if (cancelled) {
          return;
        }
        setState({ status: 'ready', svg: sanitizeSvg(result.svg) });
      } catch (err) {
        if (cancelled) {
          return;
        }
        const message = err instanceof Error ? err.message : 'Invalid Mermaid syntax';
        setState({ status: 'error', message });
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [spec.definition, resolvedTheme, safeId]);

  return (
    <Card
      variant="recessed"
      padding="sm"
      render={<figure />}
      className="my-6"
      data-testid={`diagram-${diagram.id}`}
    >
      {state.status === 'loading' ? (
        <div
          className="flex items-center justify-center gap-2 py-8 text-xs text-ink-muted"
          role="status"
        >
          <Spinner size="sm" />
          <span>Rendering diagram...</span>
        </div>
      ) : state.status === 'error' ? (
        <Banner tone="danger" size="sm" title="Diagram render failure">
          {state.message}
        </Banner>
      ) : (
        <div
          className="overflow-x-auto [&_svg]:mx-auto [&_svg]:block [&_svg]:h-auto [&_svg]:max-w-full"
          data-theme={resolvedTheme}
          role="img"
          aria-label={spec.ariaLabel}
          dangerouslySetInnerHTML={{ __html: state.svg }}
        />
      )}
      {diagram.caption && (
        <figcaption className="mt-1 text-center text-sm text-ink-muted">
          <RichInlineText text={diagram.caption} />
        </figcaption>
      )}
    </Card>
  );
}
