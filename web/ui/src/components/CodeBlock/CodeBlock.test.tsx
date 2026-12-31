import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { CodeBlock, InlineCode } from './CodeBlock';

afterEach(cleanup);

describe('InlineCode', () => {
  it('renders styled inline code with ref and className', () => {
    const ref = createRef<HTMLElement>();
    render(
      <InlineCode ref={ref} className="custom-inline">
        npm test
      </InlineCode>,
    );
    const el = screen.getByText('npm test');
    expect(el.tagName).toBe('CODE');
    expect(el.getAttribute('data-slot')).toBe('inline-code');
    expect(el.getAttribute('data-variant')).toBe('inline');
    expect(el.getAttribute('data-tone')).toBe('neutral');
    expect(el.className).toContain('bg-surface-elevated');
    expect(el.className).toContain('custom-inline');
    expect(ref.current).toBe(el);
  });

  it('supports plain variant and accent tone', () => {
    render(
      <>
        <InlineCode tone="accent">accent-pill</InlineCode>
        <InlineCode variant="plain">plain-neutral</InlineCode>
        <InlineCode variant="plain" tone="accent">
          plain-accent
        </InlineCode>
      </>,
    );
    const accentPill = screen.getByText('accent-pill');
    expect(accentPill.getAttribute('data-variant')).toBe('inline');
    expect(accentPill.getAttribute('data-tone')).toBe('accent');
    expect(accentPill.className).toContain('bg-accent-soft');
    expect(accentPill.className).toContain('text-accent');

    const plainNeutral = screen.getByText('plain-neutral');
    expect(plainNeutral.getAttribute('data-variant')).toBe('plain');
    expect(plainNeutral.getAttribute('data-tone')).toBe('neutral');
    expect(plainNeutral.className).toContain('font-mono');
    expect(plainNeutral.className).toContain('text-ink');
    expect(plainNeutral.className).not.toContain('border');

    const plainAccent = screen.getByText('plain-accent');
    expect(plainAccent.getAttribute('data-variant')).toBe('plain');
    expect(plainAccent.getAttribute('data-tone')).toBe('accent');
    expect(plainAccent.className).toContain('text-accent');
    expect(plainAccent.className).not.toContain('bg-accent-soft');
  });
});

describe('CodeBlock', () => {
  it('renders header with label, language, wrap, maxHeight, and copies code text', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    const onCopy = vi.fn();
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
      writable: true,
    });

    const ref = createRef<HTMLDivElement>();
    const { container } = render(
      <CodeBlock
        ref={ref}
        label="deploy.yaml"
        language="yaml"
        code="kind: Deployment"
        wrap
        maxHeight={200}
        copyLabel="Copy YAML"
        copiedLabel="Copied YAML"
        onCopy={onCopy}
        className="custom-block"
      />,
    );

    const root = container.querySelector('[data-slot="code-block"]');
    expect(ref.current).toBe(root);
    expect(root?.getAttribute('data-language')).toBe('yaml');
    expect(root?.className).toContain('custom-block');
    expect(screen.getByText('deploy.yaml')).toBeTruthy();
    expect(screen.getByText('yaml')).toBeTruthy();

    const pre = container.querySelector('pre');
    expect(pre?.style.maxHeight).toBe('200px');
    expect(pre?.className).toContain('overflow-y-auto');

    const codeEl = container.querySelector('code');
    expect(codeEl?.className).toContain('whitespace-pre-wrap');
    expect(codeEl?.className).toContain('language-yaml');

    const copyBtn = screen.getByRole('button', { name: 'Copy YAML' });
    await act(async () => {
      fireEvent.click(copyBtn);
      await Promise.resolve();
    });
    expect(writeText).toHaveBeenCalledWith('kind: Deployment');
    expect(onCopy).toHaveBeenCalledWith(true);
    expect(copyBtn.textContent).toBe('Copied YAML');
    expect(copyBtn.getAttribute('aria-label')).toBe('Copied YAML');
  });

  it('extracts text recursively from children and supports copyText override', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
      writable: true,
    });

    const { rerender, container } = render(
      <CodeBlock maxHeight="12rem">
        <span>const </span>
        <strong>x</strong>
        {' = '}
        {42}
        {null}
        {false}
        <br />
      </CodeBlock>,
    );

    const pre = container.querySelector('pre');
    expect(pre?.style.maxHeight).toBe('12rem');

    const copyBtn = screen.getByRole('button', { name: 'Copy code' });
    await act(async () => {
      fireEvent.click(copyBtn);
      await Promise.resolve();
    });
    expect(writeText).toHaveBeenCalledWith('const x = 42');

    writeText.mockClear();
    rerender(
      <CodeBlock copyText="explicit text" copyable={false}>
        <span>ignored</span>
      </CodeBlock>,
    );
    expect(container.querySelector('[data-slot="code-block-header"]')).toBeNull();

    rerender(
      <CodeBlock copyText="override text" language="sh">
        <span>$ echo hi</span>
      </CodeBlock>,
    );
    const overrideBtn = screen.getByRole('button', { name: 'Copy sh code' });
    await act(async () => {
      fireEvent.click(overrideBtn);
      await Promise.resolve();
    });
    expect(writeText).toHaveBeenCalledWith('override text');
  });

  it('forwards copyFailedLabel and copyTestId to the CopyButton', async () => {
    const writeText = vi.fn().mockRejectedValue(new Error('denied'));
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
      writable: true,
    });

    render(
      <CodeBlock
        code="echo nope"
        copyLabel="Copy"
        copyAriaLabel="Copy snippet for setup"
        copyFailedLabel="Copy failed manually"
        copyTestId="custom-copy-btn"
      />,
    );

    const copyBtn = screen.getByTestId('custom-copy-btn');
    expect(copyBtn.getAttribute('aria-label')).toBe('Copy snippet for setup');
    await act(async () => {
      fireEvent.click(copyBtn);
      await Promise.resolve();
    });
    expect(copyBtn.textContent).toBe('Copy failed manually');
  });

  it('forwards preRef and preProps onto the scrollable pre element', () => {
    const preRef = createRef<HTMLPreElement>();
    const onScroll = vi.fn();
    render(
      <CodeBlock
        code="line 1\nline 2"
        copyable={false}
        maxHeight={200}
        preRef={preRef}
        preProps={{ role: 'log', 'aria-label': 'Log output', onScroll }}
      />,
    );

    const logEl = screen.getByRole('log', { name: 'Log output' });
    expect(logEl.tagName).toBe('PRE');
    expect(preRef.current).toBe(logEl);
    fireEvent.scroll(logEl);
    expect(onScroll).toHaveBeenCalledTimes(1);
  });
});
