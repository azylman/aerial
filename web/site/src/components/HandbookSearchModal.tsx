import { type KeyboardEvent, type MouseEvent, useEffect, useMemo, useRef, useState } from 'react';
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
  const [activeIndex, setActiveIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const previousFocusRef = useRef<HTMLElement | null>(null);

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
    inputRef.current?.focus();

    return () => {
      previousFocusRef.current?.focus();
    };
  }, [isOpen]);

  useEffect(() => {
    setActiveIndex(0);
  }, [query]);

  if (!isOpen) {
    return null;
  }

  const navigateToHit = (hit: HandbookSearchHit) => {
    window.location.hash = hit.href;
    onClose();
  };

  const handleBackdropClick = (e: MouseEvent<HTMLDivElement>) => {
    if (e.target === e.currentTarget) {
      onClose();
    }
  };

  const handleKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'Escape') {
      e.preventDefault();
      onClose();
      return;
    }

    if (results.length === 0) {
      return;
    }

    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActiveIndex((prev) => (prev + 1) % results.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActiveIndex((prev) => (prev - 1 + results.length) % results.length);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      navigateToHit(results[activeIndex]!);
    }
  };

  const hasQuery = tokens.length > 0;
  const statusText = !hasQuery
    ? 'Type to search across all Handbook pages.'
    : results.length === 0
      ? `No results for "${query.trim()}"`
      : results.length === 1
        ? `1 result for "${query.trim()}"`
        : `${results.length} results for "${query.trim()}"`;

  return (
    <div
      className="handbook-search-backdrop"
      data-testid="handbook-search-backdrop"
      onClick={handleBackdropClick}
      onKeyDown={handleKeyDown}
    >
      <div
        className="handbook-search-dialog"
        role="dialog"
        aria-modal="true"
        aria-label="Search handbook"
        data-testid="handbook-search-dialog"
      >
        <div className="handbook-search-header">
          <svg
            className="handbook-search-icon"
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
            type="search"
            className="handbook-search-input"
            placeholder="Search Handbook pages, commands, or concepts..."
            aria-label="Search handbook query"
            data-testid="handbook-search-input"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <button
            type="button"
            className="handbook-search-close"
            onClick={onClose}
            aria-label="Close search"
            data-testid="handbook-search-close"
          >
            Esc
          </button>
        </div>

        <div
          className="handbook-search-status"
          role="status"
          aria-live="polite"
          data-testid="handbook-search-status"
        >
          {statusText}
        </div>

        <div className="handbook-search-body">
          {!hasQuery ? (
            <div className="handbook-search-initial" data-testid="handbook-search-initial">
              <p>
                Search across all 30 Handbook pages by topic, command, config key, or service
                concept.
              </p>
              <p className="handbook-search-tips">
                Multi-word queries match sections containing every term.
              </p>
            </div>
          ) : results.length === 0 ? (
            <div className="handbook-search-empty" data-testid="handbook-search-empty">
              <p>No matching Handbook sections found.</p>
              <p className="handbook-search-tips">
                Try fewer keywords or a broader technical term.
              </p>
            </div>
          ) : (
            <ul
              className="handbook-search-results"
              role="listbox"
              aria-label="Handbook search results"
              data-testid="handbook-search-results"
            >
              {results.map((hit, idx) => {
                const isActive = idx === activeIndex;
                return (
                  <li
                    key={`${hit.categoryId}/${hit.pageId}#${hit.sectionId}`}
                    role="option"
                    aria-selected={isActive}
                    className={`handbook-search-item ${isActive ? 'active' : ''}`}
                    data-testid={`handbook-search-item-${idx}`}
                    onMouseEnter={() => setActiveIndex(idx)}
                  >
                    <a
                      href={hit.href}
                      className="handbook-search-link"
                      onClick={(e) => {
                        e.preventDefault();
                        navigateToHit(hit);
                      }}
                    >
                      <span className="handbook-search-breadcrumb">
                        {hit.categoryNumber}. {hit.categoryTitle} &rsaquo; {hit.pageTitle}
                      </span>
                      <span className="handbook-search-section-title">{hit.sectionTitle}</span>
                      <span className="handbook-search-snippet">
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

        <div className="handbook-search-footer" aria-hidden="true">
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
      </div>
    </div>
  );
}
