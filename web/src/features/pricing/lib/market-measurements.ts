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
import {
  formatLatency,
  formatThroughput,
  formatUptimePct,
} from '@/features/performance-metrics/lib/format'
import type {
  PerformanceSummary,
  SuccessRatePoint,
} from '@/features/performance-metrics/types'

import { validMarketTime } from './group-market-activity'

/** Use only the corresponding wire measurement. Missing data is not a zero sample. */
export function marketMeasurements(sample?: PerformanceSummary | null) {
  const latency = sample?.avg_latency_ms
  const ttft = sample?.avg_ttft_ms
  const tps = sample?.avg_tps
  const success = sample?.success_rate
  return {
    latency: measured(sample?.has_latency, latency, formatLatency, '0ms'),
    ttft: measured(sample?.has_ttft, ttft, formatLatency, '0ms'),
    tps: measured(sample?.has_tps, tps, formatThroughput, '0 t/s'),
    success:
      validMeasurement(success) && success <= 100
        ? formatUptimePct(success)
        : null,
  }
}

type SampledSummary = {
  window_start?: number
  window_end?: number
  recent_success_series?: SuccessRatePoint[]
}

/**
 * The latest 24 valid points of the model's own series, which belongs to the
 * same window as the weighted summary. The API's optional top-level seven-day
 * history is intentionally not used.
 */
export function successSamples(sample?: SampledSummary) {
  const start = sample?.window_start
  const end = sample?.window_end
  return (sample?.recent_success_series ?? [])
    .filter(
      (point): point is SuccessRatePoint & { success_rate: number } =>
        typeof point.success_rate === 'number' &&
        validMarketTime(point.ts) &&
        Number.isFinite(point.success_rate) &&
        point.success_rate >= 0 &&
        point.success_rate <= 100 &&
        (start == null || point.ts >= start) &&
        (end == null || point.ts <= end)
    )
    .sort((a, b) => a.ts - b.ts)
    .slice(-24)
}

function validMeasurement(value?: number | null): value is number {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0
}

function measured(
  present: boolean | undefined,
  value: number | undefined,
  formatter: (n: number) => string,
  zero: string
) {
  if (!present || !validMeasurement(value)) return null
  return value === 0 ? zero : formatter(value)
}
