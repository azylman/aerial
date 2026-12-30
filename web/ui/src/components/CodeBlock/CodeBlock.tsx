import { isValidElement, type ComponentPropsWithRef, type ReactNode } from 'react';
import { cn } from '../../lib/cn';
import { CopyButton } from '../CopyButton/CopyButton';

export type InlineCodeProps = ComponentPropsWithRef<'code'>;

export interface CodeBlockProps extends Omit<ComponentPropsWithRef<'div'>, 'children' | 'onCopy'> {
  code?: string;
  children?: ReactNode;
  language?: string;
  label?: ReactNode;
  copyable?: boolean;
  copyText?: string;
  copyLabel?: string;
  copiedLabel?: string;
  onCopy?: (success: boolean) => void;
  wrap?: boolean;
  maxHeight?: number | string;
}

function extractNodeText(node: ReactNode): string {
  if (typeof node === 'string' || typeof node === 'number') {
    return String(node);
  }
  if (node === null || node === undefined || typeof node === 'boolean') {
    return '';
  }
  if (Array.isArray(node)) {
    return node.map(extractNodeText).join('');
  }
  if (isValidElement<{ children?: ReactNode }>(node)) {
    return extractNodeText(node.props.children);
  }
  return '';
}

export function InlineCode({ className, ...props }: InlineCodeProps) {
  return (
    <code
      data-slot="inline-code"
      className={cn(
        'rounded-sm border border-border bg-surface-elevated px-1.5 py-0.5 font-mono text-[0.875em] font-medium text-ink',
        className,
      )}
      {...props}
    />
  );
}

export function CodeBlock({
  code,
  children,
  language,
  label,
  copyable = true,
  copyText,
  copyLabel,
  copiedLabel,
  onCopy,
  wrap = false,
  maxHeight,
  className,
  ...props
}: CodeBlockProps) {
  const content = code ?? children;
  const resolvedCopyText = copyText ?? code ?? extractNodeText(children);
  const showCopyButton = copyable && resolvedCopyText.length > 0;
  const hasLabel = label !== undefined && label !== null && label !== '';
  const hasLanguage = language !== undefined && language.length > 0;
  const showHeader = hasLabel || hasLanguage || showCopyButton;
  const copyAriaLabel = hasLanguage ? `Copy ${language} code` : 'Copy code';
  const preStyle =
    maxHeight !== undefined
      ? { maxHeight: typeof maxHeight === 'number' ? `${maxHeight}px` : maxHeight }
      : undefined;

  return (
    <div
      data-slot="code-block"
      data-language={hasLanguage ? language : undefined}
      className={cn(
        'min-w-0 overflow-hidden rounded-xl border border-border bg-surface text-ink',
        className,
      )}
      {...props}
    >
      {showHeader ? (
        <div
          data-slot="code-block-header"
          className="flex min-w-0 items-center justify-between gap-2 border-b border-border bg-surface-elevated px-3.5 py-2"
        >
          <div className="flex min-w-0 items-center gap-2">
            {hasLabel ? (
              <span className="truncate font-mono text-xs font-medium text-ink">{label}</span>
            ) : null}
            {hasLanguage ? (
              <span
                className={cn(
                  'shrink-0 font-mono text-xs font-medium text-ink-muted',
                  hasLabel && 'rounded-sm border border-border bg-surface px-1.5 py-0.5 text-[11px]',
                )}
              >
                {language}
              </span>
            ) : null}
          </div>
          {showCopyButton ? (
            <CopyButton
              value={resolvedCopyText}
              variant="ghost"
              size="sm"
              aria-label={copyAriaLabel}
              className="-my-1 -mr-1.5"
              {...(copyLabel !== undefined ? { label: copyLabel } : {})}
              {...(copiedLabel !== undefined ? { copiedLabel } : {})}
              {...(onCopy !== undefined ? { onCopy } : {})}
            />
          ) : null}
        </div>
      ) : null}
      <pre
        style={preStyle}
        className={cn(
          'm-0 overflow-x-auto overscroll-contain p-3.5 font-mono text-[13px] leading-6 text-ink',
          maxHeight !== undefined && 'overflow-y-auto',
        )}
      >
        <code
          className={cn(
            'block font-mono',
            wrap ? 'break-words whitespace-pre-wrap' : 'whitespace-pre',
            hasLanguage ? `language-${language}` : undefined,
          )}
        >
          {content}
        </code>
      </pre>
    </div>
  );
}
