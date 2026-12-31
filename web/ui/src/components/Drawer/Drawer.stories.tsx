import { useState } from 'react';
import type { Meta, StoryObj } from '@storybook/react-vite';
import { Button } from '../Button/Button';
import { Drawer, type DrawerSide, type DrawerSize } from './Drawer';

const meta: Meta = {
  title: 'Primitives/Drawer',
};

export default meta;
type Story = StoryObj;

function DrawerDemo({
  side = 'right',
  size = 'md',
  showHandle = false,
}: {
  side?: DrawerSide;
  size?: DrawerSize;
  showHandle?: boolean;
}) {
  const [open, setOpen] = useState(false);

  return (
    <Drawer.Root open={open} onOpenChange={setOpen}>
      <Drawer.Trigger
        render={
          <Button variant="secondary">
            Open {side} ({size})
          </Button>
        }
      />
      <Drawer.Portal keepMounted>
        <Drawer.Backdrop />
        <Drawer.Popup side={side} size={size} showHandle={showHandle}>
          <Drawer.Header>
            <Drawer.Title>Diagnostics</Drawer.Title>
            <Drawer.Close />
          </Drawer.Header>
          <Drawer.Body className="space-y-3">
            <p className="text-ink-muted">
              Slide-over inspection panel kept mounted between opens for instant transitions.
            </p>
            <div className="rounded-lg border border-border bg-surface p-3 text-xs text-ink">
              All probes passing with zero active alerts.
            </div>
          </Drawer.Body>
        </Drawer.Popup>
      </Drawer.Portal>
    </Drawer.Root>
  );
}

export const SidesAndSizes: Story = {
  render: () => (
    <div className="flex flex-wrap items-center gap-3">
      <DrawerDemo side="right" size="md" />
      <DrawerDemo side="right" size="sm" />
      <DrawerDemo side="left" size="sm" />
      <DrawerDemo side="bottom" size="sm" showHandle />
    </div>
  ),
};
