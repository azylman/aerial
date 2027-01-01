import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { HighlightedCode, RichInlineText } from './HandbookRichText';

afterEach(() => {
  cleanup();
});

describe('RichInlineText', () => {
  it('renders plain text, inline code, bold, and allowed internal/external links', () => {
    const { container } = render(
      <RichInlineText text="Run `verify.sh` for **strict** checks via [Docs](#/docs/getting-started) or [Anchor](#top) or [Site](https://example.com) and [HTTP](http://example.com)." />
    );

    expect(container.querySelector('code[data-slot="inline-code"]')?.textContent).toBe('verify.sh');
    expect(container.querySelector('strong')?.textContent).toBe('strict');

    const links = Array.from(container.querySelectorAll('a[data-slot="link"]'));
    expect(links).toHaveLength(4);
    expect(links[0]!.getAttribute('href')).toBe('#/docs/getting-started');
    expect(links[0]!.getAttribute('target')).toBeNull();
    expect(links[1]!.getAttribute('href')).toBe('#top');
    expect(links[2]!.getAttribute('href')).toBe('https://example.com');
    expect(links[2]!.getAttribute('target')).toBe('_blank');
    expect(links[2]!.getAttribute('rel')).toBe('noopener noreferrer');
    expect(links[3]!.getAttribute('href')).toBe('http://example.com');
    expect(links[3]!.getAttribute('target')).toBe('_blank');
  });

  it('rejects disallowed href schemes and renders them as plain text', () => {
    const { container } = render(
      <RichInlineText text="Ignore [click](javascript:alert(1)) and [data](data:text/html,hi)." />
    );

    expect(container.querySelectorAll('a')).toHaveLength(0);
    expect(container.textContent).toContain('[click](javascript:alert(1))');
    expect(container.textContent).toContain('[data](data:text/html,hi)');
  });

  it('bolds short lead-in labels when boldLeadIn is enabled', () => {
    const { container } = render(
      <RichInlineText text="Read-Only Mount: keeps `config.yaml` immutable." boldLeadIn />
    );

    expect(container.querySelector('strong[data-slot="text"]')?.textContent).toBe(
      'Read-Only Mount:'
    );
    expect(container.querySelector('code[data-slot="inline-code"]')?.textContent).toBe('config.yaml');
  });

  it('skips boldLeadIn when prefix is too long, missing, or contains backticks or URLs', () => {
    const cases = [
      'No colon separator in this bullet item.',
      'This lead-in prefix is way longer than forty-eight characters total: rest.',
      '`code`: starts with backtick.',
      'https://example.com: starts with URL.',
      'http://example.com: starts with http URL.',
    ];

    for (const text of cases) {
      const { container, unmount } = render(<RichInlineText text={text} boldLeadIn />);
      expect(container.querySelector('strong[data-slot="text"]')).toBeNull();
      unmount();
    }
  });
});

describe('HighlightedCode', () => {
  it('highlights bash/sh comments, strings, vars, flags, keywords, and numbers', () => {
    const { container } = render(
      <HighlightedCode
        language="bash"
        code={'# comment\nexport FOO="bar" $HOME --staged 42\nif true; then exit 0; fi'}
      />
    );

    expect(container.querySelector('.tok-comment')?.textContent).toBe('# comment');
    expect(container.querySelector('.tok-keyword')?.textContent).toBe('export');
    expect(container.querySelector('.tok-string')?.textContent).toBe('"bar"');
    expect(container.querySelector('.tok-var')?.textContent).toBe('$HOME');
    expect(container.querySelector('.tok-flag')?.textContent?.trim()).toBe('--staged');
    expect(container.querySelector('.tok-number')?.textContent).toBe('42');
  });

  it('highlights yaml/yml keys, strings, booleans, numbers, and comments', () => {
    const { container } = render(
      <HighlightedCode
        language="yml"
        code={'# config\nkind: "ConfigMap"\n  - enabled: true\nreplicas: 3'}
      />
    );

    expect(container.querySelector('.tok-comment')?.textContent).toBe('# config');
    expect(container.querySelectorAll('.tok-key').length).toBeGreaterThanOrEqual(3);
    expect(container.querySelector('.tok-string')?.textContent).toBe('"ConfigMap"');
    expect(container.querySelector('.tok-number')?.textContent).toBe('3');
  });

  it('highlights json keys, strings, keywords, and numbers', () => {
    const { container } = render(
      <HighlightedCode language="json" code={'{\n  "ok": true,\n  "count": 7,\n  "name": "aerial"\n}'} />
    );

    expect(container.querySelectorAll('.tok-key')).toHaveLength(3);
    expect(container.querySelector('.tok-keyword')?.textContent).toBe(':');
    expect(container.querySelector('.tok-string')?.textContent).toBe('"aerial"');
    expect(container.querySelector('.tok-number')?.textContent).toBe('7');
  });

  it('highlights sql/logsql comments, strings, keywords, and numbers', () => {
    const { container } = render(
      <HighlightedCode
        language="logsql"
        code={"-- query\nSELECT count FROM logs WHERE status = 'ok' LIMIT 10"}
      />
    );

    expect(container.querySelector('.tok-comment')?.textContent).toBe('-- query');
    expect(container.querySelector('.tok-keyword')?.textContent).toBe('SELECT');
    expect(container.querySelector('.tok-string')?.textContent).toBe("'ok'");
    expect(container.querySelector('.tok-number')?.textContent).toBe('10');
  });

  it('highlights go comments, strings, keywords, and numbers', () => {
    const { container } = render(
      <HighlightedCode
        language="go"
        code={'// main\npackage main\nfunc run() int { return 1 }\nconst s = "hi"'}
      />
    );

    expect(container.querySelector('.tok-comment')?.textContent).toBe('// main');
    expect(container.querySelector('.tok-keyword')?.textContent).toBe('package');
    expect(container.querySelector('.tok-number')?.textContent).toBe('1');
    expect(container.querySelector('.tok-string')?.textContent).toBe('"hi"');
  });

  it('falls back to plain code for unknown or omitted languages', () => {
    const { container } = render(<HighlightedCode code="plain text output" />);
    expect(container.querySelector('code')?.textContent).toBe('plain text output');
    expect(container.querySelectorAll('span')).toHaveLength(0);
  });
});
