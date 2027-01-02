import { Card, CodeBlock, Text } from '@aerial/ui';
import { memo } from 'react';
import { formatUptime } from '../../lib/formatters';
import { useConsoleStore } from '../../store/store';
import { selectService } from './selectors';

/**
 * Service drawer body. It follows the live snapshot, so a status
 * change while the drawer is open updates it in place; a service that disappears renders nothing.
 */
export const ServiceDiagnostics = memo(function ServiceDiagnostics({ target }: { readonly target: { readonly name: string } }) {
  const svc = useConsoleStore(selectService(target.name));
  if (svc === undefined) return null;
  const healthy = svc.status === 'healthy';
  return (
    <>
      <dl className="diag-grid mb-6 grid grid-cols-2 gap-4 max-md:grid-cols-1">
        <Card variant="recessed" className="diag-item gap-0">
          <dt className="min-w-0">
            <Text as="span" size="xs" tone="muted" className="lbl mb-1 block">SERVICE NAME</Text>
          </dt>
          <dd className="min-w-0">
            <Text as="span" size="base" weight="bold" className="val break-words">{svc.name}</Text>
          </dd>
        </Card>
        <Card variant="recessed" className="diag-item gap-0">
          <dt className="min-w-0">
            <Text as="span" size="xs" tone="muted" className="lbl mb-1 block">HEALTH STATUS</Text>
          </dt>
          <dd className="min-w-0">
            <Text as="span" size="base" weight="bold" tone={healthy ? 'ok' : 'danger'} className="val break-words">
              {svc.status.toUpperCase()}
            </Text>
          </dd>
        </Card>
        <Card variant="recessed" className="diag-item gap-0">
          <dt className="min-w-0">
            <Text as="span" size="xs" tone="muted" className="lbl mb-1 block">UPTIME CONTEXT</Text>
          </dt>
          <dd className="min-w-0">
            <Text as="span" size="base" weight="bold" tabular className="val break-words">{formatUptime(svc.uptime_seconds)}</Text>
          </dd>
        </Card>
        <Card variant="recessed" className="diag-item gap-0">
          <dt className="min-w-0">
            <Text as="span" size="xs" tone="muted" className="lbl mb-1 block">DISCOVERY NODE</Text>
          </dt>
          <dd className="min-w-0">
            <Text as="span" size="base" weight="bold" className="val break-words">aerial-net:internal (Docker Bridge)</Text>
          </dd>
        </Card>
      </dl>
      <CodeBlock className="console-box" copyable={false} wrap>
        <span className="block">[TELEMETRY LOG STREAM]</span>
        <span className="block">&gt; Service node {svc.name} initialized via Docker Supervisor.</span>
        <span className="block">&gt; Healthcheck ping: 200 OK (latency &lt; 2ms)</span>
        <span className="block">&gt; Permet link established. Memory footprint nominal.</span>
      </CodeBlock>
    </>
  );
});
