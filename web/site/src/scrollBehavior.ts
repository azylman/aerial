export function getScrollBehavior(): ScrollBehavior {
  if (document.documentElement.dataset.motion === 'reduced') {
    return 'auto';
  }
  if (
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  ) {
    return 'auto';
  }
  return 'smooth';
}
