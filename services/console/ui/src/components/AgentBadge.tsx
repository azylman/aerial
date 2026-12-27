import { Badge, type BadgeTone, cn } from '@aerial/ui';
import { memo } from 'react';
import { getAgentPaletteIndex } from '../lib/formatters';

export interface AgentBadgeProps {
  readonly agent?: string | null | undefined;
  readonly className?: string | undefined;
}

const PALETTE_TONE: Readonly<Record<number, BadgeTone>> = {
  0: 'ok',
  1: 'danger',
  2: 'info',
  3: 'warn',
};

export const AgentBadge = memo(function AgentBadge({ agent, className }: AgentBadgeProps) {
  const norm = (agent ?? '').trim().toLowerCase() || 'aerial';
  const palette = getAgentPaletteIndex(norm);
  const tone: BadgeTone = norm === 'aerial' ? 'accent' : (PALETTE_TONE[palette] ?? 'neutral');
  return (
    <Badge
      tone={tone}
      size="sm"
      className={cn(
        'agent-badge',
        `agent-${norm}`,
        palette >= 0 && `agent-palette-${palette}`,
        'rounded-[4px] px-1.5 py-0.5 font-[family-name:var(--font-mono)] text-[10px] font-bold uppercase tracking-[0.02em] leading-none',
        className,
      )}
      data-agent={norm}
      {...(palette >= 0 ? { 'data-agent-palette': String(palette) } : {})}
    >
      {norm}
    </Badge>
  );
});
