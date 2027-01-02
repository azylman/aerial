import { Badge, type BadgeTone, Button, Card, Heading, Separator, Text } from '@aerial/ui';
import { memo, useId } from 'react';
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
  'entity-inspector min-w-0 gap-4';

const INSPECTOR_SCROLL_CLASS =
  'flex min-w-0 flex-col gap-4 overflow-y-auto overscroll-contain lg:max-h-160';

const SECTION_TITLE_CLASS = 'm-0';

export const EntityInspector = memo(function EntityInspector({
  entity,
  neighborhood,
  onNavigateEntity,
}: EntityInspectorProps) {
  const baseId = useId();
  const aliasesHeadingId = `${baseId}-aliases`;
  const outgoingHeadingId = `${baseId}-outgoing`;
  const incomingHeadingId = `${baseId}-incoming`;
  const factsHeadingId = `${baseId}-facts`;

  if (entity === null) {
    return (
      <Card
        render={<section role="complementary" aria-label="Entity inspector" />}
        className={INSPECTOR_CLASS}
      >
        <div className="flex h-full min-w-0 flex-col items-start justify-center gap-3">
          <div className="min-w-0 space-y-1">
            <Heading level={3} size="md">Entity Inspector</Heading>
            <Text size="sm" tone="muted">
              Select an entity node in the graph to inspect its aliases, relationships, and linked facts.
            </Text>
          </div>
        </div>
      </Card>
    );
  }

  const kindKey = normalizeEntityKind(entity.kind);

  return (
    <Card
      render={<section role="complementary" aria-label={`Inspector for ${entity.canonical_name}`} />}
      className={INSPECTOR_CLASS}
    >
      <div className={INSPECTOR_SCROLL_CLASS}>
      <div className="entity-inspector-header flex min-w-0 flex-col gap-2">
        <div className="entity-inspector-title-row flex min-w-0 items-center justify-between gap-2">
          <Heading level={3} size="md" className="min-w-0 wrap-break-word">
            {entity.canonical_name}
          </Heading>
          <Badge
            tone={KIND_BADGE_TONE[kindKey] ?? 'accent'}
            className="shrink-0"
          >
            {entity.kind}
          </Badge>
        </div>
        {entity.source_agent !== '' ? (
          <Text as="div" size="xs" tone="muted" tabular className="entity-inspector-meta flex flex-wrap gap-x-3 gap-y-1">
            <span className="min-w-0 wrap-break-word">Agent: {entity.source_agent}</span>
            <span className="shrink-0">ID #{entity.id}</span>
          </Text>
        ) : (
          <Text as="div" size="xs" tone="muted" tabular className="entity-inspector-meta flex flex-wrap gap-x-3 gap-y-1">
            <span>ID #{entity.id}</span>
          </Text>
        )}
        {entity.summary !== '' ? (
          <Text size="sm" className="entity-inspector-summary min-w-0 wrap-break-word">{entity.summary}</Text>
        ) : null}
      </div>

      <Separator />

      {entity.aliases.length > 0 ? (
        <section className="flex min-w-0 flex-col gap-2" aria-labelledby={aliasesHeadingId}>
          <Heading id={aliasesHeadingId} level={4} size="xs" tone="muted" className={SECTION_TITLE_CLASS}>
            <Text as="span" size="xs" tone="muted" weight="bold" uppercase tabular>
              Aliases ({entity.aliases.length})
            </Text>
          </Heading>
          <div className="flex flex-wrap gap-1.5">
            {entity.aliases.map((alias) => (
              <Badge key={alias} tone="neutral">
                {alias}
              </Badge>
            ))}
          </div>
        </section>
      ) : null}

      <section className="flex min-w-0 flex-col gap-2" aria-labelledby={outgoingHeadingId}>
        <Heading id={outgoingHeadingId} level={4} size="xs" tone="muted" className={SECTION_TITLE_CLASS}>
          <Text as="span" size="xs" tone="muted" weight="bold" uppercase tabular>
            Outgoing Relations ({neighborhood.outgoing.length})
          </Text>
        </Heading>
        {neighborhood.outgoing.length === 0 ? (
          <Text size="sm" tone="muted">No outgoing relations.</Text>
        ) : (
          <ul className="m-0 flex list-none flex-col gap-2 p-0">
            {neighborhood.outgoing.map((edge) => (
              <li key={edge.id} className="min-w-0">
                <Card variant="recessed" className="gap-1">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <Badge tone="info">
                      {edge.relation}
                    </Badge>
                    <Button
                      variant="secondary"
                      size="sm"
                      touchTarget
                      className="min-w-0 max-w-full"
                      onClick={() => onNavigateEntity(edge.target_entity_id)}
                    >
                      <span className="truncate">{edge.target_name || `Entity #${edge.target_entity_id}`}</span>
                    </Button>
                  </div>
                  {edge.notes !== '' ? (
                    <Text size="xs" tone="muted" className="wrap-break-word">{edge.notes}</Text>
                  ) : null}
                </Card>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="flex min-w-0 flex-col gap-2" aria-labelledby={incomingHeadingId}>
        <Heading id={incomingHeadingId} level={4} size="xs" tone="muted" className={SECTION_TITLE_CLASS}>
          <Text as="span" size="xs" tone="muted" weight="bold" uppercase tabular>
            Incoming Relations ({neighborhood.incoming.length})
          </Text>
        </Heading>
        {neighborhood.incoming.length === 0 ? (
          <Text size="sm" tone="muted">No incoming relations.</Text>
        ) : (
          <ul className="m-0 flex list-none flex-col gap-2 p-0">
            {neighborhood.incoming.map((edge) => (
              <li key={edge.id} className="min-w-0">
                <Card variant="recessed" className="gap-1">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <Button
                      variant="secondary"
                      size="sm"
                      touchTarget
                      className="min-w-0 max-w-full"
                      onClick={() => onNavigateEntity(edge.source_entity_id)}
                    >
                      <span className="truncate">{edge.source_name || `Entity #${edge.source_entity_id}`}</span>
                    </Button>
                    <Badge tone="info">
                      {edge.relation}
                    </Badge>
                  </div>
                  {edge.notes !== '' ? (
                    <Text size="xs" tone="muted" className="wrap-break-word">{edge.notes}</Text>
                  ) : null}
                </Card>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="flex min-w-0 flex-col gap-2" aria-labelledby={factsHeadingId}>
        <Heading id={factsHeadingId} level={4} size="xs" tone="muted" className={SECTION_TITLE_CLASS}>
          <Text as="span" size="xs" tone="muted" weight="bold" uppercase tabular>
            Linked Facts ({entity.facts.length})
          </Text>
        </Heading>
        {entity.facts.length === 0 ? (
          <Text size="sm" tone="muted">No linked facts.</Text>
        ) : (
          <ul className="m-0 flex list-none flex-col gap-2 p-0">
            {entity.facts.map((fact) => (
              <li key={fact.id} className="min-w-0">
                <Card variant="recessed" className="gap-1">
                  <Text as="span" size="xs" tone="muted" weight="bold" tabular>
                    #{fact.fact_id}
                  </Text>
                  <Text as="span" size="sm" className="min-w-0 wrap-break-word">
                    {fact.fact_text}
                  </Text>
                </Card>
              </li>
            ))}
          </ul>
        )}
      </section>
      </div>
    </Card>
  );
});
