import type { Meta, StoryObj } from '@storybook/react-vite';
import { Button } from '../Button/Button';
import { Dialog } from './Dialog';

const meta: Meta = {
  title: 'Primitives/Dialog',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <Dialog.Root>
      <Dialog.Trigger render={<Button variant="primary">Open dialog</Button>} />
      <Dialog.Portal>
        <Dialog.Backdrop />
        <Dialog.Popup>
          <Dialog.Header>
            <div className="space-y-1">
              <Dialog.Title>Deploy configuration</Dialog.Title>
              <Dialog.Description>
                Changes apply across the cluster after reconciliation completes.
              </Dialog.Description>
            </div>
            <Dialog.Close />
          </Dialog.Header>
          <div className="flex flex-col gap-4 px-5 py-4 text-sm text-ink-muted">
            <p>Review the target revision before proceeding with the rollout.</p>
            <div className="flex justify-end gap-2">
              <Dialog.Close>Cancel</Dialog.Close>
              <Dialog.Close className="border-transparent bg-accent text-canvas hover:opacity-90">
                Confirm deploy
              </Dialog.Close>
            </div>
          </div>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  ),
};
