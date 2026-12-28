import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  fetchMarkdownFile,
  fetchSidebar,
  flattenDocLinks,
  formatDocTitle,
  isSafeDocPath,
  normalizeDocPath,
  parseHashRoute,
  parseSidebar,
  resolveDocUrl,
  resolveRelativeDocPath,
  toDocHash,
} from './sidebar';

afterEach(() => {
  vi.restoreAllMocks();
});

describe('hash route resolution', () => {
  it('normalizes Docsify hash routes cleanly', () => {
    expect(parseHashRoute('')).toEqual({ filePath: 'README.md', anchorId: null });
    expect(parseHashRoute('#')).toEqual({ filePath: 'README.md', anchorId: null });
    expect(parseHashRoute('#/')).toEqual({ filePath: 'README.md', anchorId: null });
    expect(parseHashRoute('#/architecture')).toEqual({
      filePath: 'architecture.md',
      anchorId: null,
    });
    expect(parseHashRoute('#/architecture.md')).toEqual({
      filePath: 'architecture.md',
      anchorId: null,
    });
    expect(parseHashRoute('#/architecture?id=section-slug')).toEqual({
      filePath: 'architecture.md',
      anchorId: 'section-slug',
    });
    expect(parseHashRoute('#/runbooks/deploy')).toEqual({
      filePath: 'runbooks/deploy.md',
      anchorId: null,
    });
    expect(parseHashRoute('#/runbooks/deploy/')).toEqual({
      filePath: 'runbooks/deploy/README.md',
      anchorId: null,
    });
    expect(parseHashRoute('#/runbooks/deploy.md?id=step-2')).toEqual({
      filePath: 'runbooks/deploy.md',
      anchorId: 'step-2',
    });
  });

  it('rejects unsafe paths and handles malformed URI encoding', () => {
    expect(isSafeDocPath('../secret.md')).toBe(false);
    expect(isSafeDocPath('foo\\bar.md')).toBe(false);
    expect(isSafeDocPath('foo\0bar.md')).toBe(false);
    expect(isSafeDocPath('javascript:alert(1)')).toBe(false);
    expect(isSafeDocPath('https://example.com/a.md')).toBe(false);
    expect(isSafeDocPath('runbooks/deploy.md')).toBe(true);

    expect(normalizeDocPath('../../etc/passwd')).toBe('README.md');
    expect(normalizeDocPath('././')).toBe('README.md');
    expect(normalizeDocPath('%E0%A4%A')).toBe('%E0%A4%A.md');
    expect(normalizeDocPath('guide/my%20page')).toBe('guide/my page.md');
  });

  it('resolves doc URLs relative to ./ for root and subpath deployments', () => {
    expect(resolveDocUrl('README.md')).toBe('./README.md');
    expect(resolveDocUrl('architecture')).toBe('./architecture.md');
    expect(resolveDocUrl('runbooks/deploy.md')).toBe('./runbooks/deploy.md');
    expect(resolveDocUrl('guide/my page.md')).toBe('./guide/my%20page.md');
  });

  it('formats canonical Docsify hashes', () => {
    expect(toDocHash('README.md')).toBe('#/');
    expect(toDocHash('README.md', 'intro')).toBe('#/?id=intro');
    expect(toDocHash('architecture.md')).toBe('#/architecture');
    expect(toDocHash('architecture.md', 'my section')).toBe('#/architecture?id=my%20section');
    expect(toDocHash('runbooks/README.md')).toBe('#/runbooks/');
    expect(toDocHash('runbooks/deploy.md')).toBe('#/runbooks/deploy');
    expect(toDocHash('guide.markdown')).toBe('#/guide.markdown');
  });

  it('resolves relative doc links against the current file', () => {
    expect(resolveRelativeDocPath('runbooks/deploy.md', 'rollback.md')).toBe('runbooks/rollback.md');
    expect(resolveRelativeDocPath('runbooks/deploy.md', '../architecture.md')).toBe('architecture.md');
    expect(resolveRelativeDocPath('runbooks/deploy.md', '/overview.md')).toBe('overview.md');
    expect(resolveRelativeDocPath('runbooks/deploy.md', './sub/')).toBe('runbooks/sub/README.md');
    expect(resolveRelativeDocPath('README.md', '../outside.md')).toBeNull();
    expect(resolveRelativeDocPath('README.md', 'https://example.com')).toBeNull();
    expect(resolveRelativeDocPath('README.md', '')).toBeNull();
    expect(resolveRelativeDocPath('README.md', './same.md')).toBe('same.md');
    expect(resolveRelativeDocPath('README.md', './')).toBeNull();
  });
});

describe('sidebar parsing', () => {
  it('parses headings, sections, nested lists, internal links, and external links', () => {
    const md = [
      '# Core Docs',
      '* [Overview](README.md)',
      '* [Architecture](architecture.md#topology)',
      '* **Operations**',
      '  - [Deploy](runbooks/deploy.md?id=steps)',
      '  - [Status](https://status.example.com)',
      '  - [Unsafe](javascript:alert(1))',
      '  - ',
      '',
      '## Reference',
      '- [Observability](observability)',
      '  - [Nested Sub](sub/page.md)',
      'plain text ignored',
    ].join('\n');

    const nodes = parseSidebar(md);
    expect(nodes).toHaveLength(2);
    expect(nodes[0]?.kind).toBe('section');
    expect(nodes[0]?.title).toBe('Core Docs');

    const links = flattenDocLinks(nodes);
    expect(links).toEqual([
      { title: 'Overview', filePath: 'README.md', section: 'Core Docs' },
      { title: 'Architecture', filePath: 'architecture.md', section: 'Core Docs' },
      { title: 'Deploy', filePath: 'runbooks/deploy.md', section: 'Operations' },
      { title: 'Observability', filePath: 'observability.md', section: 'Reference' },
      { title: 'Nested Sub', filePath: 'sub/page.md', section: 'Reference' },
    ]);
  });

  it('handles root-level links without headings', () => {
    const nodes = parseSidebar('* [Overview](README.md)\n* [Overview Dup](README.md)');
    expect(nodes).toHaveLength(2);
    expect(flattenDocLinks(nodes)).toEqual([
      { title: 'Overview', filePath: 'README.md', section: null },
    ]);
  });

  it('handles nested links beneath a link item and ignores query-only or empty-anchor edge cases', () => {
    const md = [
      '* [Parent](parent.md)',
      '\t* [Child](child.md?id=sec#ignored)',
      '  * [Hash Only](#local)',
      '  * [Bad Link](javascript:void(0))',
      '  * [Unsafe Data](data:text/html,test)',
      '  * [Order](order.md#first?id=second)',
      '  * ',
      '  * **Plain Section**',
      '    * [Deep](deep.md)',
      '* [Back To Top](top.md)',
    ].join('\n');
    const nodes = parseSidebar(md);
    expect(nodes).toHaveLength(2);
    const links = flattenDocLinks(nodes);
    expect(links.map((l) => l.filePath)).toEqual([
      'parent.md',
      'child.md',
      'README.md',
      'order.md',
      'deep.md',
      'top.md',
    ]);
    const collectLinks = (
      items: ReturnType<typeof parseSidebar>,
    ): Array<{ title: string; href: string }> =>
      items.flatMap((item) =>
        item.kind === 'link'
          ? [{ title: item.title, href: item.href }, ...collectLinks([...item.children])]
          : collectLinks([...item.children]),
      );
    const allLinks = collectLinks(nodes);
    expect(allLinks.map((l) => l.title)).not.toContain('Unsafe Data');
    expect(allLinks.map((l) => l.title)).not.toContain('Bad Link');
    expect(allLinks.find((l) => l.title === 'Order')?.href).toBe('#/order?id=second');
  });

  it('formats fallback titles cleanly', () => {
    expect(formatDocTitle('README.md')).toBe('Overview');
    expect(formatDocTitle('runbooks/deploy-flow.md')).toBe('Deploy Flow');
    expect(formatDocTitle('observability_setup')).toBe('Observability Setup');
  });
});

describe('fetch helpers', () => {
  it('fetches markdown files and handles 404, HTML SPA fallback, errors, and AbortError', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch');

    fetchMock.mockResolvedValueOnce(
      new Response('# Hello', { status: 200, headers: { 'content-type': 'text/markdown' } }),
    );
    expect(await fetchMarkdownFile('README.md')).toEqual({ status: 'ok', content: '# Hello' });
    expect(fetchMock).toHaveBeenCalledWith('./README.md', undefined);

    fetchMock.mockResolvedValueOnce({
      ok: true,
      status: 200,
      headers: new Headers(),
      text: async () => '# NoHeader',
    } as Response);
    expect(await fetchMarkdownFile('no-header.md')).toEqual({ status: 'ok', content: '# NoHeader' });

    fetchMock.mockResolvedValueOnce(new Response('Not found', { status: 404 }));
    expect(await fetchMarkdownFile('missing.md')).toEqual({ status: 'not_found' });

    fetchMock.mockResolvedValueOnce(
      new Response('<!DOCTYPE html><html></html>', {
        status: 200,
        headers: { 'content-type': 'text/html' },
      }),
    );
    expect(await fetchMarkdownFile('spa-fallback.md')).toEqual({ status: 'not_found' });

    fetchMock.mockResolvedValueOnce(
      new Response('<!doctype html><html><body>SPA</body></html>', {
        status: 200,
        headers: { 'content-type': 'text/plain' },
      }),
    );
    expect(await fetchMarkdownFile('html-body.md')).toEqual({ status: 'not_found' });

    fetchMock.mockResolvedValueOnce(new Response('boom', { status: 500 }));
    expect(await fetchMarkdownFile('broken.md')).toEqual({
      status: 'error',
      message: 'Failed to load broken.md (HTTP 500)',
    });

    fetchMock.mockRejectedValueOnce(new Error('network down'));
    expect(await fetchMarkdownFile('offline.md')).toEqual({
      status: 'error',
      message: 'network down',
    });

    fetchMock.mockRejectedValueOnce('weird');
    expect(await fetchMarkdownFile('weird.md')).toEqual({
      status: 'error',
      message: 'Failed to load weird.md',
    });

    const controller = new AbortController();
    fetchMock.mockRejectedValueOnce(new DOMException('aborted', 'AbortError'));
    await expect(fetchMarkdownFile('aborted.md', controller.signal)).rejects.toThrow('aborted');
  });

  it('fetches and parses _sidebar.md with graceful empty fallback', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch');

    fetchMock.mockResolvedValueOnce(
      new Response('* [Overview](README.md)', {
        status: 200,
        headers: { 'content-type': 'text/markdown' },
      }),
    );
    const nodes = await fetchSidebar();
    expect(nodes).toHaveLength(1);
    expect(nodes[0]?.title).toBe('Overview');

    fetchMock.mockResolvedValueOnce(new Response('nope', { status: 404 }));
    expect(await fetchSidebar()).toEqual([]);
  });
});
