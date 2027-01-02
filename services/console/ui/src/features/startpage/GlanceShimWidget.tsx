import { Banner, Skeleton, Text } from '@aerial/ui';
import { memo } from 'react';
import type { StartpageWidgetResult } from '../../api/startpage';

export interface GlanceShimWidgetProps {
  readonly widget: StartpageWidgetResult | null;
  readonly loading: boolean;
}

/**
 * Renders server-transformed Glance custom-api HTML inside a scoped `.glance-shim` container whose
 * CSS custom properties and utility classes map onto `@aerial/ui` tokens. Matches upstream Glance's
 * security model: admin-authored YAML templates are trusted while dynamic JSON values are escaped
 * by Go's `html/template`, followed by lightweight DOM transforms for popover stripping and
 * `data-collapse-after` list folding.
 */
export const GlanceShimWidget = memo(function GlanceShimWidget({ widget, loading }: GlanceShimWidgetProps) {
  if (loading && widget === null) {
    return <Skeleton variant="line" count={2} label="Loading custom widget" />;
  }
  if (widget === null) {
    return (
      <div className="flex min-w-0 items-center px-3 py-2.5">
        <Text as="span" size="xs" weight="semibold" tone="muted" className="break-words">
          No widget data
        </Text>
      </div>
    );
  }
  if (widget.status !== 'ok') {
    return (
      <Banner tone="danger">
        {widget.error ?? 'Widget unavailable'}
      </Banner>
    );
  }
  const html = widget.html ?? '';
  if (html.trim() === '') {
    return (
      <div className="flex min-w-0 items-center px-3 py-2.5">
        <Text as="span" size="xs" weight="semibold" tone="muted" className="break-words">
          No widget output
        </Text>
      </div>
    );
  }
  return (
    <Text as="div" size="xs" className="min-w-0 w-full">
      <div
        className="glance-shim min-w-0 w-full overflow-x-auto overscroll-contain [&_a]:relative [&_a]:z-[var(--ae-z-sticky)] [&_[title]]:relative [&_[title]]:z-[var(--ae-z-sticky)] [&_pre]:relative [&_pre]:z-[var(--ae-z-sticky)] [&_details]:relative [&_details]:z-[var(--ae-z-sticky)] [&_summary]:relative [&_summary]:z-[var(--ae-z-sticky)]"
        dangerouslySetInnerHTML={{ __html: html }}
      />
    </Text>
  );
});
