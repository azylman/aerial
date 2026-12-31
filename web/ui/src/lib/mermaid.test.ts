import { describe, expect, it, vi } from 'vitest';
import {
  MERMAID_FONT,
  MERMAID_SANITIZE_CONFIG,
  renderMermaidSvg,
  type MermaidApi,
} from './mermaid';

describe('renderMermaidSvg', () => {
  it('initializes mermaid strictly with theme mapping and sanitizes the rendered SVG', async () => {
    const initialize = vi.fn();
    const render = vi.fn().mockResolvedValue({ svg: '<svg><g/></svg>' });
    const mermaid: MermaidApi = { initialize, render };
    const sanitize = vi.fn().mockReturnValue('<svg><safe/></svg>');

    const lightSvg = await renderMermaidSvg(
      'diagram-1',
      'flowchart LR\nA-->B',
      'light',
      async () => ({ default: mermaid }),
      sanitize,
    );

    expect(lightSvg).toBe('<svg><safe/></svg>');
    expect(initialize).toHaveBeenCalledWith({
      startOnLoad: false,
      securityLevel: 'strict',
      theme: 'default',
      fontFamily: MERMAID_FONT,
    });
    expect(render).toHaveBeenCalledWith('diagram-1', 'flowchart LR\nA-->B');
    expect(sanitize).toHaveBeenCalledWith('<svg><g/></svg>', MERMAID_SANITIZE_CONFIG);

    await renderMermaidSvg(
      'diagram-2',
      'flowchart LR\nA-->B',
      'dark',
      async () => ({ default: mermaid }),
      sanitize,
    );

    expect(initialize).toHaveBeenLastCalledWith({
      startOnLoad: false,
      securityLevel: 'strict',
      theme: 'dark',
      fontFamily: MERMAID_FONT,
    });
  });
});
