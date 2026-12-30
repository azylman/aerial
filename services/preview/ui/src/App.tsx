import { parseRoute } from './api';
import { IndexView } from './views/IndexView';
import { ShellView } from './views/ShellView';

export function App() {
  const route = parseRoute(window.location.pathname);

  if (route.kind === 'shell') {
    return <ShellView slug={route.slug} />;
  }
  return <IndexView />;
}
