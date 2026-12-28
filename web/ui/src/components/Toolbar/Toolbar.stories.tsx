import type { Meta, StoryObj } from '@storybook/react-vite';
import { Toolbar } from './Toolbar';

const meta: Meta = {
  title: 'Primitives/Toolbar',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <Toolbar.Root aria-label="Workspace actions">
      <Toolbar.Group aria-label="History">
        <Toolbar.Button>Undo</Toolbar.Button>
        <Toolbar.Button>Redo</Toolbar.Button>
      </Toolbar.Group>
      <Toolbar.Separator />
      <Toolbar.Group aria-label="Execution">
        <Toolbar.Button>Run</Toolbar.Button>
        <Toolbar.Button disabled>Deploy</Toolbar.Button>
      </Toolbar.Group>
      <Toolbar.Separator />
      <Toolbar.Input aria-label="Filter items" placeholder="Filter..." className="w-44" />
      <Toolbar.Link href="#docs">Docs</Toolbar.Link>
    </Toolbar.Root>
  ),
};

export const Vertical: Story = {
  render: () => (
    <Toolbar.Root orientation="vertical" aria-label="Tool palette" className="w-40">
      <Toolbar.Button>Select</Toolbar.Button>
      <Toolbar.Button>Pan</Toolbar.Button>
      <Toolbar.Separator />
      <Toolbar.Button>Zoom in</Toolbar.Button>
      <Toolbar.Button>Zoom out</Toolbar.Button>
    </Toolbar.Root>
  ),
};
