import type { Meta, StoryObj } from '@storybook/react-vite';
import { Field } from './Field';

const meta: Meta = {
  title: 'Primitives/Field',
};

export default meta;
type Story = StoryObj;

function FieldDemo() {
  return (
    <div className="flex max-w-md flex-col gap-5">
      <Field.Root>
        <Field.Label>Service endpoint</Field.Label>
        <Field.Control placeholder="https://console.example.local" />
        <Field.Description>Internal hostname used for health probes.</Field.Description>
      </Field.Root>

      <Field.Root size="sm" invalid>
        <Field.Label>API prefix</Field.Label>
        <Field.Control defaultValue="invalid path" />
        <Field.Error match>Must start with a leading slash and contain no spaces.</Field.Error>
      </Field.Root>

      <Field.Root>
        <Field.Label>Release notes</Field.Label>
        <Field.Control render={<textarea />} placeholder="Summarize changes in this rollout..." />
      </Field.Root>
    </div>
  );
}

export const Default: Story = {
  render: () => <FieldDemo />,
};
