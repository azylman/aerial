import { Dialog, EmptyState, Spinner, cn } from '@aerial/ui';
import { useEffect, useMemo, useRef, useState } from 'react';
import { buildSearchSnippet, extractSearchText } from '../markdown';
import { fetchMarkdownFile, formatDocTitle, toDocHash, type SidebarDocLink } from '../sidebar';

export interface SearchDialogProps {
  readonly open: boolean;
  readonly onOpenChange: (open: boolean) => void;
  readonly docs: readonly SidebarDocLink[];
  readonly onSelect: (href: string) => void;
}

interface IndexedDoc {
  readonly filePath: string;
  readonly title: string;
  readonly section: string | null;
  readonly text: string;
  readonly haystack: string;
  readonly titleLower: string;
}

interface SearchHit {
  readonly doc: IndexedDoc;
  readonly snippet: string;
  readonly score: number;
}

const SEARCH_ICON = (
  <svg aria-hidden="true" className="size-4 shrink-0 text-ink-muted" viewBox="0 0 24 24" fill="none">
    <circle cx="11" cy="11" r="7" stroke="currentColor" strokeWidth="1.75" />
    <path d="m20 20-3.5-3.5" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
  </svg>
);

export function SearchDialog({ open, onOpenChange, docs, onSelect }: SearchDialogProps) {
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const [indexing, setIndexing] = useState(false);
  const [indexedDocs, setIndexedDocs] = useState<readonly IndexedDoc[]>([]);
  const cacheRef = useRef<Map<string, IndexedDoc>>(new Map());
  const inputRef = useRef<HTMLInputElement>(null);

  const docsToIndex = useMemo(() => {
    const byPath = new Map<string, SidebarDocLink>();
    byPath.set('README.md', { title: 'Overview', filePath: 'README.md', section: null });
    for (const doc of docs) {
      byPath.set(doc.filePath, doc);
    }
    return Array.from(byPath.values());
  }, [docs]);

  useEffect(() => {
    if (!open) {
      return;
    }

    const controller = new AbortController();
    const missing = docsToIndex.filter((doc) => !cacheRef.current.has(doc.filePath));
    if (missing.length === 0) {
      setIndexedDocs(
        docsToIndex
          .map((doc) => cacheRef.current.get(doc.filePath))
          .filter((entry): entry is IndexedDoc => entry !== undefined),
      );
      setIndexing(false);
      return;
    }

    setIndexing(true);
    void (async () => {
      await Promise.all(
        missing.map(async (doc) => {
          try {
            const result = await fetchMarkdownFile(doc.filePath, controller.signal);
            if (result.status !== 'ok') {
              return;
            }
            const text = extractSearchText(result.content);
            const title = doc.title || formatDocTitle(doc.filePath);
            const titleLower = title.toLowerCase();
            const sectionLower = doc.section ? doc.section.toLowerCase() : '';
            cacheRef.current.set(doc.filePath, {
              filePath: doc.filePath,
              title,
              section: doc.section,
              text,
              titleLower,
              haystack: `${titleLower} ${sectionLower} ${doc.filePath.toLowerCase()} ${text.toLowerCase()}`,
            });
          } catch {
            // Ignored: fetchMarkdownFile only rejects on AbortError.
          }
        }),
      );
      if (controller.signal.aborted) {
        return;
      }
      setIndexedDocs(
        docsToIndex
          .map((doc) => cacheRef.current.get(doc.filePath))
          .filter((entry): entry is IndexedDoc => entry !== undefined),
      );
      setIndexing(false);
    })();

    return () => {
      controller.abort();
    };
  }, [open, docsToIndex]);

  useEffect(() => {
    if (open) {
      setQuery('');
      setActiveIndex(0);
    }
  }, [open]);

  const results = useMemo<readonly SearchHit[]>(() => {
    const trimmed = query.trim().toLowerCase();
    if (!trimmed) {
      return indexedDocs.slice(0, 8).map((doc) => ({
        doc,
        snippet: buildSearchSnippet(doc.text, '', 120),
        score: 0,
      }));
    }

    const terms = trimmed.split(/\s+/).filter(Boolean);
    const matches: SearchHit[] = [];

    for (const doc of indexedDocs) {
      if (!terms.every((term) => doc.haystack.includes(term))) {
        continue;
      }
      let score = 1;
      if (doc.titleLower.includes(trimmed)) {
        score += 10;
      }
      for (const term of terms) {
        if (doc.titleLower.includes(term)) {
          score += 3;
        }
      }
      matches.push({
        doc,
        snippet: buildSearchSnippet(doc.text, trimmed, 130),
        score,
      });
    }

    return matches.sort((a, b) => b.score - a.score || a.doc.title.localeCompare(b.doc.title));
  }, [indexedDocs, query]);

  const clampedIndex = results.length === 0 ? 0 : Math.min(activeIndex, results.length - 1);

  const selectDoc = (doc: IndexedDoc) => {
    onSelect(toDocHash(doc.filePath));
    onOpenChange(false);
  };

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Backdrop />
        <Dialog.Popup aria-label="Search documentation" className="w-[min(600px,calc(100vw-2rem))]">
          <Dialog.Header className="items-center gap-3 py-3">
            <Dialog.Title className="sr-only">Search documentation</Dialog.Title>
            {SEARCH_ICON}
            <input
              ref={inputRef}
              type="search"
              autoFocus
              aria-label="Search docs"
              placeholder="Search documentation..."
              value={query}
              onChange={(event) => {
                setQuery(event.target.value);
                setActiveIndex(0);
              }}
              onKeyDown={(event) => {
                if (event.key === 'ArrowDown') {
                  event.preventDefault();
                  setActiveIndex((prev) => (results.length === 0 ? 0 : (prev + 1) % results.length));
                } else if (event.key === 'ArrowUp') {
                  event.preventDefault();
                  setActiveIndex((prev) =>
                    results.length === 0 ? 0 : (prev - 1 + results.length) % results.length,
                  );
                } else if (event.key === 'Enter') {
                  const chosen = results[clampedIndex];
                  if (chosen) {
                    event.preventDefault();
                    selectDoc(chosen.doc);
                  }
                }
              }}
              className="min-w-0 flex-1 bg-transparent text-sm text-ink placeholder:text-ink-muted focus:outline-none"
            />
            <Dialog.Close aria-label="Close search" />
          </Dialog.Header>

          <Dialog.Body className="p-2">
            {indexing && indexedDocs.length === 0 ? (
              <div className="flex items-center justify-center gap-2 py-8 text-xs text-ink-muted" role="status">
                <Spinner size="sm" />
                <span>Indexing documentation...</span>
              </div>
            ) : results.length === 0 ? (
              <EmptyState
                variant="inline"
                size="sm"
                title="No matching documents"
                description={
                  query.trim()
                    ? `No results found for "${query.trim()}".`
                    : 'No documentation pages are available to search.'
                }
              />
            ) : (
              <ul role="listbox" aria-label="Search results" className="space-y-1">
                {results.map((hit, idx) => {
                  const isActive = idx === clampedIndex;
                  return (
                    <li key={hit.doc.filePath} role="option" aria-selected={isActive}>
                      <button
                        type="button"
                        onMouseEnter={() => setActiveIndex(idx)}
                        onClick={() => selectDoc(hit.doc)}
                        className={cn(
                          'flex w-full cursor-pointer flex-col gap-0.5 rounded-lg px-3 py-2.5 text-left transition-[background-color,color] duration-150 ease-out focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent motion-reduce:transition-none',
                          isActive
                            ? 'bg-accent/15 text-ink'
                            : 'text-ink hover:bg-surface-elevated',
                        )}
                      >
                        <div className="flex items-center gap-2">
                          <span className="min-w-0 truncate text-sm font-medium text-ink">
                            {hit.doc.title}
                          </span>
                          {hit.doc.section ? (
                            <span className="shrink-0 rounded border border-border bg-surface-elevated px-1.5 py-0.5 text-[10px] font-medium text-ink-muted">
                              {hit.doc.section}
                            </span>
                          ) : null}
                        </div>
                        {hit.snippet ? (
                          <p className="line-clamp-2 text-xs leading-4 text-ink-muted">
                            {hit.snippet}
                          </p>
                        ) : null}
                      </button>
                    </li>
                  );
                })}
              </ul>
            )}
          </Dialog.Body>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
