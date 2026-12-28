import { Badge, type BadgeTone, EmptyState } from '@aerial/ui';
import { memo } from 'react';
import type { EntityGraphNode } from '../../api/types';
import { type EntityNeighborhood, normalizeEntityKind } from './graphLayout';

export interface EntityInspectorProps {
  readonly entity: EntityGraphNode | null;
  readonly neighborhood: EntityNeighborhood;
  readonly onNavigateEntity: (id: number) => void;
}

const KIND_BADGE_TONE: Readonly<Record<string, BadgeTone>> = {
  person: 'info',
  family: 'accent',
  doctor: 'danger',
  teacher: 'warn',
  pet: 'ok',
  place: 'ok',
  org: 'info',
  agent: 'accent',
  other: 'neutral',
};

const INSPECTOR_CLASS =
  'entity-inspector flex max-h-[640px] min-w-0 flex-col gap-4 overflow-y-auto overscroll-contain rounded-xl border border-border bg-surface p-4 max-[900px]:max-h-none';

const SECTION_TITLE_CLASS =
  'entity-inspector-section-title m-0 text-[0.74rem] font-extrabold uppercase tracking-[0.05em] text-ink-muted tabular-nums';

const NEIGHBOR_BTN_CLASS =
  'entity-neighbor-btn cursor-pointer appearance-none rounded-[6px] border border-[rgb(var(--ae-accent-rgb)/0.35)] bg-[rgb(var(--ae-accent-rgb)/0.12)] px-[0.55rem] py-[0.18rem] text-[0.78rem] font-bold text-ink transition-[opacity,transform,border-color] duration-150 ease-out hover:border-accent motion-reduce:transition-none';

export const EntityInspector = memo(function EntityInspector({
  entity,
  neighborhood,
  onNavigateEntity,
}: EntityInspectorProps) {
  if (entity === null) {
    return (
      <aside className={INSPECTOR_CLASS} aria-label="Entity inspector">
        <EmptyState
          variant="inline"
          layout="vertical"
          size="md"
          title={<span className="entity-inspector-empty-title text-[0.95rem] font-bold text-ink">Entity Inspector</span>}
          description={
            <span className="entity-inspector-empty-hint text-[0.84rem] leading-[1.5] text-ink-muted">
              Select an entity node in the graph to inspect its aliases, relationships, and linked facts.
            </span>
          }
          className="entity-inspector-empty h-full items-start justify-center px-2 py-6 text-left"
        />
      </aside>
    );
  }

  const kindKey = normalizeEntityKind(entity.kind);

  return (
    <aside className={INSPECTOR_CLASS} aria-label={`Inspector for ${entity.canonical_name}`}>
      <header className="entity-inspector-header flex flex-col gap-2 border-b border-border pb-[0.85rem]">
        <div className="entity-inspector-title-row flex min-w-0 items-center justify-between gap-2">
          <h3 className="entity-inspector-name m-0 min-w-0 text-[1.05rem] font-bold text-ink [overflow-wrap:break-word]">
            {entity.canonical_name}
          </h3>
          <Badge
            tone={KIND_BADGE_TONE[kindKey] ?? 'accent'}
            size="sm"
            className={`entity-kind-badge kind-${kindKey} shrink-0 border-[rgb(var(--ae-accent-rgb)/0.35)] bg-[rgb(var(--ae-accent-rgb)/0.16)] px-[0.55rem] py-[0.18rem] text-[0.68rem] font-extrabold uppercase leading-normal tracking-[0.05em] text-ink`}
          >
            {entity.kind}
          </Badge>
        </div>
        {entity.source_agent !== '' ? (
          <div className="entity-inspector-meta flex gap-3 text-[0.74rem] text-ink-muted tabular-nums">
            <span>Agent: {entity.source_agent}</span>
            <span>ID #{entity.id}</span>
          </div>
        ) : (
          <div className="entity-inspector-meta flex gap-3 text-[0.74rem] text-ink-muted tabular-nums">
            <span>ID #{entity.id}</span>
          </div>
        )}
        {entity.summary !== '' ? (
          <p className="entity-inspector-summary m-0 text-[0.85rem] leading-[1.5] text-ink">{entity.summary}</p>
        ) : null}
      </header>

      {entity.aliases.length > 0 ? (
        <section className="entity-inspector-section flex flex-col gap-2">
          <h4 className={SECTION_TITLE_CLASS}>Aliases ({entity.aliases.length})</h4>
          <div className="entity-alias-list flex flex-wrap gap-[0.35rem]">
            {entity.aliases.map((alias) => (
              <span
                key={alias}
                className="entity-alias-pill rounded-[6px] border border-border bg-surface-elevated px-[0.55rem] py-[0.18rem] text-[0.75rem] text-ink"
              >
                {alias}
              </span>
            ))}
          </div>
        </section>
      ) : null}

      <section className="entity-inspector-section flex flex-col gap-2">
        <h4 className={SECTION_TITLE_CLASS}>Outgoing Relations ({neighborhood.outgoing.length})</h4>
        {neighborhood.outgoing.length === 0 ? (
          <p className="entity-inspector-none m-0 text-[0.8rem] text-ink-muted">No outgoing relations.</p>
        ) : (
          <ul className="entity-relation-list m-0 flex list-none flex-col gap-2 p-0">
            {neighborhood.outgoing.map((edge) => (
              <li
                key={edge.id}
                className="entity-relation-item flex flex-col gap-[0.3rem] rounded-[8px] border border-border bg-surface-elevated px-[0.7rem] py-[0.55rem]"
              >
                <div className="entity-relation-row flex flex-wrap items-center gap-[0.4rem]">
                  <Badge
                    tone="info"
                    size="sm"
                    className="entity-relation-tag rounded-[4px] border-0 bg-[rgb(var(--ae-info-rgb)/0.16)] px-[0.45rem] py-[0.12rem] text-[0.7rem] font-bold leading-normal text-ink"
                  >
                    {edge.relation}
                  </Badge>
                  <button
                    type="button"
                    className={NEIGHBOR_BTN_CLASS}
                    onClick={() => onNavigateEntity(edge.target_entity_id)}
                  >
                    {edge.target_name || `Entity #${edge.target_entity_id}`}
                  </button>
                </div>
                {edge.notes !== '' ? (
                  <p className="entity-relation-notes m-0 text-[0.76rem] leading-[1.4] text-ink-muted">{edge.notes}</p>
                ) : null}
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="entity-inspector-section flex flex-col gap-2">
        <h4 className={SECTION_TITLE_CLASS}>Incoming Relations ({neighborhood.incoming.length})</h4>
        {neighborhood.incoming.length === 0 ? (
          <p className="entity-inspector-none m-0 text-[0.8rem] text-ink-muted">No incoming relations.</p>
        ) : (
          <ul className="entity-relation-list m-0 flex list-none flex-col gap-2 p-0">
            {neighborhood.incoming.map((edge) => (
              <li
                key={edge.id}
                className="entity-relation-item flex flex-col gap-[0.3rem] rounded-[8px] border border-border bg-surface-elevated px-[0.7rem] py-[0.55rem]"
              >
                <div className="entity-relation-row flex flex-wrap items-center gap-[0.4rem]">
                  <button
                    type="button"
                    className={NEIGHBOR_BTN_CLASS}
                    onClick={() => onNavigateEntity(edge.source_entity_id)}
                  >
                    {edge.source_name || `Entity #${edge.source_entity_id}`}
                  </button>
                  <Badge
                    tone="info"
                    size="sm"
                    className="entity-relation-tag rounded-[4px] border-0 bg-[rgb(var(--ae-info-rgb)/0.16)] px-[0.45rem] py-[0.12rem] text-[0.7rem] font-bold leading-normal text-ink"
                  >
                    {edge.relation}
                  </Badge>
                </div>
                {edge.notes !== '' ? (
                  <p className="entity-relation-notes m-0 text-[0.76rem] leading-[1.4] text-ink-muted">{edge.notes}</p>
                ) : null}
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="entity-inspector-section flex flex-col gap-2">
        <h4 className={SECTION_TITLE_CLASS}>Linked Facts ({entity.facts.length})</h4>
        {entity.facts.length === 0 ? (
          <p className="entity-inspector-none m-0 text-[0.8rem] text-ink-muted">No linked facts.</p>
        ) : (
          <ul className="entity-facts-list m-0 flex list-none flex-col gap-2 p-0">
            {entity.facts.map((fact) => (
              <li
                key={fact.id}
                className="entity-fact-item flex flex-col gap-[0.3rem] rounded-[8px] border border-border bg-surface-elevated px-[0.7rem] py-[0.55rem]"
              >
                <span className="entity-fact-id text-[0.68rem] font-bold text-ink-muted tabular-nums">
                  #{fact.fact_id}
                </span>
                <span className="entity-fact-text text-[0.82rem] leading-[1.45] text-ink [overflow-wrap:break-word]">
                  {fact.fact_text}
                </span>
              </li>
            ))}
          </ul>
        )}
      </section>
    </aside>
  );
});
