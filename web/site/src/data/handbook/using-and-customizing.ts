import { type HandbookCategory, skeletonPage } from './types';

export const USING_AND_CUSTOMIZING_CATEGORY: HandbookCategory = {
  id: 'using-and-customizing',
  number: 2,
  title: 'Using & Customizing',
  summary:
    'Switch CLI engines, use voice and browser tools, author and evolve skills, and connect custom MCP servers or webhooks.',
  pages: [
    skeletonPage(
      'multi-engine-cli',
      'Multi-Engine CLI & Hot-Swapping',
      'Running and switching between CLI coding engines dynamically without losing conversation continuity.'
    ),
    skeletonPage(
      'multimodal-io',
      'Scheduling, Voice, Phone & Browser',
      'Persistent cron and event watches, local CUDA speech synthesis and recognition, PSTN calls, and browser automation.'
    ),
    skeletonPage(
      'authoring-skills',
      'Authoring SKILL.md Runbooks',
      'Structuring progressive-disclosure skills, references, and domain workflows in your config repository.'
    ),
    skeletonPage(
      'rrsi-skill-evolution',
      'Evolving Skills with RRSI',
      'Benchmarking, mutating, and promoting higher-performing agent skills through closed-loop evaluation.'
    ),
    skeletonPage(
      'mcp-and-webhooks',
      'Custom MCP Servers & Channel Webhooks',
      'Connecting Streamable HTTP MCP servers and configuring on_wake, pre_turn, and post_turn hooks.'
    ),
  ],
};
