import { useCallback, useEffect, useMemo, useState } from 'react';
import { DocView, type DocViewState } from './components/DocView';
import { SearchDialog } from './components/SearchDialog';
import { Sidebar } from './components/Sidebar';
import { BUILT_IN_404_MARKDOWN, parseMarkdownDocument } from './markdown';
import {
  fetchMarkdownFile,
  fetchSidebar,
  flattenDocLinks,
  parseHashRoute,
  type DocRoute,
  type SidebarNode,
} from './sidebar';
import { readStoredTheme, subscribeTheme, type ThemeMode } from './theme';

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) {
    return false;
  }
  const tag = target.tagName;
  return (
    tag === 'INPUT' ||
    tag === 'TEXTAREA' ||
    tag === 'SELECT' ||
    target.isContentEditable
  );
}

export function App() {
  const [theme, setTheme] = useState<ThemeMode>(() => readStoredTheme());
  const [route, setRoute] = useState<DocRoute>(() => parseHashRoute(window.location.hash));
  const [sidebarNodes, setSidebarNodes] = useState<readonly SidebarNode[]>([]);
  const [docState, setDocState] = useState<DocViewState>(() => ({
    status: 'loading',
    filePath: parseHashRoute(window.location.hash).filePath,
  }));
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const [retryCount, setRetryCount] = useState(0);

  const searchDocs = useMemo(() => flattenDocLinks(sidebarNodes), [sidebarNodes]);

  useEffect(() => subscribeTheme(setTheme), []);

  useEffect(() => {
    const onHashChange = () => {
      setRoute(parseHashRoute(window.location.hash));
    };
    window.addEventListener('hashchange', onHashChange);
    return () => {
      window.removeEventListener('hashchange', onHashChange);
    };
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void fetchSidebar(controller.signal)
      .then((nodes) => {
        if (!controller.signal.aborted) {
          setSidebarNodes(nodes);
        }
      })
      .catch(() => {
        // Ignore aborted sidebar requests on unmount.
      });
    return () => {
      controller.abort();
    };
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    const { filePath } = route;
    setDocState({ status: 'loading', filePath });

    void (async () => {
      try {
        const primary = await fetchMarkdownFile(filePath, controller.signal);
        if (controller.signal.aborted) {
          return;
        }

        if (primary.status === 'ok') {
          const parsed = parseMarkdownDocument(primary.content, filePath);
          document.title = parsed.title ? `${parsed.title} · Aerial Docs` : 'Aerial Docs';
          setDocState({ status: 'ready', filePath, doc: parsed, notFound: false });
          return;
        }

        if (primary.status === 'not_found') {
          const fallback = await fetchMarkdownFile('_404.md', controller.signal);
          if (controller.signal.aborted) {
            return;
          }
          const markdown404 =
            fallback.status === 'ok' ? fallback.content : BUILT_IN_404_MARKDOWN;
          const parsed = parseMarkdownDocument(markdown404, '_404.md');
          document.title = 'Not Found · Aerial Docs';
          setDocState({ status: 'ready', filePath, doc: parsed, notFound: true });
          return;
        }

        document.title = 'Aerial Docs';
        setDocState({ status: 'error', filePath, message: primary.message });
      } catch (err) {
        if (controller.signal.aborted || (err instanceof DOMException && err.name === 'AbortError')) {
          return;
        }
        document.title = 'Aerial Docs';
        setDocState({
          status: 'error',
          filePath,
          message: err instanceof Error ? err.message : `Failed to load ${filePath}`,
        });
      }
    })();

    return () => {
      controller.abort();
    };
  }, [route.filePath, retryCount]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      const key = event.key.toLowerCase();
      if ((event.metaKey || event.ctrlKey) && !event.altKey && key === 'k') {
        event.preventDefault();
        setSearchOpen(true);
        return;
      }
      if (
        event.key === '/' &&
        !event.metaKey &&
        !event.ctrlKey &&
        !event.altKey &&
        !isEditableTarget(event.target)
      ) {
        event.preventDefault();
        setSearchOpen(true);
      }
    };
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('keydown', onKeyDown);
    };
  }, []);

  const handleNavigate = useCallback((href: string) => {
    window.location.hash = href;
    const nextRoute = parseHashRoute(href);
    setRoute(nextRoute);
    if (!nextRoute.anchorId) {
      window.scrollTo({ top: 0 });
    }
  }, []);

  const handleRetry = useCallback(() => {
    setRetryCount((prev) => prev + 1);
  }, []);

  return (
    <div className="flex min-h-screen bg-canvas text-ink">
      <Sidebar
        nodes={sidebarNodes}
        activeFilePath={route.filePath}
        mobileOpen={mobileMenuOpen}
        onMobileOpenChange={setMobileMenuOpen}
        onOpenSearch={() => setSearchOpen(true)}
        onNavigate={handleNavigate}
      />

      <DocView
        state={docState}
        anchorId={route.anchorId}
        theme={theme}
        onThemeChange={setTheme}
        onOpenMobileMenu={() => setMobileMenuOpen(true)}
        onOpenSearch={() => setSearchOpen(true)}
        onNavigate={handleNavigate}
        onRetry={handleRetry}
      />

      <SearchDialog
        open={searchOpen}
        onOpenChange={setSearchOpen}
        docs={searchDocs}
        onSelect={handleNavigate}
      />
    </div>
  );
}
