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
import { render, renderHook, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { useUpstreamRatioSyncColumns } from '../upstream-ratio-sync-columns'
import { UpstreamRatioSyncTable } from '../upstream-ratio-sync-table'

test.each([
  { sources: ['primary'], width: 420 },
  { sources: ['primary', 'secondary'], width: 320 },
])(
  'current price matches $width for all source columns',
  ({ sources, width }) => {
    const { result } = renderHook(() =>
      useUpstreamRatioSyncColumns(sources, false)
    )
    const priceColumns = result.current.filter(
      (column) => column.id === 'current' || column.id?.startsWith('upstream_')
    )
    expect(priceColumns).toHaveLength(sources.length + 1)
    for (const column of priceColumns) {
      expect(column.size).toBe(width)
      expect(column.minSize).toBe(280)
    }
  }
)

test('price selection keeps the current page and a shorter sync clamps the page', async () => {
  const user = userEvent.setup()
  const prices = Object.fromEntries(
    Array.from({ length: 12 }, (_, i) => [
      `model-${String(i).padStart(2, '0')}`,
      {
        current: { model_ratio: 1 },
        upstreams: { primary: { model_ratio: 2 } },
      },
    ])
  )
  const props = {
    prices,
    differences: {},
    selectedSources: {},
    isDisabled: false,
    isSyncing: false,
    onSelectPrices: vi.fn(),
    onUnselectPrices: vi.fn(),
  }
  const view = render(<UpstreamRatioSyncTable {...props} />)
  await user.click(screen.getByRole('button', { name: 'Go to next page' }))
  expect(screen.getByText('model-11')).toBeVisible()
  view.rerender(
    <UpstreamRatioSyncTable
      {...props}
      selectedSources={{ 'model-11': 'primary' }}
    />
  )
  expect(screen.getByText('model-11')).toBeVisible()
  expect(screen.queryByText('model-00')).not.toBeInTheDocument()
  view.rerender(
    <UpstreamRatioSyncTable
      {...props}
      prices={{ 'model-00': prices['model-00'] }}
    />
  )
  await waitFor(() => expect(screen.getByText('model-00')).toBeVisible())
})
