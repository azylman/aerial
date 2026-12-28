import { createContext, useContext, type ReactNode, type RefObject } from 'react';

export type PortalContainer =
  | HTMLElement
  | ShadowRoot
  | RefObject<HTMLElement | ShadowRoot | null>
  | null;

const PortalContainerContext = createContext<PortalContainer | undefined>(undefined);

export interface PortalContainerProviderProps {
  container: PortalContainer | undefined;
  children: ReactNode;
}

export function PortalContainerProvider({ container, children }: PortalContainerProviderProps) {
  return (
    <PortalContainerContext.Provider value={container}>
      {children}
    </PortalContainerContext.Provider>
  );
}

export function usePortalContainer(
  explicit?: PortalContainer | undefined,
): PortalContainer | undefined {
  const contextContainer = useContext(PortalContainerContext);
  return explicit !== undefined ? explicit : contextContainer;
}
