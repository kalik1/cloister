import { fireEvent, render, screen } from '@testing-library/react';
import React from 'react';
import { DataTable } from './DataTable';

// "Select all" selects what the table shows: a bulk action never reaches rows past "Show all".

const rows = Array.from({ length: 5 }, (_, i) => ({ name: `b${i}` }));

function Table({ onChange }: { onChange: (s: Set<string>) => void }) {
  const [sel, setSel] = React.useState(new Set<string>());
  return (
    <DataTable
      label="t"
      rows={rows}
      rowKey={r => r.name}
      columns={[{ id: 'name', header: 'Name', cell: r => r.name, sort: r => r.name }]}
      selectable
      selected={sel}
      onSelectedChange={s => {
        setSel(s);
        onChange(s);
      }}
      pageSize={2}
    />
  );
}

describe('DataTable selection', () => {
  it('Select all selects the rows shown only, and says how many', () => {
    const seen: Set<string>[] = [];
    render(<Table onChange={s => seen.push(s)} />);
    fireEvent.click(screen.getByLabelText('Select the 2 rows shown'));
    expect([...seen[0]].sort()).toEqual(['b0', 'b1']);
  });

  it('after Show all, Select all selects them all', () => {
    const seen: Set<string>[] = [];
    render(<Table onChange={s => seen.push(s)} />);
    fireEvent.click(screen.getByText('Show all 5'));
    fireEvent.click(screen.getByLabelText('Select all'));
    expect(seen[0].size).toBe(5);
  });
});
