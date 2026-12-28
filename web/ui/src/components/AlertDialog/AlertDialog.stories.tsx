import type { Meta, StoryObj } from '@storybook/react-vite';
import { Button } from '../Button/Button';
import { AlertDialog } from './AlertDialog';

const meta: Meta = {
  title: 'Primitives/AlertDialog',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <AlertDialog.Root>
      <AlertDialog.Trigger render={<Button variant="danger">Delete namespace</Button>} />
      <AlertDialog.Portal>
        <AlertDialog.Backdrop />
        <AlertDialog.Popup>
          <AlertDialog.Header>
            <div>
              <AlertDialog.Title>Delete staging namespace?</AlertDialog.Title>
              <AlertDialog.Description>
                All workloads and ephemeral volumes inside this namespace will be removed.
              </AlertDialog.Description>
            </div>
            <AlertDialog.Close />
          </AlertDialog.Header>
          <AlertDialog.Body>This action cannot be undone once confirmed.</AlertDialog.Body>
          <AlertDialog.Footer>
            <AlertDialog.Close render={<Button variant="secondary">Cancel</Button>} />
            <AlertDialog.Close render={<Button variant="danger">Confirm delete</Button>} />
          </AlertDialog.Footer>
        </AlertDialog.Popup>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  ),
};
