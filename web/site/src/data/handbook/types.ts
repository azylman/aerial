export interface CodeSnippet {
  readonly language?: string;
  readonly code: string;
  readonly caption?: string;
}

export interface ChapterCallout {
  readonly type: 'note' | 'tip' | 'warning' | 'important';
  readonly title: string;
  readonly text: string;
}

export interface HandbookSubsection {
  readonly id: string;
  readonly title: string;
  readonly lead?: string;
  readonly paragraphs: readonly string[];
  readonly bullets?: readonly string[];
  readonly codeSnippets?: readonly CodeSnippet[];
  readonly callout?: ChapterCallout;
}

export interface HandbookPage {
  readonly id: string;
  readonly title: string;
  readonly summary: string;
  readonly sections: readonly HandbookSubsection[];
}

export interface HandbookCategory {
  readonly id: string;
  readonly number: number;
  readonly title: string;
  readonly summary: string;
  readonly pages: readonly HandbookPage[];
}

export interface FlatHandbookPage {
  readonly category: HandbookCategory;
  readonly page: HandbookPage;
}

export function skeletonPage(id: string, title: string, summary: string): HandbookPage {
  return {
    id,
    title,
    summary,
    sections: [
      {
        id,
        title,
        paragraphs: ['Coming soon.'],
      },
    ],
  };
}
