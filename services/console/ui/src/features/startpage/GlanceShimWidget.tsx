import { EmptyState, Skeleton } from '@aerial/ui';
import { memo } from 'react';
import type { StartpageWidgetResult } from '../../api/startpage';

export interface GlanceShimWidgetProps {
  readonly widget: StartpageWidgetResult | null;
  readonly loading: boolean;
}

/**
 * Renders server-sanitized Glance custom-api HTML inside a scoped `.glance-shim` container whose
 * utility classes map onto `@aerial/ui` CSS tokens. Raw HTML is sanitized server-side with an
 * allowlist `golang.org/x/net/html` AST walker.
 */
export const GlanceShimWidget = memo(function GlanceShimWidget({ widget, loading }: GlanceShimWidgetProps) {
  if (loading && widget === null) {
    return <Skeleton variant="line" count={2} label="Loading custom widget" />;
  }
  if (widget === null) {
    return <EmptyState variant="inline" size="sm" title="No widget data" />;
  }
  if (widget.status !== 'ok') {
    return (
      <div role="alert" className="rounded-lg border border-danger-border bg-danger-soft px-2.5 py-1.5 text-xs text-danger">
        {widget.error ?? 'Widget unavailable'}
      </div>
    );
  }
  const html = widget.html ?? '';
  if (html.trim() === '') {
    return <EmptyState variant="inline" size="sm" title="No widget output" />;
  }
  return (
    <div
      className="glance-shim min-w-0 text-xs leading-5 text-ink [&_a]:relative [&_a]:z-10 [&_[title]]:relative [&_[title]]:z-10 [&_pre]:relative [&_pre]:z-10"
      dangerouslySetInnerHTML={{ __html: html }}
    />
  );
});
