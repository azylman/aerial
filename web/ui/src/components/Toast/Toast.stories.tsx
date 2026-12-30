import type { Meta, StoryObj } from '@storybook/react-vite';
import { Button } from '../Button/Button';
import { Toast, useToastManager } from './Toast';

const meta: Meta = {
  title: 'Primitives/Toast',
};

export default meta;
type Story = StoryObj;

function ToastDemo() {
  const manager = useToastManager();
  return (
    <div className="flex flex-wrap gap-2">
      {(['neutral', 'info', 'ok', 'warn', 'danger'] as const).map((tone) => (
        <Button
          key={tone}
          variant="secondary"
          size="sm"
          onClick={() =>
            manager.add({
              title: `${tone.toUpperCase()} toast`,
              description: 'Triggered from Storybook.',
              type: tone,
            })
          }
        >
          Show {tone}
        </Button>
      ))}
      <Toast.Portal>
        <Toast.Viewport>
          {manager.toasts.map((toast) => (
            <Toast.Root key={toast.id} toast={toast}>
              <Toast.Content>
                <div className="min-w-0 flex-1 space-y-0.5">
                  <Toast.Title>{toast.title}</Toast.Title>
                  <Toast.Description>{toast.description}</Toast.Description>
                </div>
                <Toast.Close />
              </Toast.Content>
            </Toast.Root>
          ))}
        </Toast.Viewport>
      </Toast.Portal>
    </div>
  );
}

export const Default: Story = {
  render: () => (
    <Toast.Provider>
      <ToastDemo />
    </Toast.Provider>
  ),
};
