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
  createServerError,
  requireServerSuccess,
} from '@/lib/server-error-message'

const count = z.number().int().nonnegative()
const poolSchema = z.object({
  max_open: count,
  open: count,
  in_use: count,
  idle: count,
  wait_count: count,
  wait_duration_ms: count,
})

export const speedBillingStatusSchema = z.object({
  node_name: z.string(),
  sampled_at: count,
  accounting: z.object({
    enabled: z.boolean(),
    consumer_running: z.boolean(),
    enqueued: count,
    applied: count,
    duplicates: count,
    direct_fallbacks: count,
    failures: count,
    lost: count,
    dead_letters: count,
    hold_fail_open: count,
    hold_release_errors: count,
    pending: count,
    stream_length: count,
    last_commit_unix: count,
    committed_batches: count,
    committed_events: count,
    commit_duration_ns: z.number().nonnegative(),
    subscription_period_skips: count,
  }),
  display_logs: z.object({
    accepted: count,
    written: count,
    dropped: count,
    failed: count,
    batches: count,
    failed_batches: count,
    pending: count,
    buffered_bytes: count,
    last_error_at: count,
  }),
  tasks: z.object({ unknown_delivery_estimates: count }),
  failed: z
    .object({ dead_letters: count, inbox_review: count, total: count })
    .nullish(),
  configuration: z.object({
    workers: count,
    batch_size: count,
    flush_interval_ms: count,
    stream_max_length: count,
    balance_cache_ms: count,
    hold_ttl_seconds: z.number().nonnegative(),
    output_estimate_tokens: count,
  }),
  main_pool: poolSchema.nullable(),
  log_pool: poolSchema.nullable(),
  storage: z.object({
    main_database_type: z.string(),
    log_database_type: z.string(),
    log_database_separate: z.boolean(),
    redis_enabled: z.boolean(),
    shadow_projection_enabled: z.boolean(),
  }),
  queue: z.object({
    available: z.boolean(),
    sampled_at: count,
    stream_length: count.nullable(),
    pending: count.nullable(),
    dead_letters: count.nullable(),
    error: z.string().optional(),
  }),
})

export type SpeedBillingStatus = z.infer<typeof speedBillingStatusSchema>
export type SpeedBillingPool = z.infer<typeof poolSchema>

const deadLetterSchema = z.object({
  id: z.string().max(64),
  attempts: z.string(),
  error: z.string(),
  event: z.object({
    event_id: z.string(),
    request_id: z.string(),
    user_id: z.number().int(),
    token_id: z.number().int(),
    quota: z.number().int(),
    funding_source: z.string(),
    model_name: z.string(),
    created_at: z.number().int(),
    adjustment: z.boolean(),
  }),
})
export type SpeedBillingDeadLetter = z.infer<typeof deadLetterSchema>

function responseData(response: unknown): unknown {
  requireServerSuccess(response)
  const envelope = z
    .object({ success: z.literal(true), data: z.unknown() })
    .safeParse(response)
  if (!envelope.success) {
    throw createServerError({ message: 'Invalid server response' })
  }
  return envelope.data.data
}

export async function getSpeedBillingStatus(
  signal?: AbortSignal
): Promise<SpeedBillingStatus> {
  const response = await api.get('/api/billing/speed/status', { signal })
  return speedBillingStatusSchema.parse(responseData(response.data))
}

export async function getSpeedBillingDeadLetters(
  signal?: AbortSignal
): Promise<SpeedBillingDeadLetter[]> {
  const response = await api.get('/api/billing/speed/dead-letters', {
    signal,
    params: { limit: 50 },
  })
  return z.array(deadLetterSchema).parse(responseData(response.data))
}

export async function replaySpeedBillingDeadLetter(id: string): Promise<void> {
  if (!/^[0-9]+-[0-9]+$/.test(id) || id.length > 64) {
    throw createServerError({ message: 'Invalid event ID' })
  }
  const response = await api.post(
    `/api/billing/speed/dead-letters/${encodeURIComponent(id)}/replay`,
    undefined,
    {
      skipBusinessError: true,
      skipErrorHandler: true,
      skipAuthRefresh: true,
    }
  )
  requireServerSuccess(response.data)
}

const replayResultSchema = z.object({
  replayed: count,
  skipped: count,
  remaining: count,
})
export type SpeedBillingReplayResult = z.infer<typeof replayResultSchema>

export async function replayFailedSpeedBilling(): Promise<SpeedBillingReplayResult> {
  const response = await api.post(
    '/api/billing/speed/failed/replay',
    undefined,
    {
      skipBusinessError: true,
      skipErrorHandler: true,
      skipAuthRefresh: true,
    }
  )
  return replayResultSchema.parse(responseData(response.data))
}
