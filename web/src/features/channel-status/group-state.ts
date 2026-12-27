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
import { getSuccessRateLevel } from '@/features/performance-metrics/lib/format'

export type GroupState = 'healthy' | 'degraded' | 'down' | 'offline' | 'unknown'

type Health = {
  available: boolean
  metrics_available: boolean
  success_rate: number | null
  buckets: Array<{ success_rate: number | null }>
}

const RECENT_HOURS = 3
const MIN_RECENT_SAMPLES = 2

/**
 * A day's average hides an outage that started an hour ago, and keeps blaming
 * a group that has already recovered. Recent hours decide when there are
 * enough of them; otherwise the 24-hour figure does.
 */
export function currentSuccessRate(health: Health): number | null {
  if (!health.metrics_available) return null
  const recent = health.buckets
    .slice(-RECENT_HOURS)
    .map((bucket) => bucket.success_rate)
    .filter((rate): rate is number => rate != null)
  if (recent.length >= MIN_RECENT_SAMPLES) {
    return recent.reduce((sum, rate) => sum + rate, 0) / recent.length
  }
  return health.success_rate
}

export function groupState(health: Health): GroupState {
  if (!health.available) return 'offline'
  const rate = currentSuccessRate(health)
  if (rate == null) return 'unknown'
  const level = getSuccessRateLevel(rate)
  if (level === 'critical') return 'down'
  if (level === 'warning') return 'degraded'
  return 'healthy'
}

export const GROUP_STATE_META: Record<
  GroupState,
  { label: string; text: string; dot: string }
> = {
  healthy: { label: 'Operational', text: 'text-success', dot: 'bg-success' },
  degraded: { label: 'Unstable', text: 'text-warning', dot: 'bg-amber-500' },
  down: { label: 'Failing', text: 'text-destructive', dot: 'bg-destructive' },
  offline: {
    label: 'No enabled route',
    text: 'text-destructive',
    dot: 'bg-destructive',
  },
  unknown: {
    label: 'Too few requests',
    text: 'text-muted-foreground',
    dot: 'bg-muted-foreground/50',
  },
}
