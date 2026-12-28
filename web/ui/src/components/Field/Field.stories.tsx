import { useId } from 'react';
import type { Meta, StoryObj } from '@storybook/react-vite';
import { Field, Textarea } from './Field';

const meta: Meta = {
  title: 'Primitives/Field',
};

export default meta;
type Story = StoryObj;

function FieldDemo() {
  const notesId = useId();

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

      <div className="flex flex-col gap-1.5">
        <label htmlFor={notesId} className="text-sm font-medium text-ink">
          Release notes
        </label>
        <Textarea id={notesId} placeholder="Summarize changes in this rollout..." />
      </div>
    </div>
  );
}

export const Default: Story = {
  render: () => <FieldDemo />,
};
