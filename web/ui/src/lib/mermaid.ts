import type { ResolvedAerialTheme } from './useAerialTheme';

export const MERMAID_FONT =
  '"Geist", -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif';

export interface MermaidSanitizeConfig {
  USE_PROFILES: { svg: boolean; svgFilters: boolean; html: boolean };
  ADD_TAGS: string[];
  HTML_INTEGRATION_POINTS: Record<string, boolean>;
  FORBID_TAGS: string[];
}

export const MERMAID_SANITIZE_CONFIG: Readonly<MermaidSanitizeConfig> = {
  USE_PROFILES: { svg: true, svgFilters: true, html: true },
  ADD_TAGS: ['foreignObject', 'foreignobject'],
  HTML_INTEGRATION_POINTS: { foreignobject: true },
  FORBID_TAGS: ['script', 'iframe', 'object', 'embed'],
};

export interface MermaidApi {
  initialize(config: {
    startOnLoad: false;
    securityLevel: 'strict';
    theme: 'default' | 'dark';
    fontFamily: string;
  }): void;
  render(id: string, definition: string): Promise<{ svg: string }>;
}

export async function renderMermaidSvg(
  svgId: string,
  definition: string,
  theme: ResolvedAerialTheme,
  loadMermaid: () => Promise<{ default: MermaidApi }>,
  sanitize: (svg: string, config: MermaidSanitizeConfig) => string,
): Promise<string> {
  const mermaid = (await loadMermaid()).default;
  mermaid.initialize({
    startOnLoad: false,
    securityLevel: 'strict',
    theme: theme === 'light' ? 'default' : 'dark',
    fontFamily: MERMAID_FONT,
  });
  const result = await mermaid.render(svgId, definition);
  return sanitize(result.svg, {
    USE_PROFILES: { ...MERMAID_SANITIZE_CONFIG.USE_PROFILES },
    ADD_TAGS: [...MERMAID_SANITIZE_CONFIG.ADD_TAGS],
    HTML_INTEGRATION_POINTS: { ...MERMAID_SANITIZE_CONFIG.HTML_INTEGRATION_POINTS },
    FORBID_TAGS: [...MERMAID_SANITIZE_CONFIG.FORBID_TAGS],
  });
}
