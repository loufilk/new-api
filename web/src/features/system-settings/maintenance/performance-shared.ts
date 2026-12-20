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
import * as z from 'zod'

/**
 * IMPORTANT: react-hook-form 7 interprets dotted `name` strings as nested
 * paths. If we declare the schema with literal flat keys like
 * `'performance_setting.disk_cache_enabled'`, the form state diverges from
 * what zod validates and saves silently turn into no-ops. So we model the
 * form internally with proper nested objects and only flatten back to the
 * server-side key format right before persisting.
 */
export const perfSchema = z.object({
  performance_setting: z.object({
    disk_cache_enabled: z.boolean(),
    disk_cache_threshold_mb: z.coerce.number().min(1),
    disk_cache_max_size_mb: z.coerce.number().min(100),
    disk_cache_path: z.string(),
    monitor_enabled: z.boolean(),
    monitor_cpu_threshold: z.coerce.number().min(0),
    monitor_memory_threshold: z.coerce.number().min(0).max(100),
    monitor_disk_threshold: z.coerce.number().min(0).max(100),
    monitor_go_memory_threshold: z.coerce.number().int().min(0).max(100),
    body_memory_budget_mb: z.coerce.number().int().min(-1),
    body_read_grace_seconds: z.coerce.number().int().min(1),
    body_read_min_rate_kb: z.coerce.number().int().min(0),
    user_max_inflight: z.coerce.number().int().min(0),
    arrears_reject_threshold: z.coerce.number().int().min(0),
    release_request_payload_enabled: z.boolean(),
    body_memory_first_enabled: z.boolean(),
  }),
})

export type PerfFormInput = z.input<typeof perfSchema>
export type PerfFormValues = z.output<typeof perfSchema>

export type FlatPerfDefaults = {
  'performance_setting.disk_cache_enabled': boolean
  'performance_setting.disk_cache_threshold_mb': number
  'performance_setting.disk_cache_max_size_mb': number
  'performance_setting.disk_cache_path': string
  'performance_setting.monitor_enabled': boolean
  'performance_setting.monitor_cpu_threshold': number
  'performance_setting.monitor_memory_threshold': number
  'performance_setting.monitor_disk_threshold': number
  'performance_setting.monitor_go_memory_threshold': number
  'performance_setting.body_memory_budget_mb': number
  'performance_setting.body_read_grace_seconds': number
  'performance_setting.body_read_min_rate_kb': number
  'performance_setting.user_max_inflight': number
  'performance_setting.arrears_reject_threshold': number
  'performance_setting.release_request_payload_enabled': boolean
  'performance_setting.body_memory_first_enabled': boolean
}

export const buildFormDefaults = (
  defaults: FlatPerfDefaults
): PerfFormInput => ({
  performance_setting: {
    disk_cache_enabled: defaults['performance_setting.disk_cache_enabled'],
    disk_cache_threshold_mb:
      defaults['performance_setting.disk_cache_threshold_mb'],
    disk_cache_max_size_mb:
      defaults['performance_setting.disk_cache_max_size_mb'],
    disk_cache_path: defaults['performance_setting.disk_cache_path'] ?? '',
    monitor_enabled: defaults['performance_setting.monitor_enabled'],
    monitor_cpu_threshold:
      defaults['performance_setting.monitor_cpu_threshold'],
    monitor_memory_threshold:
      defaults['performance_setting.monitor_memory_threshold'],
    monitor_disk_threshold:
      defaults['performance_setting.monitor_disk_threshold'],
    monitor_go_memory_threshold:
      defaults['performance_setting.monitor_go_memory_threshold'],
    body_memory_budget_mb:
      defaults['performance_setting.body_memory_budget_mb'],
    body_read_grace_seconds:
      defaults['performance_setting.body_read_grace_seconds'],
    body_read_min_rate_kb:
      defaults['performance_setting.body_read_min_rate_kb'],
    user_max_inflight: defaults['performance_setting.user_max_inflight'],
    arrears_reject_threshold:
      defaults['performance_setting.arrears_reject_threshold'],
    release_request_payload_enabled:
      defaults['performance_setting.release_request_payload_enabled'],
    body_memory_first_enabled:
      defaults['performance_setting.body_memory_first_enabled'],
  },
})

export const normalizeFormValues = (
  values: PerfFormValues
): FlatPerfDefaults => ({
  'performance_setting.disk_cache_enabled':
    values.performance_setting.disk_cache_enabled,
  'performance_setting.disk_cache_threshold_mb':
    values.performance_setting.disk_cache_threshold_mb,
  'performance_setting.disk_cache_max_size_mb':
    values.performance_setting.disk_cache_max_size_mb,
  'performance_setting.disk_cache_path':
    values.performance_setting.disk_cache_path ?? '',
  'performance_setting.monitor_enabled':
    values.performance_setting.monitor_enabled,
  'performance_setting.monitor_cpu_threshold':
    values.performance_setting.monitor_cpu_threshold,
  'performance_setting.monitor_memory_threshold':
    values.performance_setting.monitor_memory_threshold,
  'performance_setting.monitor_disk_threshold':
    values.performance_setting.monitor_disk_threshold,
  'performance_setting.monitor_go_memory_threshold':
    values.performance_setting.monitor_go_memory_threshold,
  'performance_setting.body_memory_budget_mb':
    values.performance_setting.body_memory_budget_mb,
  'performance_setting.body_read_grace_seconds':
    values.performance_setting.body_read_grace_seconds,
  'performance_setting.body_read_min_rate_kb':
    values.performance_setting.body_read_min_rate_kb,
  'performance_setting.user_max_inflight':
    values.performance_setting.user_max_inflight,
  'performance_setting.arrears_reject_threshold':
    values.performance_setting.arrears_reject_threshold,
  'performance_setting.release_request_payload_enabled':
    values.performance_setting.release_request_payload_enabled,
  'performance_setting.body_memory_first_enabled':
    values.performance_setting.body_memory_first_enabled,
})

export function formatBytes(bytes: number, decimals = 2): string {
  if (!bytes || Number.isNaN(bytes)) return '0 Bytes'
  if (bytes === 0) return '0 Bytes'
  if (bytes < 0) return `-${formatBytes(-bytes, decimals)}`
  const k = 1024
  const sizes = ['Bytes', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(Math.abs(bytes)) / Math.log(k))
  if (i < 0 || i >= sizes.length) return `${bytes} Bytes`
  return `${Number.parseFloat((bytes / Math.pow(k, i)).toFixed(decimals))} ${
    sizes[i]
  }`
}

export type PerformanceStats = {
  cache_stats?: {
    current_disk_usage_bytes: number
    disk_cache_max_bytes: number
    active_disk_files: number
    disk_cache_hits: number
    current_memory_usage_bytes: number
    active_memory_buffers: number
    memory_cache_hits: number
    /** Budget for request bodies held in memory, bytes; 0 = unlimited. */
    memory_budget_bytes?: number
    disk_written_bytes?: number
    disk_written_files?: number
  }
  disk_space_info?: {
    total: number
    free: number
    used: number
    used_percent: number
  }
  memory_stats?: {
    alloc: number
    total_alloc: number
    sys: number
    num_gc: number
    num_goroutine: number
    /** GOMEMLIMIT in bytes; 0 = not set. */
    go_memory_limit?: number
    /** Memory the Go runtime cannot free, percent of GOMEMLIMIT. */
    go_memory_usage?: number
    /** Share of CPU time spent in garbage collection, percent. */
    gc_cpu_usage?: number
  }
  disk_cache_info?: {
    path: string
    file_count: number
    total_size: number
  }
  config?: {
    is_running_in_container: boolean
  }
}
