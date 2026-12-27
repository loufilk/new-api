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
import { expect, it } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'

import { UptimeSparkline } from '../components/model-details-uptime-sparkline'
import { successSamples } from '../lib/market-measurements'

it('ignores invalid timestamps while retaining measured zero-success buckets', () => {
  const valid = { ts: 7200, success_rate: 0 }
  expect(
    successSamples({
      recent_success_series: [
        { ts: -1, success_rate: 92 },
        valid,
        { ts: 1e15, success_rate: 95 },
        { ts: 10800, success_rate: null },
      ],
    })
  ).toEqual([valid])
})

it('does not invent an overall rate when only individual intervals are published', () => {
  render(
    <TooltipProvider>
      <UptimeSparkline
        emptyLabel='Unavailable'
        overallSuccessRate={null}
        series={[
          { date: '2026-12-26', uptime_pct: 99 },
          { date: '2026-12-27', uptime_pct: 1 },
        ]}
      />
    </TooltipProvider>
  )
  expect(screen.queryByText('50.00%')).not.toBeInTheDocument()
  expect(screen.getByRole('img')).not.toHaveAccessibleName(/50\.00%/)
  expect(screen.getByText('Unavailable')).toBeVisible()
})
