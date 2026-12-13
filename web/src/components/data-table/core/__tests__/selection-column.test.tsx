/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useMemo } from 'react'
import { expect, it } from 'vitest'

import { useDataTable } from '../../hooks/use-data-table'
import { DataTableView } from '../data-table-view'
import { createSelectionColumn } from '../selection-column'

type Entry = { id: string; selectable?: boolean }
const entries: Entry[] = [{ id: 'A' }, { id: 'B' }, { id: 'C' }]

function Fixture({
  data = entries,
  selectAllLabel = 'Select all',
  named = true,
  className,
  manualPagination = false,
  globalFilter = '',
}: {
  data?: Entry[]
  selectAllLabel?: string
  named?: boolean
  className?: string
  manualPagination?: boolean
  globalFilter?: string
}) {
  const columns = useMemo(
    () => [
      createSelectionColumn<Entry>({
        selectAllLabel,
        rowLabel: named ? (row) => `Select ${row.original.id}` : 'Select row',
        className,
      }),
      { accessorKey: 'id', header: 'ID' },
    ],
    [selectAllLabel, named, className]
  )
  const { table } = useDataTable({
    data,
    columns,
    getRowId: (row) => row.id,
    enableRowSelection: (row) => row.original.selectable !== false,
    manualPagination,
    manualFiltering: manualPagination,
    globalFilter,
    initialPagination: { pageIndex: 0, pageSize: 2 },
  })
  return (
    <>
      <DataTableView table={table} />
      <output aria-label='Selected IDs'>
        {table
          .getSelectedRowModel()
          .rows.map((row) => row.id)
          .sort()
          .join(',')}
      </output>
      <button type='button' onClick={() => table.previousPage()}>
        Previous
      </button>
      <button type='button' onClick={() => table.nextPage()}>
        Next
      </button>
    </>
  )
}

it('keeps the selection column unsortable, unhideable, and 40 pixels wide', () => {
  const column = createSelectionColumn<Entry>({
    selectAllLabel: 'Select all',
    rowLabel: 'Select row',
  })
  expect(column.id).toBe('select')
  expect(column.enableSorting).toBe(false)
  expect(column.enableHiding).toBe(false)
  expect(column.size).toBe(40)
  expect(column.enableResizing).toBeUndefined()
  expect(column.meta).toBeUndefined()
})

it('selects only the current page and retains selection on other pages', async () => {
  const user = userEvent.setup()
  render(<Fixture />)
  await user.click(screen.getByRole('checkbox', { name: 'Select all' }))
  expect(screen.getByLabelText('Selected IDs')).toHaveTextContent(/^A,B$/)
  await user.click(screen.getByRole('button', { name: 'Next' }))
  expect(screen.getByRole('checkbox', { name: 'Select all' })).not.toBeChecked()
  expect(screen.getByRole('checkbox', { name: 'Select C' })).not.toBeChecked()
  await user.click(screen.getByRole('checkbox', { name: 'Select all' }))
  expect(screen.getByLabelText('Selected IDs')).toHaveTextContent(/^A,B,C$/)
  await user.click(screen.getByRole('button', { name: 'Previous' }))
  await user.click(screen.getByRole('checkbox', { name: 'Select all' }))
  expect(screen.getByLabelText('Selected IDs')).toHaveTextContent(/^C$/)
})

it('shows partial selection and clears the partial state when the page is selected', async () => {
  const user = userEvent.setup()
  render(<Fixture />)
  await user.click(screen.getByRole('checkbox', { name: 'Select A' }))
  expect(
    screen.getByRole('checkbox', { name: 'Select all' })
  ).toBePartiallyChecked()
  expect(screen.getByRole('checkbox', { name: 'Select B' })).not.toBeChecked()
  await user.click(screen.getByRole('checkbox', { name: 'Select all' }))
  expect(screen.getByRole('checkbox', { name: 'Select all' })).toBeChecked()
  expect(
    screen.getByRole('checkbox', { name: 'Select all' })
  ).not.toBePartiallyChecked()
})

it('keeps keyboard selection and per-row accessible names', async () => {
  const user = userEvent.setup()
  render(<Fixture />)
  const checkbox = screen.getByRole('checkbox', { name: 'Select B' })
  checkbox.focus()
  await user.keyboard('[Space]')
  expect(screen.getByRole('checkbox', { name: 'Select B' })).toBeChecked()
  expect(screen.getByLabelText('Selected IDs')).toHaveTextContent(/^B$/)
})

it('leaves the table row-selection predicate in charge of ineligible rows', async () => {
  const user = userEvent.setup()
  render(<Fixture data={[{ id: 'A' }, { id: 'B', selectable: false }]} />)
  await user.click(screen.getByRole('checkbox', { name: 'Select B' }))
  expect(screen.getByRole('checkbox', { name: 'Select B' })).not.toBeChecked()
  await user.click(screen.getByRole('checkbox', { name: 'Select all' }))
  expect(screen.getByLabelText('Selected IDs')).toHaveTextContent(/^A$/)
  expect(screen.getByRole('checkbox', { name: 'Select B' })).not.toBeChecked()
})

it('keeps empty pages empty when select-all is activated', async () => {
  const user = userEvent.setup()
  render(<Fixture data={[]} />)
  await user.click(screen.getByRole('checkbox', { name: 'Select all' }))
  expect(screen.getByLabelText('Selected IDs')).toBeEmptyDOMElement()
})

it('preserves generic labels, optional offset styling, and a changed header label', () => {
  const view = render(<Fixture named={false} className='translate-y-[2px]' />)
  for (const checkbox of screen.getAllByRole('checkbox')) {
    expect(checkbox).toHaveClass('translate-y-[2px]')
  }
  expect(screen.getAllByRole('checkbox', { name: 'Select row' })).toHaveLength(
    2
  )
  view.rerender(<Fixture selectAllLabel='全选' />)
  expect(
    screen.queryByRole('checkbox', { name: 'Select all' })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('checkbox', { name: '全选' })).not.toHaveClass(
    'translate-y-[2px]'
  )
  expect(screen.getByRole('checkbox', { name: 'Select A' })).toBeVisible()
})

it('keeps server page selection scoped to supplied rows with stable row IDs', async () => {
  const user = userEvent.setup()
  const view = render(<Fixture data={entries.slice(0, 2)} manualPagination />)
  await user.click(screen.getByRole('checkbox', { name: 'Select all' }))
  view.rerender(<Fixture data={entries.slice(2)} manualPagination />)
  expect(screen.getByRole('checkbox', { name: 'Select C' })).not.toBeChecked()
  await user.click(screen.getByRole('checkbox', { name: 'Select all' }))
  expect(screen.getByRole('checkbox', { name: 'Select C' })).toBeChecked()
  view.rerender(<Fixture data={entries.slice(0, 2)} manualPagination />)
  expect(screen.getByRole('checkbox', { name: 'Select A' })).toBeChecked()
  expect(screen.getByRole('checkbox', { name: 'Select B' })).toBeChecked()
})

it('limits filtered-page select-all to matching rows without clearing other selections', async () => {
  const user = userEvent.setup()
  const view = render(<Fixture />)
  await user.click(screen.getByRole('checkbox', { name: 'Select B' }))
  view.rerender(<Fixture globalFilter='A' />)
  expect(
    screen.queryByRole('checkbox', { name: 'Select B' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('checkbox', { name: 'Select all' }))
  view.rerender(<Fixture />)
  expect(screen.getByRole('checkbox', { name: 'Select A' })).toBeChecked()
  expect(screen.getByRole('checkbox', { name: 'Select B' })).toBeChecked()
  await user.click(screen.getByRole('button', { name: 'Next' }))
  expect(screen.getByRole('checkbox', { name: 'Select C' })).not.toBeChecked()
})
