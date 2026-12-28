import { parseRoute } from './api';
import { useTheme } from './theme';
import { IndexView } from './views/IndexView';
import { ShellView } from './views/ShellView';

export function App() {
  const { theme, toggleTheme } = useTheme();
  const route = parseRoute(window.location.pathname);

  if (route.kind === 'shell') {
    return <ShellView slug={route.slug} theme={theme} onToggleTheme={toggleTheme} />;
  }
  return <IndexView theme={theme} onToggleTheme={toggleTheme} />;
}
