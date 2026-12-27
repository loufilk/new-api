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
import { beforeEach, expect, test, vi } from 'vitest'

import { getUserLogs, getUserLogStats } from '@/features/usage-logs/api'

import { loadTodayStats, reconcileSpending } from '../today-stats'

vi.mock('@/features/usage-logs/api', () => ({
  getUserLogs: vi.fn(),
  getUserLogStats: vi.fn(),
}))
beforeEach(() => vi.resetAllMocks())
const range = { midnight: 100, now: 223 }
const basic = { quota: 6500, rpm: 1, tpm: 12 }
test.each([0, 8, null])(
  'uses requests and errors %s directly without reading user logs',
  async (errors) => {
    const data = { ...basic, requests: 5, errors }
    vi.mocked(getUserLogStats).mockResolvedValue({ success: true, data })
    expect(await loadTodayStats(range)).toMatchObject({
      quota: 6500,
      requests: 5,
      errors,
    })
    expect(getUserLogStats).toHaveBeenCalledWith({
      start_timestamp: 100,
      end_timestamp: 223,
    })
    expect(getUserLogs).not.toHaveBeenCalled()
  }
)
test('uses a single filtered page only on legacy servers without the counters', async () => {
  vi.mocked(getUserLogStats).mockResolvedValue({ success: true, data: basic })
  vi.mocked(getUserLogs).mockResolvedValue({
    success: true,
    data: { page: 1, page_size: 1, items: [], total: 6 },
  })
  expect(await loadTodayStats(range)).toMatchObject({ errors: 6 })
  expect(getUserLogs).toHaveBeenCalledWith({
    start_timestamp: 100,
    end_timestamp: 223,
    p: 1,
    page_size: 1,
    type: 5,
  })
})

test('the hourly projection must catch up before showing zero spend or forecasting the balance', () => {
  const empty = { today: 0, requestsToday: 0, lastDay: 0, hours: [0, 0] }
  const current = { quota: 150000, requests: 2 }
  expect(reconcileSpending(empty, current)).toEqual({
    today: 150000,
    requests: 2,
    hours: undefined,
    lastDay: undefined,
  })
  const synced = {
    ...empty,
    today: 150000,
    requestsToday: 2,
    lastDay: 175000,
    hours: [25000, 150000],
  }
  expect(reconcileSpending(synced, current)).toEqual({
    today: 150000,
    requests: 2,
    hours: synced.hours,
    lastDay: 175000,
  })
  expect(reconcileSpending(synced, undefined)).toEqual({
    today: 150000,
    requests: 2,
    hours: synced.hours,
    lastDay: 175000,
  })
  expect(reconcileSpending(empty, { quota: 0, requests: 0 }).lastDay).toBe(0)
})

test('spending that the hourly projection has not recorded yet counts towards the current hour', () => {
  const lagging = {
    today: 150000,
    requestsToday: 2,
    lastDay: 175000,
    hours: [25000, 150000],
  }
  expect(reconcileSpending(lagging, { quota: 160000, requests: 3 })).toEqual({
    today: 160000,
    requests: 3,
    hours: [25000, 160000],
    lastDay: 185000,
  })
  expect(lagging.hours).toEqual([25000, 150000])
})

test('a ledger read just before the hourly projection does not remove recorded spending', () => {
  const ahead = {
    today: 160000,
    requestsToday: 3,
    lastDay: 160000,
    hours: [0, 160000],
  }
  expect(reconcileSpending(ahead, { quota: 150000, requests: 2 })).toEqual({
    today: 150000,
    requests: 2,
    hours: [0, 160000],
    lastDay: 160000,
  })
})

test('an hourly projection that misses more than it holds is not charted', () => {
  const partial = {
    today: 1000,
    requestsToday: 1,
    lastDay: 1000,
    hours: [0, 1000],
  }
  expect(reconcileSpending(partial, { quota: 150000, requests: 9 })).toEqual({
    today: 150000,
    requests: 9,
    hours: undefined,
    lastDay: undefined,
  })
})
