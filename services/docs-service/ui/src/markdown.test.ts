import { describe, expect, it } from 'vitest';
import {
  buildSearchSnippet,
  extractSearchText,
  highlightCode,
  parseMarkdownDocument,
  sanitizeHtml,
  slugifyHeading,
} from './markdown';

describe('markdown helpers', () => {
  it('slugifies headings consistently with Docsify 4.13.1', () => {
    expect(slugifyHeading('System Architecture Topology')).toBe('system-architecture-topology');
    expect(slugifyHeading('  Hello, World! (v2)  ')).toBe('hello-world-v2');
    expect(slugifyHeading('<b>Hello</b> <script>alert(1)</script> &amp; World')).toBe('hello-world');
    expect(slugifyHeading('1. Setup')).toBe('_1-setup');
    expect(slugifyHeading('GITHUB_PAT')).toBe('github_pat');
    expect(slugifyHeading('🛸 Aerial Docs')).toBe('🛸-aerial-docs');
    expect(slugifyHeading('Build & Deploy')).toBe('build-deploy');
    expect(slugifyHeading('!!!')).toBe('section');
  });

  it('highlights known languages and escapes unknown languages', () => {
    const ts = highlightCode('const x = 1;', 'ts');
    expect(ts).toContain('hljs-keyword');

    const unknown = highlightCode('<script>alert(1)</script>', 'nonexistent');
    expect(unknown).toBe('&lt;script&gt;alert(1)&lt;/script&gt;');
  });

  it('sanitizes dangerous HTML while keeping semantic callouts', () => {
    const dirty =
      '<aside class="docs-callout docs-callout--note" data-callout="note"><p>Safe</p></aside>' +
      '<script>alert(1)</script><img src="x" onerror="alert(1)">';
    const clean = sanitizeHtml(dirty);
    expect(clean).toContain('data-callout="note"');
    expect(clean).not.toContain('<script');
    expect(clean).not.toContain('onerror');
  });

  it('parses headings with unique anchors, GFM tables, callouts, links, images, code, and mermaid', () => {
    const md = [
      '# Aerial Guide',
      '',
      '> [!NOTE]',
      '> Important **context** here.',
      '',
      '> [!WARNING] Watch out for restarts.',
      '',
      '> Plain quote line.',
      '',
      '## Topology',
      '',
      '| Service | Port | Notes |',
      '| :--- | ---: | --- |',
      '| eri | 8080 | Ingress |',
      '',
      'See [Deploy](runbooks/deploy.md#step-1), [Local](#topology), [Keep](#/gitops), [Asset](./files/spec.yaml), [External](https://example.com "Ext"), and [Bad](javascript:alert(1)).',
      '',
      '![Diagram](img/map.png "Map") ![Remote](https://example.com/a.png) ![Unsafe](javascript:alert(1))',
      '',
      '```bash',
      'echo "hello"',
      '```',
      '',
      '```mermaid',
      'flowchart LR',
      '  A --> B',
      '```',
      '',
      '## Topology',
      'Duplicate section.',
    ].join('\n');

    const parsed = parseMarkdownDocument(md, 'guide/index.md');
    expect(parsed.title).toBe('Aerial Guide');
    expect(parsed.hasMermaid).toBe(true);
    expect(parsed.headings).toEqual([
      { id: 'aerial-guide', text: 'Aerial Guide', level: 1 },
      { id: 'topology', text: 'Topology', level: 2 },
      { id: 'topology-1', text: 'Topology', level: 2 },
    ]);

    const htmlBlocks = parsed.blocks.filter((b) => b.kind === 'html');
    const joinedHtml = htmlBlocks.map((b) => b.html).join('\n');
    const allEmbeds = htmlBlocks.flatMap((b) => (b.embeds ? Object.values(b.embeds) : []));
    const callouts = allEmbeds.filter((e) => e.kind === 'callout');
    expect(callouts.map((c) => c.calloutType)).toEqual(['note', 'warning']);
    expect(callouts[0]?.bodyHtml).toContain('<strong>context</strong>');
    expect(callouts[1]?.bodyHtml).toContain('Watch out for restarts.');
    expect(joinedHtml).toContain('<blockquote>');
    const tables = allEmbeds.filter((e) => e.kind === 'table');
    expect(tables).toHaveLength(1);
    expect(tables[0]?.headers.map((h) => h.align)).toEqual(['left', 'right', null]);
    expect(tables[0]?.headers.map((h) => h.html)).toEqual(['Service', 'Port', 'Notes']);
    expect(tables[0]?.rows[0]?.map((c) => c.html)).toEqual(['eri', '8080', 'Ingress']);
    expect(joinedHtml).toContain('href="#/guide/runbooks/deploy?id=step-1"');
    expect(joinedHtml).toContain('href="#/guide/index?id=topology"');
    expect(joinedHtml).toContain('href="#/gitops"');
    expect(joinedHtml).toContain('href="./guide/files/spec.yaml"');
    expect(joinedHtml).toContain('target="_blank"');
    expect(joinedHtml).toContain('rel="noopener noreferrer"');
    expect(joinedHtml).not.toContain('javascript:');
    expect(joinedHtml).toContain('src="./guide/img/map.png"');
    expect(joinedHtml).toContain('src="https://example.com/a.png"');
    expect(joinedHtml).toContain('id="topology-1"');

    const codeBlock = parsed.blocks.find((b) => b.kind === 'code');
    expect(codeBlock?.lang).toBe('bash');
    expect(codeBlock?.highlightedHtml).toContain('hljs-');

    const mermaidBlock = parsed.blocks.find((b) => b.kind === 'mermaid');
    expect(mermaidBlock?.code).toContain('flowchart LR');
  });

  it('sets hasMermaid false when no mermaid fences exist', () => {
    const parsed = parseMarkdownDocument('Hello **world**', 'README.md');
    expect(parsed.title).toBeNull();
    expect(parsed.hasMermaid).toBe(false);
    expect(parsed.blocks).toHaveLength(1);
  });

  it('covers empty callout body, query-id links, empty images, plain code fences, and whitespace blocks', () => {
    const md = [
      '> [!TIP]',
      '',
      '> - quoted list item',
      '',
      'See [Target](guide.md?id=intro), [Query](guide.md?foo=bar#sec), [RootAsset](/assets/spec.yaml), [Root](/top.md), [Self](#), [BadRel](../outside.md).',
      '',
      '![Empty]()',
      '',
      '![Rel](./relative.png)',
      '',
      '```',
      'plain text block',
      '```',
    ].join('\n');

    const parsed = parseMarkdownDocument(md, 'README.md');
    const htmlBlocks = parsed.blocks.filter((b) => b.kind === 'html');
    const html = htmlBlocks.map((b) => b.html).join('\n');
    const tipCallout = htmlBlocks
      .flatMap((b) => (b.embeds ? Object.values(b.embeds) : []))
      .find((e) => e.kind === 'callout');
    expect(tipCallout?.kind).toBe('callout');
    if (tipCallout?.kind === 'callout') {
      expect(tipCallout.calloutType).toBe('tip');
      expect(tipCallout.bodyHtml).toBe('');
    }
    expect(html).toContain('href="#/guide?id=intro"');
    expect(html).toContain('href="#/top"');
    expect(html).toContain('Empty');
    expect(html).not.toContain('alt="Empty"');
    expect(html).toContain('BadRel');
    expect(html).not.toContain('outside');

    // Relative asset traversal above root is rejected, and parent-dir resolution preserves query/fragment suffixes.
    const nested = parseMarkdownDocument(
      '![Shared](../shared/logo.svg) ![Dot](../..) ![Escape](../../../bad.png) [Spec](../spec.yaml?v=2) [Report](/assets/report.pdf#page=3) [Both](data.json?rev=1#top) [BadAsset](../../../escape.yaml?v=2)\n\n## Build & Deploy\n\n## Links\n\n## Title\n\n<h2 id="location">Raw</h2>',
      'guide/sub/doc.md',
    );
    const nestedHtml = nested.blocks
      .filter((b) => b.kind === 'html')
      .map((b) => b.html)
      .join('\n');
    expect(nestedHtml).toContain('src="./guide/shared/logo.svg"');
    expect(nestedHtml).not.toContain('alt="Dot"');
    expect(nestedHtml).toContain('href="./guide/spec.yaml?v=2"');
    expect(nestedHtml).toContain('href="/assets/report.pdf#page=3"');
    expect(nestedHtml).toContain('href="./guide/sub/data.json?rev=1#top"');
    expect(nestedHtml).toContain('BadAsset');
    expect(nestedHtml).not.toContain('escape.yaml');
    expect(nestedHtml).not.toContain('bad.png');
    expect(nested.headings.map((h) => ({ text: h.text, id: h.id }))).toEqual([
      { text: 'Build & Deploy', id: 'build-deploy' },
      { text: 'Links', id: 'links' },
      { text: 'Title', id: 'title' },
    ]);
    expect(nestedHtml).toContain('id="links"');
    expect(nestedHtml).toContain('id="title"');
    expect(nestedHtml).not.toContain('id="location"');

    const code = parsed.blocks.find((b) => b.kind === 'code');
    expect(code?.lang).toBe('');
    expect(code?.highlightedHtml).toBe('plain text block');
  });

  it('extracts searchable plain text and builds centered snippets', () => {
    const text = extractSearchText(
      '# Architecture\n\n```mermaid\nA-->B\n```\n\nThe **control plane** coordinates `eri` and [haro](haro.md).',
    );
    expect(text).not.toContain('A-->B');
    expect(text).toContain('control plane');
    expect(text).toContain('eri');
    expect(text).toContain('haro');

    expect(buildSearchSnippet('', 'foo')).toBe('');
    expect(buildSearchSnippet('Short text here', 'text', 100)).toBe('Short text here');
    const twoTermText = `early-alpha ${'middle '.repeat(30)}late-gamma ${'tail '.repeat(20)}`;
    const earliestSnippet = buildSearchSnippet(twoTermText, 'late-gamma early-alpha', 80);
    expect(earliestSnippet).toContain('early-alpha');
    expect(earliestSnippet).not.toContain('late-gamma');
    expect(earliestSnippet.startsWith('…')).toBe(false);
    expect(earliestSnippet.endsWith('…')).toBe(true);
    expect(parseMarkdownDocument('   \n\n   ', 'README.md').blocks).toEqual([]);
    const long = `${'alpha '.repeat(25)}needle-keyword ${'omega '.repeat(25)}`;
    const snippet = buildSearchSnippet(long, 'needle-keyword', 80);
    expect(snippet).toContain('needle-keyword');
    expect(snippet.startsWith('…')).toBe(true);
    expect(snippet.endsWith('…')).toBe(true);
    expect(buildSearchSnippet(`start-hit ${'alpha '.repeat(30)}`, 'start-hit', 40).startsWith('…')).toBe(false);
    expect(buildSearchSnippet(`${'alpha '.repeat(30)} end-hit`, 'end-hit', 60).endsWith('…')).toBe(false);
    expect(buildSearchSnippet(long, 'missing', 40).endsWith('…')).toBe(true);
  });

  it('captures nested code and mermaid fences inside lists and blockquotes as embeds', () => {
    const md = [
      '- Step 1:',
      '',
      '  ```mermaid',
      '  graph TD',
      '    A --> B',
      '  ```',
      '',
      '> [!NOTE]',
      '> ```ts',
      '> const n = 1;',
      '> ```',
      '>',
      '> ```',
      '> plain nested',
      '> ```',
    ].join('\n');

    const parsed = parseMarkdownDocument(md, 'README.md');
    expect(parsed.hasMermaid).toBe(true);
    const htmlBlock = parsed.blocks.find((b) => b.kind === 'html');
    expect(htmlBlock?.embeds).toBeDefined();
    const embeds = Object.values(htmlBlock!.embeds!);
    expect(embeds).toHaveLength(4);
    const mermaid = embeds.find((e) => e.kind === 'mermaid');
    const callout = embeds.find((e) => e.kind === 'callout');
    const tsCode = embeds.find((e) => e.kind === 'code' && e.lang === 'ts');
    const plainCode = embeds.find((e) => e.kind === 'code' && e.lang === '');
    expect(mermaid?.code).toContain('graph TD');
    expect(callout?.kind).toBe('callout');
    expect(tsCode?.kind).toBe('code');
    expect(plainCode?.kind).toBe('code');
    if (tsCode?.kind === 'code' && plainCode?.kind === 'code') {
      expect(tsCode.highlightedHtml).toContain('hljs-keyword');
      expect(plainCode.highlightedHtml).toBe('plain nested');
    }
    expect(htmlBlock?.html).toContain(`data-doc-embed="${mermaid!.id}"`);
    expect(htmlBlock?.html).toContain(`data-doc-embed="${callout!.id}"`);
    if (callout?.kind === 'callout') {
      expect(callout.bodyHtml).toContain(`data-doc-embed="${tsCode!.id}"`);
      expect(callout.bodyHtml).toContain(`data-doc-embed="${plainCode!.id}"`);
    }
  });

  it('parses documents with nested fences when crypto.randomUUID is unavailable (plain HTTP)', () => {
    const originalRandomUUID = globalThis.crypto.randomUUID;
    Object.defineProperty(globalThis.crypto, 'randomUUID', {
      configurable: true,
      value: undefined,
    });
    try {
      const parsed = parseMarkdownDocument('- Item\n\n  ```ts\n  const ok = true;\n  ```', 'README.md');
      const htmlBlock = parsed.blocks.find((b) => b.kind === 'html');
      expect(htmlBlock?.embeds).toBeDefined();
      expect(Object.keys(htmlBlock!.embeds!)).toHaveLength(1);
    } finally {
      Object.defineProperty(globalThis.crypto, 'randomUUID', {
        configurable: true,
        value: originalRandomUUID,
      });
    }
  });
});
