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
          <Dialog.Body className="space-y-4">
            <p className="text-ink-muted">
              Review the target revision before proceeding with the rollout.
            </p>
            <div className="flex justify-end gap-2">
              <Dialog.Close render={<Button variant="secondary">Cancel</Button>} />
              <Dialog.Close render={<Button variant="primary">Confirm deploy</Button>} />
            </div>
          </Dialog.Body>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  ),
};
