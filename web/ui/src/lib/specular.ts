import type { PointerEvent } from 'react';

export function handleSpecularPointerMove<T extends HTMLElement>(event: PointerEvent<T>): void {
  if (event.pointerType === 'touch') return;
  const target = event.currentTarget;
  const rect = target.getBoundingClientRect();
  target.style.setProperty('--ae-mx', `${event.clientX - rect.left}px`);
  target.style.setProperty('--ae-my', `${event.clientY - rect.top}px`);
}
