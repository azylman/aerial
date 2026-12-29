import { createContext, useContext, type ReactNode } from 'react';

const OverlayAnimatedContext = createContext<boolean>(true);

export interface OverlayAnimatedProviderProps {
  animated: boolean;
  children: ReactNode;
}

export function OverlayAnimatedProvider({ animated, children }: OverlayAnimatedProviderProps) {
  return (
    <OverlayAnimatedContext.Provider value={animated}>
      {children}
    </OverlayAnimatedContext.Provider>
  );
}

export function useOverlayAnimated(explicit?: boolean | undefined): boolean {
  const inherited = useContext(OverlayAnimatedContext);
  return explicit ?? inherited;
}
