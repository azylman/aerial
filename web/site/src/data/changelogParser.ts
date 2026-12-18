export type ChangelogEntryKind = 'day' | 'week';

export interface ChangelogSection {
  heading: string;
  items: string[];
}

export interface ChangelogEntry {
  id: string;
  title: string;
  kind: ChangelogEntryKind;
  sections: ChangelogSection[];
}

function slugifyEntryId(title: string): string {
  return title
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '');
}

/**
 * Parses CHANGELOG.md following the Aerial changelog contract:
 * - Daily entries: `## YYYY-MM-DD`
 * - Weekly rollups: `## Week of YYYY-MM-DD`
 * - Optional H3 subsections: `### Breaking / Upgrade Notes`, `### Highlights`, `### Fixes`
 * - Bullet items: `- ...` or `* ...`
 */
export function parseChangelog(raw: string): ChangelogEntry[] {
  const entries: ChangelogEntry[] = [];
  let currentEntry: ChangelogEntry | null = null;
  let currentSection: ChangelogSection | null = null;

  const flushEntry = () => {
    if (!currentEntry) {
      return;
    }
    currentEntry.sections = currentEntry.sections.filter((s) => s.items.length > 0);
    entries.push(currentEntry);
    currentEntry = null;
    currentSection = null;
  };

  for (const rawLine of raw.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line) {
      continue;
    }

    const h2Match = /^##\s+(.+)$/.exec(line);
    if (h2Match) {
      flushEntry();
      const title = h2Match[1]!.trim();
      const kind: ChangelogEntryKind = /^week\s+of\b/i.test(title) ? 'week' : 'day';
      currentEntry = {
        id: slugifyEntryId(title),
        title,
        kind,
        sections: [],
      };
      continue;
    }

    const h3Match = /^###\s+(.+)$/.exec(line);
    if (h3Match && currentEntry) {
      currentSection = {
        heading: h3Match[1]!.trim(),
        items: [],
      };
      currentEntry.sections.push(currentSection);
      continue;
    }

    const bulletMatch = /^[-*]\s+(.+)$/.exec(line);
    if (bulletMatch && currentEntry) {
      if (!currentSection) {
        currentSection = { heading: '', items: [] };
        currentEntry.sections.push(currentSection);
      }
      currentSection.items.push(bulletMatch[1]!.trim());
    }
  }

  flushEntry();
  return entries;
}
