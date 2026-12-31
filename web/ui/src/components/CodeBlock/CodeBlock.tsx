import {
  isValidElement,
  type ComponentPropsWithoutRef,
  type ComponentPropsWithRef,
  type ReactNode,
  type Ref,
} from 'react';
import { cn } from '../../lib/cn';
import { CopyButton } from '../CopyButton/CopyButton';

export type InlineCodeVariant = 'inline' | 'plain';
export type InlineCodeTone = 'neutral' | 'accent';

export interface InlineCodeProps extends ComponentPropsWithRef<'code'> {
  variant?: InlineCodeVariant;
  tone?: InlineCodeTone;
}

const INLINE_CODE_VARIANT_CLASSES: Record<InlineCodeVariant, string> = {
  inline: 'rounded-sm border px-1.5 py-0.5 font-medium',
  plain: '',
};

const INLINE_CODE_TONE_CLASSES: Record<InlineCodeVariant, Record<InlineCodeTone, string>> = {
  inline: {
    neutral: 'border-border bg-surface-elevated text-ink',
    accent: 'border-accent-border bg-accent-soft text-accent',
  },
  plain: {
    neutral: 'text-ink',
    accent: 'text-accent',
  },
};

export interface CodeBlockProps extends Omit<ComponentPropsWithRef<'div'>, 'children' | 'onCopy'> {
  code?: string;
  children?: ReactNode;
  language?: string;
  label?: ReactNode;
  copyable?: boolean;
  copyText?: string;
  copyLabel?: string;
  copiedLabel?: string;
  copyFailedLabel?: string;
  copyAriaLabel?: string;
  copyTestId?: string;
  onCopy?: (success: boolean) => void;
  wrap?: boolean;
  maxHeight?: number | string;
  preRef?: Ref<HTMLPreElement>;
  preProps?: Omit<ComponentPropsWithoutRef<'pre'>, 'children' | 'ref' | 'className' | 'style'>;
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

export function InlineCode({
  variant = 'inline',
  tone = 'neutral',
  className,
  ...props
}: InlineCodeProps) {
  return (
    <code
      data-slot="inline-code"
      data-variant={variant}
      data-tone={tone}
      className={cn(
        'font-mono text-[0.875em]',
        INLINE_CODE_VARIANT_CLASSES[variant],
        INLINE_CODE_TONE_CLASSES[variant][tone],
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
  copyFailedLabel,
  copyAriaLabel: copyAriaLabelProp,
  copyTestId,
  onCopy,
  wrap = false,
  maxHeight,
  preRef,
  preProps,
  className,
  ...props
}: CodeBlockProps) {
  const content = code ?? children;
  const resolvedCopyText = copyText ?? code ?? extractNodeText(children);
  const showCopyButton = copyable && resolvedCopyText.length > 0;
  const hasLabel = label !== undefined && label !== null && label !== '';
  const hasLanguage = language !== undefined && language.length > 0;
  const showHeader = hasLabel || hasLanguage || showCopyButton;
  const copyAriaLabel =
    copyAriaLabelProp ?? (hasLanguage ? `Copy ${language} code` : 'Copy code');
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
              className="-my-1 -mr-1.5"
              {...(copyLabel === undefined
                ? { 'aria-label': copyAriaLabel }
                : {
                    label: copyLabel,
                    ...(copyAriaLabelProp !== undefined ? { 'aria-label': copyAriaLabelProp } : {}),
                  })}
              {...(copiedLabel !== undefined ? { copiedLabel } : {})}
              {...(copyFailedLabel !== undefined ? { failedLabel: copyFailedLabel } : {})}
              {...(copyTestId !== undefined ? { 'data-testid': copyTestId } : {})}
              {...(onCopy !== undefined ? { onCopy } : {})}
            />
          ) : null}
        </div>
      ) : null}
      <pre
        {...preProps}
        {...(preRef !== undefined ? { ref: preRef } : {})}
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
