import { useEffect, useMemo, useRef, useState } from 'react';
import { Combobox, Dialog, Icon, Kbd, Text, cn } from '@aerial/ui';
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
        />
        <Dialog.Popup
          size="lg"
          flush
          initialFocus={inputRef}
          finalFocus={() => returnFocusEl}
          aria-label="Search docs"
          data-testid="handbook-search-dialog"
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
            <div className="flex items-center gap-2.5 border-b border-border bg-surface px-4 py-3.5">
              <span className="inline-flex shrink-0 text-ink-muted">
                <Icon name="search" size={18} />
              </span>
              <Combobox.Input
                ref={inputRef}
                autoFocus
                placeholder="Search Docs pages, commands, or concepts..."
                aria-label="Search docs query"
                data-testid="handbook-search-palette-input"
                className="min-w-0 flex-1"
              />
              <Dialog.Close
                aria-label="Close search"
                data-testid="handbook-search-close"
              >
                Esc
              </Dialog.Close>
            </div>

            <div
              className="border-b border-border bg-surface-elevated px-4 py-1.5"
              role="status"
              aria-live="polite"
              data-testid="handbook-search-status"
            >
              <Text as="span" size="xs" tone="muted">
                {statusText}
              </Text>
            </div>

            <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-2">
              {!hasQuery ? (
                <div
                  data-testid="handbook-search-initial"
                  className="flex min-w-0 flex-col items-center justify-center gap-3 px-4 py-3.5 text-center text-sm text-ink-muted"
                >
                  <Text size="sm" tone="muted" className="max-w-md">
                    Search across all 30 Docs pages by topic, command, config key, or service concept. Multi-word queries match sections containing every term.
                  </Text>
                </div>
              ) : (
                <Combobox.Empty>
                  <div
                    data-testid="handbook-search-empty"
                    className="flex min-w-0 flex-col items-center justify-center gap-3 px-4 py-3.5 text-center text-sm text-ink-muted"
                  >
                    <div className="max-w-md min-w-0 space-y-1">
                      <Text as="div" size="sm" weight="semibold">
                        No matching Docs sections found.
                      </Text>
                      <Text size="sm" tone="muted">
                        Try fewer keywords or a broader technical term.
                      </Text>
                    </div>
                  </div>
                </Combobox.Empty>
              )}
              <Combobox.List
                aria-label="Docs search results"
                data-testid={hasQuery && results.length > 0 ? 'handbook-search-results' : undefined}
                className={cn(
                  'flex max-h-none flex-col gap-1 overflow-visible',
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
                    >
                      <div className="flex flex-col gap-1 whitespace-normal">
                        <Text as="span" size="xs" tone="accent" weight="semibold">
                          {hit.categoryNumber}. {hit.categoryTitle} &rsaquo; {hit.pageTitle}
                        </Text>
                        <Text as="span" size="sm" weight="bold">
                          {hit.sectionTitle}
                        </Text>
                        <span className="break-words text-sm leading-normal text-ink-muted [&_mark]:rounded-sm [&_mark]:bg-accent-soft [&_mark]:px-1 [&_mark]:py-0.5 [&_mark]:font-bold [&_mark]:text-ink">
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
            className="flex flex-wrap items-center gap-2.5 border-t border-border bg-surface-elevated px-4 py-2 text-xs text-ink-muted sm:gap-4"
            aria-hidden="true"
          >
            <span className="inline-flex items-center gap-1">
              <Kbd>&uarr;</Kbd>
              <Kbd>&darr;</Kbd>
              <span>Navigate</span>
            </span>
            <span className="inline-flex items-center gap-1">
              <Kbd>&crarr;</Kbd>
              <span>Open section</span>
            </span>
            <span className="inline-flex items-center gap-1">
              <Kbd>Esc</Kbd>
              <span>Close</span>
            </span>
          </div>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
