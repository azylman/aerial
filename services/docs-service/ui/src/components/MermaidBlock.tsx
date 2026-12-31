import { Banner, Button, CopyButton, Dialog, Spinner, type ResolvedAerialTheme } from '@aerial/ui';
import DOMPurify from 'dompurify';
import { useEffect, useId, useRef, useState } from 'react';

export interface MermaidBlockProps {
  readonly code: string;
  readonly theme: ResolvedAerialTheme;
}

type RenderState =
  | { readonly status: 'loading' }
  | { readonly status: 'ready'; readonly svg: string }
  | { readonly status: 'error'; readonly message: string };

const MERMAID_FONT =
  '"Geist", -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif';

const EXPAND_ICON = (
  <svg aria-hidden="true" className="size-3.5" viewBox="0 0 24 24" fill="none">
    <path
      d="M15 3h6v6M9 21H3v-6M21 3l-7 7M3 21l7-7"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

function sanitizeSvg(svg: string): string {
  return DOMPurify.sanitize(svg, {
    USE_PROFILES: { svg: true, svgFilters: true, html: true },
    ADD_TAGS: ['foreignObject', 'foreignobject'],
    HTML_INTEGRATION_POINTS: { foreignobject: true },
    FORBID_TAGS: ['script', 'iframe', 'object', 'embed'],
  });
}

export function MermaidBlock({ code, theme }: MermaidBlockProps) {
  const reactId = useId();
  const safeId = reactId.replace(/[^a-zA-Z0-9_-]/g, '');
  const seqRef = useRef(0);
  const [expanded, setExpanded] = useState(false);
  const [state, setState] = useState<RenderState>({ status: 'loading' });

  useEffect(() => {
    let cancelled = false;
    const renderSeq = ++seqRef.current;
    const svgId = `mermaid-${safeId}-${renderSeq}`;

    setState({ status: 'loading' });

    void (async () => {
      try {
        const mermaidModule = await import('mermaid');
        const mermaid = mermaidModule.default;
        mermaid.initialize({
          startOnLoad: false,
          securityLevel: 'strict',
          theme: theme === 'light' ? 'default' : 'dark',
          fontFamily: MERMAID_FONT,
        });
        const result = await mermaid.render(svgId, code);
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
  }, [code, theme, safeId]);

  return (
    <figure className="my-5 overflow-hidden rounded-xl border border-border bg-surface">
      <div className="flex items-center justify-between gap-2 border-b border-border bg-surface-elevated px-3.5 py-2">
        <span className="font-mono text-xs font-semibold tracking-wider text-ink-muted uppercase">
          mermaid
        </span>
        <div className="flex items-center gap-1.5">
          <CopyButton
            value={code}
            size="sm"
            variant="ghost"
            aria-label="Copy Mermaid source"
          />
          {state.status === 'ready' ? (
            <Button
              variant="secondary"
              size="sm"
              aria-label="Expand diagram"
              onClick={() => setExpanded(true)}
            >
              {EXPAND_ICON}
              <span>Expand</span>
            </Button>
          ) : null}
        </div>
      </div>

      <div className="p-4">
        {state.status === 'loading' ? (
          <div className="flex items-center justify-center gap-2 py-8 text-xs text-ink-muted" role="status">
            <Spinner size="sm" />
            <span>Rendering diagram...</span>
          </div>
        ) : state.status === 'error' ? (
          <div className="space-y-3">
            <Banner tone="danger" size="sm" title="Diagram render failure">
              {state.message}
            </Banner>
            <details className="rounded-lg border border-border bg-surface-elevated">
              <summary className="cursor-pointer px-3 py-2 text-xs font-medium text-ink-muted hover:text-ink">
                View Mermaid source
              </summary>
              <pre className="overflow-x-auto border-t border-border p-3 font-mono text-xs leading-relaxed text-ink [tab-size:2]">
                <code>{code}</code>
              </pre>
            </details>
          </div>
        ) : (
          <div
            className="overflow-x-auto [&_svg]:mx-auto [&_svg]:block [&_svg]:h-auto [&_svg]:max-w-full"
            data-theme={theme}
            role="img"
            aria-label="Mermaid diagram"
            dangerouslySetInnerHTML={{ __html: state.svg }}
          />
        )}
      </div>

      {state.status === 'ready' ? (
        <Dialog.Root open={expanded} onOpenChange={setExpanded}>
          <Dialog.Portal>
            <Dialog.Backdrop />
            <Dialog.Popup className="w-[min(1100px,calc(100vw-2rem))] max-w-[96vw]">
              <Dialog.Header>
                <Dialog.Title>Mermaid Diagram</Dialog.Title>
                <Dialog.Close aria-label="Close expanded diagram" />
              </Dialog.Header>
              <Dialog.Body className="flex items-center justify-center">
                <div
                  className="w-full overflow-x-auto [&_svg]:mx-auto [&_svg]:block [&_svg]:h-auto [&_svg]:max-w-full"
                  data-theme={theme}
                  role="img"
                  aria-label="Expanded Mermaid diagram"
                  dangerouslySetInnerHTML={{ __html: state.svg }}
                />
              </Dialog.Body>
            </Dialog.Popup>
          </Dialog.Portal>
        </Dialog.Root>
      ) : null}
    </figure>
  );
}
