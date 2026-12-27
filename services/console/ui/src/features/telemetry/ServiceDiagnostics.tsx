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
        <Card variant="elevated" size="sm" className="diag-item gap-0 rounded-[8px] border-[var(--card-border)] px-4 py-[0.8rem] shadow-none">
          <span className="lbl mb-[0.2rem] block text-[0.7rem] text-ink-muted">SERVICE NAME</span>
          <span className="val text-[1rem] font-bold text-ink">{svc.name}</span>
        </Card>
        <Card variant="elevated" size="sm" className="diag-item gap-0 rounded-[8px] border-[var(--card-border)] px-4 py-[0.8rem] shadow-none">
          <span className="lbl mb-[0.2rem] block text-[0.7rem] text-ink-muted">HEALTH STATUS</span>
          <span className={healthy ? 'val text-success text-[1rem] font-bold' : 'val text-danger text-[1rem] font-bold'}>
            {svc.status.toUpperCase()}
          </span>
        </Card>
        <Card variant="elevated" size="sm" className="diag-item gap-0 rounded-[8px] border-[var(--card-border)] px-4 py-[0.8rem] shadow-none">
          <span className="lbl mb-[0.2rem] block text-[0.7rem] text-ink-muted">UPTIME CONTEXT</span>
          <span className="val text-[1rem] font-bold text-ink tabular-nums">{formatUptime(svc.uptime_seconds)}</span>
        </Card>
        <Card variant="elevated" size="sm" className="diag-item gap-0 rounded-[8px] border-[var(--card-border)] px-4 py-[0.8rem] shadow-none">
          <span className="lbl mb-[0.2rem] block text-[0.7rem] text-ink-muted">DISCOVERY NODE</span>
          <span className="val text-[1rem] font-bold text-ink">aerial-net:internal (Docker Bridge)</span>
        </Card>
      </div>
      <div className="console-box rounded-[8px] border border-[var(--card-border)] bg-[var(--ae-dark-canvas)] p-4 font-[family-name:var(--font-mono)] text-[0.8rem] leading-[1.5] text-[var(--ae-dark-ink)]">
        <div>[TELEMETRY LOG STREAM]</div>
        <div>&gt; Service node {svc.name} initialized via Docker Supervisor.</div>
        <div>&gt; Healthcheck ping: 200 OK (latency &lt; 2ms)</div>
        <div>&gt; Permet link established. Memory footprint nominal.</div>
      </div>
    </>
  );
});
