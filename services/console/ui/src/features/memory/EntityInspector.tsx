import { memo } from 'react';
import type { EntityGraphNode } from '../../api/types';
import { type EntityNeighborhood, normalizeEntityKind } from './graphLayout';

export interface EntityInspectorProps {
  readonly entity: EntityGraphNode | null;
  readonly neighborhood: EntityNeighborhood;
  readonly onNavigateEntity: (id: number) => void;
}

export const EntityInspector = memo(function EntityInspector({
  entity,
  neighborhood,
  onNavigateEntity,
}: EntityInspectorProps) {
  if (entity === null) {
    return (
      <aside className="entity-inspector" aria-label="Entity inspector">
        <div className="entity-inspector-empty">
          <div className="entity-inspector-empty-title">Entity Inspector</div>
          <p className="entity-inspector-empty-hint">
            Select an entity node in the graph to inspect its aliases, relationships, and linked facts.
          </p>
        </div>
      </aside>
    );
  }

  const kindKey = normalizeEntityKind(entity.kind);

  return (
    <aside className="entity-inspector" aria-label={`Inspector for ${entity.canonical_name}`}>
      <header className="entity-inspector-header">
        <div className="entity-inspector-title-row">
          <h3 className="entity-inspector-name">{entity.canonical_name}</h3>
          <span className={`entity-kind-badge kind-${kindKey}`}>{entity.kind}</span>
        </div>
        {entity.source_agent !== '' ? (
          <div className="entity-inspector-meta">
            <span>Agent: {entity.source_agent}</span>
            <span>ID #{entity.id}</span>
          </div>
        ) : (
          <div className="entity-inspector-meta">
            <span>ID #{entity.id}</span>
          </div>
        )}
        {entity.summary !== '' ? <p className="entity-inspector-summary">{entity.summary}</p> : null}
      </header>

      {entity.aliases.length > 0 ? (
        <section className="entity-inspector-section">
          <h4 className="entity-inspector-section-title">Aliases ({entity.aliases.length})</h4>
          <div className="entity-alias-list">
            {entity.aliases.map((alias) => (
              <span key={alias} className="entity-alias-pill">
                {alias}
              </span>
            ))}
          </div>
        </section>
      ) : null}

      <section className="entity-inspector-section">
        <h4 className="entity-inspector-section-title">
          Outgoing Relations ({neighborhood.outgoing.length})
        </h4>
        {neighborhood.outgoing.length === 0 ? (
          <p className="entity-inspector-none">No outgoing relations.</p>
        ) : (
          <ul className="entity-relation-list">
            {neighborhood.outgoing.map((edge) => (
              <li key={edge.id} className="entity-relation-item">
                <div className="entity-relation-row">
                  <span className="entity-relation-tag">{edge.relation}</span>
                  <button
                    type="button"
                    className="entity-neighbor-btn"
                    onClick={() => onNavigateEntity(edge.target_entity_id)}
                  >
                    {edge.target_name || `Entity #${edge.target_entity_id}`}
                  </button>
                </div>
                {edge.notes !== '' ? <p className="entity-relation-notes">{edge.notes}</p> : null}
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="entity-inspector-section">
        <h4 className="entity-inspector-section-title">
          Incoming Relations ({neighborhood.incoming.length})
        </h4>
        {neighborhood.incoming.length === 0 ? (
          <p className="entity-inspector-none">No incoming relations.</p>
        ) : (
          <ul className="entity-relation-list">
            {neighborhood.incoming.map((edge) => (
              <li key={edge.id} className="entity-relation-item">
                <div className="entity-relation-row">
                  <button
                    type="button"
                    className="entity-neighbor-btn"
                    onClick={() => onNavigateEntity(edge.source_entity_id)}
                  >
                    {edge.source_name || `Entity #${edge.source_entity_id}`}
                  </button>
                  <span className="entity-relation-tag">{edge.relation}</span>
                </div>
                {edge.notes !== '' ? <p className="entity-relation-notes">{edge.notes}</p> : null}
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="entity-inspector-section">
        <h4 className="entity-inspector-section-title">Linked Facts ({entity.facts.length})</h4>
        {entity.facts.length === 0 ? (
          <p className="entity-inspector-none">No linked facts.</p>
        ) : (
          <ul className="entity-facts-list">
            {entity.facts.map((fact) => (
              <li key={fact.id} className="entity-fact-item">
                <span className="entity-fact-id">#{fact.fact_id}</span>
                <span className="entity-fact-text">{fact.fact_text}</span>
              </li>
            ))}
          </ul>
        )}
      </section>
    </aside>
  );
});
