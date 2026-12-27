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
import { expect, test, vi } from 'vitest'

import { MultiSelect } from '@/components/multi-select'

test('each selected entry has its own named remove button', async () => {
  const onChange = vi.fn()
  render(
    <MultiSelect
      options={[
        { value: '1', label: 'First' },
        { value: '2', label: 'Second' },
      ]}
      selected={['1', '2']}
      onChange={onChange}
    />
  )
  await userEvent.click(screen.getByRole('button', { name: 'Remove First' }))
  expect(onChange).toHaveBeenCalledWith(['2'])
})
