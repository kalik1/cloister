import { fireEvent, render, screen } from '@testing-library/react';
import React from 'react';
import { YamlInput } from './form';

// A YAML field keeps what the user types: the parent's answer to a keystroke (normalised or not) does not rewrite the text.

vi.mock('../shell/settings', () => ({ useSettings: () => [{ details: false }, () => undefined] }));

function Parent({ normalise }: { normalise: (x: unknown) => unknown }) {
  const [value, setValue] = React.useState<unknown>(undefined);
  return (
    <>
      <YamlInput label="yaml" value={value} onChange={x => setValue(normalise(x))} />
      <button onClick={() => setValue([{ key: 'from-outside' }])}>load</button>
    </>
  );
}

const type = (text: string) => fireEvent.change(screen.getByLabelText('yaml'), { target: { value: text } });
const box = () => (screen.getByLabelText('yaml') as HTMLTextAreaElement).value;

describe('YamlInput', () => {
  it('a key typed without its value stays as typed (it parses to null)', () => {
    render(<Parent normalise={x => x} />);
    type('resources:');
    expect(box()).toBe('resources:');
    type('resources:\n  # cpu first\n  - cpu');
    expect(box()).toBe('resources:\n  # cpu first\n  - cpu');
  });

  it('a parent that turns what it cannot take into nothing does not wipe the text mid-typing', () => {
    render(<Parent normalise={x => (Array.isArray(x) ? x : undefined)} />);
    type('- key: a');
    expect(box()).toBe('- key: a');
    type('key: a');
    expect(box()).toBe('key: a');
  });

  it('a value changed from outside replaces the draft', () => {
    render(<Parent normalise={x => x} />);
    type('- key: mine');
    fireEvent.click(screen.getByText('load'));
    expect(box()).toBe('- key: from-outside\n');
  });
});
