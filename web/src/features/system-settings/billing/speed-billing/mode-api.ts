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

export const billingModeSchema = z.enum(['strict', 'speed_first'])
const revision = z.number().int().nonnegative().max(Number.MAX_SAFE_INTEGER)
const count = z.number().int().nonnegative()
export const billingModeChangeSchema = z.object({
  target_mode: billingModeSchema,
  expected_revision: revision,
})
export type BillingModeChange = z.infer<typeof billingModeChangeSchema>

const controlSchema = z.object({
  retain_strict_responsibilities: z.boolean().optional(),
  target_mode: billingModeSchema,
  revision,
  updated_at: count,
  updated_by: count,
})
const acknowledgmentSchema = z.object({
  capability: count,
  runtime_ready: z.boolean(),
  process_role: z.string(),
  gateway_ingress: z.boolean(),
  settlement_worker: z.boolean(),
  target_mode: billingModeSchema,
  control_revision: revision,
  reason: z.string().optional(),
})
export const billingModeStatusSchema = controlSchema.extend({
  enabled: z.boolean(),
  state: z.enum(['ready', 'pending', 'blocked', 'disabled']),
  ready: z.boolean(),
  can_switch: z.boolean(),
  nodes_ready: z.boolean(),
  reason: z.string().optional(),
  local: acknowledgmentSchema,
  nodes: z.array(
    z.object({
      node_name: z.string(),
      online: z.boolean(),
      capable: z.boolean(),
      runtime_ready: z.boolean(),
      ready: z.boolean(),
      process_role: z.string(),
      gateway_ingress: z.boolean(),
      settlement_worker: z.boolean(),
      applied_mode: z.string(),
      applied_revision: revision,
      reason: z.string().optional(),
    })
  ),
  accounts: z
    .object({
      retained_accounts: count.optional(),
      enrolled: count,
      strict: count,
      speed_first: count,
      waiting: count,
      blocked: count,
      ready: z.boolean(),
      reason: z.string().optional(),
      reasons: z.record(z.string(), count).optional(),
      accounts: z
        .array(
          z.object({
            user_id: count,
            effective_mode: billingModeSchema,
            target_mode: billingModeSchema,
            phase: z.string(),
            blocker: z.string(),
            active_requests: count,
            pending_events: count,
            unknown_requests: count,
          })
        )
        .max(20)
        .optional(),
    })
    .nullable(),
})
export type BillingModeStatus = z.infer<typeof billingModeStatusSchema>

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

export async function getBillingModeStatus(
  signal?: AbortSignal
): Promise<BillingModeStatus> {
  const response = await api.get('/api/billing/speed/mode', { signal })
  return billingModeStatusSchema.parse(responseData(response.data))
}

export async function updateBillingMode(
  change: BillingModeChange
): Promise<z.infer<typeof controlSchema>> {
  const response = await api.put(
    '/api/billing/speed/mode',
    billingModeChangeSchema.parse(change),
    {
      skipBusinessError: true,
      skipErrorHandler: true,
      skipAuthRefresh: true,
    }
  )
  return controlSchema.parse(responseData(response.data))
}
