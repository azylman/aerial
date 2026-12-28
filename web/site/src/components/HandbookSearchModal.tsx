import { useEffect, useMemo, useRef, useState } from 'react';
import { Combobox, Dialog, EmptyState, cn } from '@aerial/ui';
import {
  type HandbookSearchDocument,
  type HandbookSearchHit,
  searchHandbook,
  tokenizeSearchQuery,
} from '../data/handbookSearch';

export interface HandbookSearchModalProps {
  readonly isOpen: boolean;
  readonly onClose: () => void;
  readonly searchIndex?: readonly HandbookSearchDocument[];
}

export function HandbookSearchModal({
  isOpen,
  onClose,
  searchIndex,
}: HandbookSearchModalProps) {
  const [query, setQuery] = useState('');
  const [wasOpen, setWasOpen] = useState(false);
  const [returnFocusEl, setReturnFocusEl] = useState<HTMLElement | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  if (isOpen !== wasOpen) {
    setWasOpen(isOpen);
    if (isOpen) {
      setReturnFocusEl(
        document.activeElement instanceof HTMLElement ? document.activeElement : null,
      );
      setQuery('');
    }
  }

  const tokens = useMemo(() => tokenizeSearchQuery(query), [query]);
  const results = useMemo<readonly HandbookSearchHit[]>(
    () => searchHandbook(query, searchIndex),
    [query, searchIndex],
  );

  useEffect(() => {
    if (!isOpen && returnFocusEl) {
      returnFocusEl.focus();
      setReturnFocusEl(null);
    }
  }, [isOpen, returnFocusEl]);

  const navigateToHit = (hit: HandbookSearchHit) => {
    if (window.location.hash === hit.href) {
      document.getElementById(`section-${hit.sectionId}`)?.scrollIntoView?.({ behavior: 'smooth' });
    } else {
      window.location.hash = hit.href;
    }
    onCloseRef.current();
  };

  const hasQuery = tokens.length > 0;
  const statusText = !hasQuery
    ? 'Type to search across all Docs pages.'
    : results.length === 0
      ? `No results for "${query.trim()}"`
      : results.length === 1
        ? `1 result for "${query.trim()}"`
        : `${results.length} results for "${query.trim()}"`;

  return (
    <Dialog.Root
      open={isOpen}
      onOpenChange={(open) => {
        if (!open) {
          onCloseRef.current();
        }
      }}
    >
      <Dialog.Portal>
        <Dialog.Backdrop
          data-testid="handbook-search-backdrop"
          className="z-[1200] bg-[rgb(var(--ae-canvas-rgb)/0.72)] backdrop-blur-[6px]"
        />
        <Dialog.Popup
          initialFocus={inputRef}
          finalFocus={() => returnFocusEl ?? false}
          aria-label="Search docs"
          data-testid="handbook-search-dialog"
          className="top-[1rem] z-[1201] max-h-[85vh] w-[min(680px,calc(100vw-1.3rem))] translate-y-0 overflow-hidden bg-[var(--ae-glass-card)] p-0 backdrop-blur-md sm:top-[4.5rem] sm:max-h-[min(76vh,640px)] sm:w-[min(680px,calc(100vw-2rem))]"
        >
          <Combobox.Root<HandbookSearchHit, false>
            inline
            open
            autoHighlight
            filter={() => true}
            items={results}
            value={null}
            inputValue={query}
            onInputValueChange={(nextQuery) => setQuery(nextQuery)}
            onValueChange={(hit) => {
              if (hit) {
                navigateToHit(hit);
              }
            }}
          >
            <div className="flex items-center gap-[0.65rem] border-b border-border bg-surface px-4 py-[0.85rem]">
              <svg
                className="shrink-0 text-ink-muted"
                width="18"
                height="18"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="2"
                strokeLinecap="round"
                strokeLinejoin="round"
                aria-hidden="true"
              >
                <circle cx="11" cy="11" r="8" />
                <line x1="21" y1="21" x2="16.65" y2="16.65" />
              </svg>
              <Combobox.Input
                ref={inputRef}
                autoFocus
                placeholder="Search Docs pages, commands, or concepts..."
                aria-label="Search docs query"
                data-testid="handbook-search-palette-input"
                className="h-auto min-w-0 flex-1 rounded-none border-none bg-transparent px-0 text-base leading-[1.4] text-ink shadow-none outline-none placeholder:text-ink-muted hover:border-none focus-visible:border-none focus-visible:ring-0"
              />
              <Dialog.Close
                aria-label="Close search"
                data-testid="handbook-search-close"
                className="h-auto shrink-0 rounded-[0.3rem] border border-border bg-surface-elevated px-2 py-[0.2rem] font-mono text-xs font-normal text-ink-muted hover:border-accent hover:bg-surface-elevated hover:text-ink"
              >
                Esc
              </Dialog.Close>
            </div>

            <div
              className="border-b border-border bg-surface-elevated px-4 py-[0.4rem] text-xs text-ink-muted"
              role="status"
              aria-live="polite"
              data-testid="handbook-search-status"
            >
              {statusText}
            </div>

            <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-2">
              {!hasQuery ? (
                <EmptyState
                  variant="inline"
                  size="md"
                  layout="vertical"
                  data-testid="handbook-search-initial"
                  description="Search across all 30 Docs pages by topic, command, config key, or service concept. Multi-word queries match sections containing every term."
                  className="px-5 py-8 text-center"
                />
              ) : (
                <Combobox.Empty className="p-0">
                  <EmptyState
                    variant="inline"
                    size="md"
                    layout="vertical"
                    data-testid="handbook-search-empty"
                    title="No matching Docs sections found."
                    description="Try fewer keywords or a broader technical term."
                    className="px-5 py-8 text-center"
                  />
                </Combobox.Empty>
              )}
              <Combobox.List
                aria-label="Docs search results"
                data-testid={hasQuery && results.length > 0 ? 'handbook-search-results' : undefined}
                className={cn(
                  'flex max-h-none flex-col gap-1 overflow-visible p-0',
                  (!hasQuery || results.length === 0) && 'hidden',
                )}
              >
                {(hit: HandbookSearchHit) => {
                  const idx = results.indexOf(hit);
                  return (
                    <Combobox.Item
                      key={`${hit.categoryId}/${hit.pageId}#${hit.sectionId}`}
                      value={hit}
                      data-testid={`handbook-search-item-${idx}`}
                      className="rounded-lg border border-transparent px-3 py-[0.65rem] text-ink transition-[background-color,border-color] duration-120 ease-out data-[highlighted]:border-[rgb(var(--ae-accent-rgb)/0.55)] data-[highlighted]:bg-surface-elevated data-[highlighted]:text-ink"
                    >
                      <div className="flex flex-col gap-[0.2rem] whitespace-normal">
                        <span className="text-xs font-semibold text-accent">
                          {hit.categoryNumber}. {hit.categoryTitle} &rsaquo; {hit.pageTitle}
                        </span>
                        <span className="text-[0.925rem] font-bold text-ink">
                          {hit.sectionTitle}
                        </span>
                        <span className="break-words text-[0.825rem] leading-[1.45] text-ink-muted [&_mark]:rounded-[0.2rem] [&_mark]:bg-[rgb(var(--ae-accent-rgb)/0.22)] [&_mark]:px-[0.2rem] [&_mark]:py-[0.05rem] [&_mark]:font-bold [&_mark]:text-ink">
                          {hit.snippetSegments.map((seg, segIdx) =>
                            seg.match ? (
                              <mark key={segIdx}>{seg.text}</mark>
                            ) : (
                              <span key={segIdx}>{seg.text}</span>
                            ),
                          )}
                        </span>
                      </div>
                      <Combobox.ItemIndicator className="hidden" />
                    </Combobox.Item>
                  );
                }}
              </Combobox.List>
            </div>
          </Combobox.Root>

          <div
            className="flex flex-wrap items-center gap-[0.65rem] border-t border-border bg-surface-elevated px-4 py-2 text-xs text-ink-muted sm:gap-4 [&_kbd]:mr-[0.2rem] [&_kbd]:inline-block [&_kbd]:rounded-[0.2rem] [&_kbd]:border [&_kbd]:border-border [&_kbd]:bg-surface [&_kbd]:px-[0.3rem] [&_kbd]:py-[0.05rem] [&_kbd]:text-[0.7rem] [&_kbd]:text-ink"
            aria-hidden="true"
          >
            <span>
              <kbd>&uarr;</kbd>
              <kbd>&darr;</kbd> Navigate
            </span>
            <span>
              <kbd>&crarr;</kbd> Open section
            </span>
            <span>
              <kbd>Esc</kbd> Close
            </span>
          </div>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
