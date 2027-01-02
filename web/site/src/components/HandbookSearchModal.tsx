import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Combobox, Dialog, Icon, Kbd, Separator, Text, cn } from '@aerial/ui';
import {
  type HandbookSearchDocument,
  type HandbookSearchHit,
  searchHandbook,
  tokenizeSearchQuery,
} from '../data/handbookSearch';
import { getScrollBehavior } from '../scrollBehavior';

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
  const inputRef = useRef<HTMLInputElement | null>(null);
  const returnFocusRef = useRef<HTMLElement | null>(null);
  const onCloseRef = useRef(onClose);

  const setInputNode = useCallback((node: HTMLInputElement | null) => {
    inputRef.current = node;
    if (node) {
      const active = document.activeElement;
      if (active instanceof HTMLElement && active !== node) {
        returnFocusRef.current = active;
      }
      node.focus();
    }
  }, []);

  useEffect(() => {
    onCloseRef.current = onClose;
  }, [onClose]);

  useEffect(() => {
    if (!isOpen && returnFocusRef.current) {
      const prev = returnFocusRef.current;
      returnFocusRef.current = null;
      if (prev.isConnected) {
        prev.focus();
      }
    }
  }, [isOpen]);

  if (isOpen !== wasOpen) {
    setWasOpen(isOpen);
    if (isOpen) {
      setQuery('');
    }
  }

  const tokens = useMemo(() => tokenizeSearchQuery(query), [query]);
  const results = useMemo<readonly HandbookSearchHit[]>(
    () => searchHandbook(query, searchIndex),
    [query, searchIndex],
  );

  const navigateToHit = (hit: HandbookSearchHit) => {
    if (window.location.hash === hit.href) {
      document.getElementById(`section-${hit.sectionId}`)?.scrollIntoView?.({
        behavior: getScrollBehavior(),
      });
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
            <Dialog.Header>
              <div className="flex min-w-0 flex-1 items-center gap-2.5">
                <span className="inline-flex shrink-0 text-ink-muted">
                  <Icon name="search" size={18} />
                </span>
                <Combobox.Input
                  ref={setInputNode}
                  placeholder="Search Docs pages, commands, or concepts…"
                  aria-label="Search docs query"
                  data-testid="handbook-search-palette-input"
                  className="min-w-0 flex-1"
                />
              </div>
              <Dialog.Close
                aria-label="Close search (Esc)"
                data-testid="handbook-search-close"
              >
                Esc
              </Dialog.Close>
            </Dialog.Header>

            <Combobox.Status
              role="status"
              aria-live="polite"
              data-testid="handbook-search-status"
            >
              {statusText}
            </Combobox.Status>
            <Separator />

            <div className="flex min-h-0 flex-1 flex-col overflow-hidden p-2">
              {!hasQuery ? (
                <div
                  data-testid="handbook-search-initial"
                  className="flex min-w-0 flex-col items-center justify-center gap-3 px-4 py-3.5 text-center"
                >
                  <Text size="sm" tone="muted" className="max-w-md">
                    Search across all 30 Docs pages by topic, command, config key, or service concept. Multi-word queries match sections containing every term.
                  </Text>
                </div>
              ) : (
                <Combobox.Empty>
                  <div
                    data-testid="handbook-search-empty"
                    className="flex min-w-0 flex-col items-center justify-center gap-3 px-4 py-3.5 text-center"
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
                  'flex flex-col gap-1',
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
                      <div className="flex min-w-0 flex-1 flex-col gap-1 whitespace-normal">
                        <Text as="span" size="xs" tone="accent" weight="semibold">
                          {hit.categoryNumber}. {hit.categoryTitle} &rsaquo; {hit.pageTitle}
                        </Text>
                        <Text as="span" size="sm" weight="bold" className="break-words">
                          {hit.sectionTitle}
                        </Text>
                        <Text as="span" size="sm" tone="muted" className="break-words">
                          {hit.snippetSegments.map((seg, segIdx) =>
                            seg.match ? (
                              <mark key={segIdx} className="rounded-md bg-accent-soft px-0.5 text-ink">
                                {seg.text}
                              </mark>
                            ) : (
                              <span key={segIdx}>{seg.text}</span>
                            ),
                          )}
                        </Text>
                      </div>
                      <Combobox.ItemIndicator className="hidden" />
                    </Combobox.Item>
                  );
                }}
              </Combobox.List>
            </div>
          </Combobox.Root>

          <Dialog.Footer className="justify-start gap-2.5 sm:gap-4" aria-hidden="true">
            <span className="inline-flex items-center gap-1">
              <Kbd>&uarr;</Kbd>
              <Kbd>&darr;</Kbd>
              <Text as="span" size="xs" tone="muted">Navigate</Text>
            </span>
            <span className="inline-flex items-center gap-1">
              <Kbd>&crarr;</Kbd>
              <Text as="span" size="xs" tone="muted">Open section</Text>
            </span>
            <span className="inline-flex items-center gap-1">
              <Kbd>Esc</Kbd>
              <Text as="span" size="xs" tone="muted">Close</Text>
            </span>
          </Dialog.Footer>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
