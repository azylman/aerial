import { Banner, Skeleton } from '@aerial/ui';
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
    return (
      <div className="flex min-w-0 items-center px-3 py-2.5 text-xs font-semibold text-ink-muted">
        No widget data
      </div>
    );
  }
  if (widget.status !== 'ok') {
    return (
      <Banner tone="danger" size="sm" role="alert">
        {widget.error ?? 'Widget unavailable'}
      </Banner>
    );
  }
  const html = widget.html ?? '';
  if (html.trim() === '') {
    return (
      <div className="flex min-w-0 items-center px-3 py-2.5 text-xs font-semibold text-ink-muted">
        No widget output
      </div>
    );
  }
  return (
    <div
      className="glance-shim min-w-0 text-xs leading-5 text-ink [&_a]:relative [&_a]:z-10 [&_[title]]:relative [&_[title]]:z-10 [&_pre]:relative [&_pre]:z-10"
      dangerouslySetInnerHTML={{ __html: html }}
    />
  );
});
