import type { Meta, StoryObj } from '@storybook/react-vite';
import { Collapsible } from './Collapsible';

const meta: Meta = {
  title: 'Primitives/Collapsible',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <Collapsible.Root className="max-w-md rounded-xl border border-border bg-surface p-3">
      <Collapsible.Trigger>
        <span>Advanced options</span>
        <svg
          aria-hidden="true"
          className="size-4 text-ink-muted transition-transform duration-200 ease-out group-data-[panel-open]:rotate-180 motion-reduce:transition-none"
          viewBox="0 0 24 24"
          fill="none"
        >
          <path
            d="m6 9 6 6 6-6"
            stroke="currentColor"
            strokeWidth="1.75"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      </Collapsible.Trigger>
      <Collapsible.Panel>
        <p className="px-2 pt-2">
          Retry backoff, timeout overrides, and diagnostic flags live here without cluttering the
          primary view.
        </p>
      </Collapsible.Panel>
    </Collapsible.Root>
  ),
};

export const DefaultOpen: Story = {
  render: () => (
    <Collapsible.Root defaultOpen className="max-w-md rounded-xl border border-border bg-surface p-3">
      <Collapsible.Trigger>Expanded details</Collapsible.Trigger>
      <Collapsible.Panel>
        <p className="px-2 pt-2">Initially visible disclosure content.</p>
      </Collapsible.Panel>
    </Collapsible.Root>
  ),
};
