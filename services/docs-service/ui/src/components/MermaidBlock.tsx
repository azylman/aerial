import {
  Banner,
  Button,
  Card,
  CodeBlock,
  Collapsible,
  CopyButton,
  Dialog,
  Icon,
  renderMermaidSvg,
  Spinner,
  type ResolvedAerialTheme,
} from '@aerial/ui';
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
        const svg = await renderMermaidSvg(
          svgId,
          code,
          theme,
          () => import('mermaid'),
          (raw, config) => DOMPurify.sanitize(raw, config),
        );
        if (cancelled) {
          return;
        }
        setState({ status: 'ready', svg });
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
    <Card padding="none" role="figure" aria-label="Mermaid diagram" className="my-5">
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
              <Icon name="expand" size={14} strokeWidth={1.75} />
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
            <Card variant="recessed" padding="xs">
              <Collapsible.Root>
                <Collapsible.Trigger>
                  <span>View Mermaid source</span>
                  <span className="inline-flex text-ink-muted transition-transform duration-150 group-data-[panel-open]:rotate-180 motion-reduce:transition-none">
                    <Icon name="chevron-down" size={14} />
                  </span>
                </Collapsible.Trigger>
                <Collapsible.Panel keepMounted>
                  <div className="pt-2">
                    <CodeBlock code={code} language="mermaid" copyable={false} />
                  </div>
                </Collapsible.Panel>
              </Collapsible.Root>
            </Card>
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
    </Card>
  );
}
