import { type HandbookCategory, skeletonPage } from './types';

export const REFERENCE_CATEGORY: HandbookCategory = {
  id: 'reference',
  number: 6,
  title: 'Reference',
  summary:
    'Complete reference for built-in agent tools, standard MCP capabilities, and repository helper scripts.',
  pages: [
    skeletonPage(
      'tools-cli-reference',
      'Built-in Tools, MCPs & CLI Reference',
      'Complete reference for built-in agent tools, standard MCP capabilities, and repository helper scripts.'
    ),
  ],
};
