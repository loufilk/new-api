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
import { getUserLogs, getUserLogStats } from '@/features/usage-logs/api'
import { requireServerSuccess } from '@/lib/server-error-message'

export async function loadTodayStats(range: { midnight: number; now: number }) {
  const bounds = { start_timestamp: range.midnight, end_timestamp: range.now }
  const stats = requireServerSuccess(await getUserLogStats(bounds)).data
  if (!stats) throw new Error('Missing usage statistics')
  // Zero is a measured value, null means that the server does not log errors.
  // Only older servers need the paginated count.
  if (stats.errors !== undefined) return stats
  const legacy = requireServerSuccess(
    await getUserLogs({ ...bounds, p: 1, page_size: 1, type: 5 })
  )
  return { ...stats, errors: legacy.data?.total }
}

type HourlyUsage = {
  today: number
  requestsToday: number
  lastDay: number
  hours: number[]
}

/**
 * The hourly projection is written every few minutes, so it lags behind the
 * ledger while requests keep coming. The missing amount was spent just now and
 * belongs to the current hour. A projection that misses more than it holds, or
 * is still empty, says nothing about the last day and is not shown.
 */
export function reconcileSpending(
  hourly: HourlyUsage | undefined,
  ledger: { quota: number; requests?: number } | undefined
) {
  const result = {
    today: ledger?.quota ?? hourly?.today,
    requests: ledger?.requests ?? hourly?.requestsToday,
  }
  const pending = Math.max(0, (ledger?.quota ?? 0) - (hourly?.today ?? 0))
  if (!hourly || pending > hourly.lastDay) {
    return { ...result, lastDay: undefined, hours: undefined }
  }
  return {
    ...result,
    lastDay: hourly.lastDay + pending,
    hours: hourly.hours.map((quota, index) =>
      index === hourly.hours.length - 1 ? quota + pending : quota
    ),
  }
}
