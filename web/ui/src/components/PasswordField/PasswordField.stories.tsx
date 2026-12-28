import type { Meta, StoryObj } from '@storybook/react-vite';
import { PasswordField } from './PasswordField';

const meta: Meta = {
  title: 'Primitives/PasswordField',
};

export default meta;
type Story = StoryObj;

export const Default: Story = {
  render: () => (
    <div className="flex max-w-xs flex-col gap-4">
      <PasswordField.Root>
        <PasswordField.Group>
          <PasswordField.Input aria-label="API token" placeholder="Enter token" />
          <PasswordField.Toggle />
        </PasswordField.Group>
      </PasswordField.Root>

      <PasswordField.Root size="sm">
        <PasswordField.Group>
          <PasswordField.Input aria-label="Compact token" placeholder="Compact size" />
          <PasswordField.Toggle />
        </PasswordField.Group>
      </PasswordField.Root>

      <PasswordField.Root disabled>
        <PasswordField.Group>
          <PasswordField.Input aria-label="Disabled token" defaultValue="readonly-secret" />
          <PasswordField.Toggle />
        </PasswordField.Group>
      </PasswordField.Root>
    </div>
  ),
};
