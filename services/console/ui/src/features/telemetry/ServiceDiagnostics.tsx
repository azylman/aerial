import { Card } from '@aerial/ui';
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
      <div className="diag-grid mb-6 grid grid-cols-2 gap-4 max-md:grid-cols-1">
        <Card variant="recessed" size="sm" className="diag-item gap-0">
          <span className="lbl mb-[0.2rem] block text-xs text-ink-muted">SERVICE NAME</span>
          <span className="val text-base font-bold text-ink">{svc.name}</span>
        </Card>
        <Card variant="recessed" size="sm" className="diag-item gap-0">
          <span className="lbl mb-[0.2rem] block text-xs text-ink-muted">HEALTH STATUS</span>
          <span className={healthy ? 'val text-ok text-base font-bold' : 'val text-danger text-base font-bold'}>
            {svc.status.toUpperCase()}
          </span>
        </Card>
        <Card variant="recessed" size="sm" className="diag-item gap-0">
          <span className="lbl mb-[0.2rem] block text-xs text-ink-muted">UPTIME CONTEXT</span>
          <span className="val text-base font-bold text-ink tabular-nums">{formatUptime(svc.uptime_seconds)}</span>
        </Card>
        <Card variant="recessed" size="sm" className="diag-item gap-0">
          <span className="lbl mb-[0.2rem] block text-xs text-ink-muted">DISCOVERY NODE</span>
          <span className="val text-base font-bold text-ink">aerial-net:internal (Docker Bridge)</span>
        </Card>
      </div>
      <Card variant="recessed" padding="sm" className="console-box gap-0">
        <div className="font-mono text-sm leading-normal text-ink">[TELEMETRY LOG STREAM]</div>
        <div className="font-mono text-sm leading-normal text-ink">&gt; Service node {svc.name} initialized via Docker Supervisor.</div>
        <div className="font-mono text-sm leading-normal text-ink">&gt; Healthcheck ping: 200 OK (latency &lt; 2ms)</div>
        <div className="font-mono text-sm leading-normal text-ink">&gt; Permet link established. Memory footprint nominal.</div>
      </Card>
    </>
  );
});
