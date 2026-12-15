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
import { z } from 'zod'

import { api } from '@/lib/api'

import {
  beginPageReadFreshness,
  pageReadResponseFreshness,
} from './page-read-freshness'

const count = z.number().int().nonnegative().nullish()
const timestamp = z.iso.datetime({ offset: true }).nullish()

const responseSchema = z.object({
  success: z.literal(true),
  data: z.object({
    sampled_at: timestamp,
    display_logs: z
      .object({
        backend: z.string().nullish(),
        separate_database: z.boolean().nullish(),
        retention_days: count,
        connection_state: z.string().nullish(),
        last_successful_page_read_at: timestamp,
        last_successful_page_read_duration_ms: count,
        last_failed_page_read_at: timestamp,
        successful_page_read_remaining_ms: count,
        failed_page_read_remaining_ms: count,
      })
      .nullish(),
    analytics_export: z
      .object({
        pg_producer_enabled: z.boolean().nullish(),
        worker_state: z.string().nullish(),
        pending: count,
        last_success_at: timestamp,
      })
      .nullish(),
    reconciliation: z
      .object({
        state: z.string().nullish(),
        last_checked_at: timestamp,
      })
      .nullish(),
  }),
})

export async function getClickHouseStatus(signal: AbortSignal) {
  const started = beginPageReadFreshness()
  const response = await api.get<unknown>('/api/option/clickhouse/status', {
    signal,
    skipBusinessError: true,
    skipErrorHandler: true,
  })
  const data = responseSchema.parse(response.data).data
  return {
    ...data,
    readFreshness: pageReadResponseFreshness(
      started,
      data.display_logs?.successful_page_read_remaining_ms,
      data.display_logs?.failed_page_read_remaining_ms
    ),
  }
}
