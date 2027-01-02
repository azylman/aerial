import { Badge, Card, Dialog, SearchInput, Spinner, Text } from '@aerial/ui';
import { useEffect, useId, useMemo, useRef, useState } from 'react';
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

export function SearchDialog({ open, onOpenChange, docs, onSelect }: SearchDialogProps) {
  const listboxId = useId();
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const [indexing, setIndexing] = useState(false);
  const [indexedDocs, setIndexedDocs] = useState<readonly IndexedDoc[]>([]);
  const cacheRef = useRef<Map<string, IndexedDoc>>(new Map());
  const inputRef = useRef<HTMLInputElement>(null);
  const optionRefs = useRef<Map<string, HTMLElement>>(new Map());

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
  const isInitialIndexing = indexing && indexedDocs.length === 0;
  const hasResults = !isInitialIndexing && results.length > 0;
  const activeOptionId = hasResults ? `${listboxId}-option-${clampedIndex}` : undefined;

  useEffect(() => {
    if (!open || !activeOptionId) {
      return;
    }
    const el = optionRefs.current.get(activeOptionId);
    if (el && typeof el.scrollIntoView === 'function') {
      el.scrollIntoView({ block: 'nearest' });
    }
  }, [open, activeOptionId]);

  const selectDoc = (doc: IndexedDoc) => {
    onSelect(toDocHash(doc.filePath));
    onOpenChange(false);
  };

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Backdrop />
        <Dialog.Popup size="lg" initialFocus={inputRef}>
          <Dialog.Header className="items-center gap-3">
            <Dialog.Title className="sr-only">Search documentation</Dialog.Title>
            <SearchInput
              ref={inputRef}
              role="combobox"
              aria-autocomplete="list"
              aria-expanded={hasResults}
              aria-controls={hasResults ? listboxId : undefined}
              aria-activedescendant={activeOptionId}
              aria-label="Search docs"
              placeholder="Search documentation…"
              value={query}
              onValueChange={(value) => {
                setQuery(value);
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
                } else if (event.key === 'Home' && hasResults) {
                  event.preventDefault();
                  setActiveIndex(0);
                } else if (event.key === 'End' && hasResults) {
                  event.preventDefault();
                  setActiveIndex(results.length - 1);
                } else if (event.key === 'Enter') {
                  const chosen = results[clampedIndex];
                  if (chosen) {
                    event.preventDefault();
                    selectDoc(chosen.doc);
                  }
                }
              }}
              className="min-w-0 flex-1"
            />
            <Dialog.Close aria-label="Close search" />
          </Dialog.Header>

          <Dialog.Body>
            {isInitialIndexing ? (
              <div className="flex items-center justify-center gap-2 py-8" role="status">
                <Spinner size="sm" />
                <Text as="span" size="xs" tone="muted">
                  Indexing documentation…
                </Text>
              </div>
            ) : results.length === 0 ? (
              <div
                role="status"
                aria-live="polite"
                className="flex min-w-0 items-center gap-2.5 px-3 py-2.5 text-left"
              >
                <div className="min-w-0 flex-1 space-y-1">
                  <Text as="div" size="xs" weight="semibold">
                    No matching documents
                  </Text>
                  <Text size="xs" tone="muted" className="break-words">
                    {query.trim()
                      ? `No results found for "${query.trim()}".`
                      : 'No documentation pages are available to search.'}
                  </Text>
                </div>
              </div>
            ) : (
              <ul id={listboxId} role="listbox" aria-label="Search results" className="space-y-1">
                {results.map((hit, idx) => {
                  const isActive = idx === clampedIndex;
                  const optionId = `${listboxId}-option-${idx}`;
                  return (
                    <Card
                      key={hit.doc.filePath}
                      id={optionId}
                      role="option"
                      aria-selected={isActive}
                      interactive
                      selected={isActive}
                      padding="none"
                      className="w-full"
                      ref={(node) => {
                        if (node) {
                          optionRefs.current.set(optionId, node);
                        } else {
                          optionRefs.current.delete(optionId);
                        }
                      }}
                      onMouseEnter={() => setActiveIndex(idx)}
                      onMouseDown={(event) => {
                        // Keep keyboard focus on the combobox input when selecting with pointer.
                        event.preventDefault();
                      }}
                      onClick={() => selectDoc(hit.doc)}
                      render={<li />}
                    >
                      <div className="flex min-w-0 flex-col gap-0.5 px-4 py-3">
                        <div className="flex min-w-0 items-center gap-2">
                          <Text as="span" size="sm" weight="medium" truncate className="min-w-0">
                            {hit.doc.title}
                          </Text>
                          {hit.doc.section ? (
                            <Badge tone="neutral" className="shrink-0">
                              {hit.doc.section}
                            </Badge>
                          ) : null}
                        </div>
                        {hit.snippet ? (
                          <Text size="xs" tone="muted" className="line-clamp-2">
                            {hit.snippet}
                          </Text>
                        ) : null}
                      </div>
                    </Card>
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
