import { clsx, type ClassValue } from 'clsx';
import { twMerge } from 'tailwind-merge';

export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}

export function mergeClassName<S>(
  base: string,
  className?: string | ((state: S) => string | undefined),
): string | ((state: S) => string) {
  return typeof className === 'function'
    ? (state) => cn(base, className(state))
    : cn(base, className);
}
