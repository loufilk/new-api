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
import { expect, it, vi } from 'vitest'

import { adminGroupOption, AdminGroupCatalog } from '@/lib/admin-group-names'

import { GroupBadge } from '../group-badge'
import { MultiSelect } from '../multi-select'

const catalog = {
  'old-A': { label: 'Claude Pro' },
  'old-B': { label: 'Claude Pro' },
}

it('shows the marketplace label with the ID on hover, honoring masking and fallbacks', () => {
  render(
    <AdminGroupCatalog value={catalog}>
      <GroupBadge group='old-A' />
      <GroupBadge group='old-B' label='••••' />
      <GroupBadge group='unknown' />
    </AdminGroupCatalog>
  )
  expect(screen.getByTitle('Claude Pro · old-A')).toHaveTextContent(
    'Claude Pro'
  )
  expect(screen.getByText('••••')).toBeVisible()
  expect(screen.queryByTitle(/old-B/)).toBeNull()
  expect(screen.getByText('unknown')).toBeVisible()
})

it.each(['Claude Pro', 'old-B'])(
  'finds channel groups by %s and submits the exact ID even with duplicate names',
  async (term) => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    render(
      <MultiSelect
        aria-label='Groups'
        searchByLabel
        options={Object.keys(catalog).map((id) =>
          adminGroupOption(id, catalog)
        )}
        selected={[]}
        onChange={onChange}
      />
    )
    const input = screen.getByRole('combobox', { name: 'Groups' })
    await user.click(input)
    await user.type(input, term)
    await user.click(
      await screen.findByRole('option', { name: 'Claude Pro · old-B' })
    )
    expect(onChange).toHaveBeenCalledWith(['old-B'])
  }
)
