import { type KeyboardEvent, useEffect, useMemo, useRef, useState } from 'react';
import { Dialog, cn } from '@aerial/ui';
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

const FOCUSABLE_SELECTOR = 'input, button, a[href], [tabindex]:not([tabindex="-1"])';

export function HandbookSearchModal({
  isOpen,
  onClose,
  searchIndex,
}: HandbookSearchModalProps) {
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const itemRefs = useRef<(HTMLLIElement | null)[]>([]);
  const scrollPendingRef = useRef(false);
  const previousFocusRef = useRef<HTMLElement | null>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  const tokens = useMemo(() => tokenizeSearchQuery(query), [query]);
  const results = useMemo<readonly HandbookSearchHit[]>(
    () => searchHandbook(query, searchIndex),
    [query, searchIndex],
  );

  useEffect(() => {
    if (!isOpen) {
      return;
    }

    previousFocusRef.current =
      document.activeElement instanceof HTMLElement ? document.activeElement : null;
    setQuery('');
    setActiveIndex(0);

    const handleWindowKeyDown = (e: globalThis.KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        onCloseRef.current();
        return;
      }

      if (e.key === 'Tab' && dialogRef.current) {
        const focusables = Array.from(
          dialogRef.current.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR),
        );
        const first = focusables[0]!;
        const last = focusables[focusables.length - 1]!;
        if (e.shiftKey && document.activeElement === first) {
          e.preventDefault();
          last.focus();
        } else if (!e.shiftKey && document.activeElement === last) {
          e.preventDefault();
          first.focus();
        }
      }
    };

    window.addEventListener('keydown', handleWindowKeyDown);
    return () => {
      window.removeEventListener('keydown', handleWindowKeyDown);
      previousFocusRef.current?.focus();
    };
  }, [isOpen]);

  useEffect(() => {
    setActiveIndex(0);
  }, [query]);

  useEffect(() => {
    if (!scrollPendingRef.current) {
      return;
    }
    scrollPendingRef.current = false;
    itemRefs.current[activeIndex]?.scrollIntoView?.({ block: 'nearest' });
  }, [activeIndex]);

  const navigateToHit = (hit: HandbookSearchHit) => {
    if (window.location.hash === hit.href) {
      document.getElementById(`section-${hit.sectionId}`)?.scrollIntoView?.({ behavior: 'smooth' });
    } else {
      window.location.hash = hit.href;
    }
    onClose();
  };

  const handleInputKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (results.length === 0) {
      return;
    }

    if (e.key === 'ArrowDown') {
      e.preventDefault();
      scrollPendingRef.current = true;
      setActiveIndex((prev) => (prev + 1) % results.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      scrollPendingRef.current = true;
      setActiveIndex((prev) => (prev - 1 + results.length) % results.length);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      navigateToHit(results[activeIndex]!);
    }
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
          ref={dialogRef}
          initialFocus={inputRef}
          aria-label="Search docs"
          data-testid="handbook-search-dialog"
          className="top-[1rem] z-[1201] max-h-[85vh] w-[min(680px,calc(100vw-1.3rem))] translate-y-0 overflow-hidden bg-[var(--ae-glass-card)] p-0 backdrop-blur-md sm:top-[4.5rem] sm:max-h-[min(76vh,640px)] sm:w-[min(680px,calc(100vw-2rem))]"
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
            <input
              ref={inputRef}
              autoFocus
              type="search"
              className="min-w-0 flex-1 border-none bg-transparent text-base leading-[1.4] text-ink outline-none placeholder:text-ink-muted"
              placeholder="Search Docs pages, commands, or concepts..."
              aria-label="Search docs query"
              data-testid="handbook-search-palette-input"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={handleInputKeyDown}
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
              <div
                className="px-5 py-8 text-center text-[0.9rem] text-ink-muted"
                data-testid="handbook-search-initial"
              >
                <p>
                  Search across all 30 Docs pages by topic, command, config key, or service
                  concept.
                </p>
                <p className="mt-[0.45rem] text-[0.8125rem] text-ink-muted">
                  Multi-word queries match sections containing every term.
                </p>
              </div>
            ) : results.length === 0 ? (
              <div
                className="px-5 py-8 text-center text-[0.9rem] text-ink-muted"
                data-testid="handbook-search-empty"
              >
                <p>No matching Docs sections found.</p>
                <p className="mt-[0.45rem] text-[0.8125rem] text-ink-muted">
                  Try fewer keywords or a broader technical term.
                </p>
              </div>
            ) : (
              <ul
                className="flex list-none flex-col gap-1"
                role="listbox"
                aria-label="Docs search results"
                data-testid="handbook-search-results"
              >
                {results.map((hit, idx) => {
                  const isActive = idx === activeIndex;
                  return (
                    <li
                      key={`${hit.categoryId}/${hit.pageId}#${hit.sectionId}`}
                      ref={(el) => {
                        itemRefs.current[idx] = el;
                      }}
                      role="option"
                      aria-selected={isActive}
                      className={cn(
                        'rounded-lg border transition-[background-color,border-color] duration-120 ease-out',
                        isActive
                          ? 'active border-[rgb(var(--ae-accent-rgb)/0.55)] bg-surface-elevated'
                          : 'border-transparent'
                      )}
                      data-testid={`handbook-search-item-${idx}`}
                      onMouseEnter={() => setActiveIndex(idx)}
                    >
                      <a
                        href={hit.href}
                        className="flex flex-col gap-[0.2rem] px-3 py-[0.65rem] text-ink no-underline hover:no-underline"
                        onFocus={() => setActiveIndex(idx)}
                        onClick={(e) => {
                          e.preventDefault();
                          navigateToHit(hit);
                        }}
                      >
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
                      </a>
                    </li>
                  );
                })}
              </ul>
            )}
          </div>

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
