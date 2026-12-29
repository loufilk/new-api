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

// ============================================================================
// API Key Schema & Types
// ============================================================================

export const apiKeySchema = z.object({
  id: z.number(),
  name: z.string(),
  key: z.string(),
  settings_version: z.number().int().positive().optional(),
  effective_status: z.number().int().optional(),
  status: z.number(), // 1: enabled, 2: disabled, 3: expired, 4: exhausted
  daily_quota: z.number().int().nonnegative().optional(),
  daily_used_quota: z.number().int().nonnegative().optional(),
  daily_reset_at: z.number().int().nonnegative().optional(),
  auto_transfer: z.boolean().optional(),
  pending_transfer_id: z.number().int().nonnegative().optional(),
  remain_quota: z.number(),
  used_quota: z.number(),
  unlimited_quota: z.boolean(),
  expired_time: z.number(), // -1 for never expires
  created_time: z.number(),
  accessed_time: z.number(),
  smart_routing: z.boolean().optional(),
  routing_strategy: z
    .preprocess(
      // Legacy Go tokens use the empty string for the default strategy.
      (value) => (value === '' ? 'auto' : value),
      z.enum(['auto', 'success_rate', 'price', 'speed', 'per_model'])
    )
    .optional(),
  no_retry_within_group: z.boolean().optional(),
  project_label: z.string().nullish(),
  group: z.string().nullish().default(''),
  auto_groups: z.array(z.string()).nullish().default(null),
  // Set only for a key that assigns its models to several groups.
  group_routes: z
    .array(
      z.object({
        group: z.string(),
        all: z.boolean(),
        models: z.array(z.string()),
      })
    )
    .nullish(),
  cross_group_retry: z
    .preprocess((v) => {
      if (v === 1) return true
      if (v === 0) return false
      return v
    }, z.boolean())
    .optional()
    .default(false),
  model_limits_enabled: z.boolean(),
  model_limits: z.string().nullish().default(''),
  allow_ips: z.string().nullish().default(''),
  allow_user_quota_query: z.boolean().optional().default(false),
})

export type ApiKey = z.infer<typeof apiKeySchema>

export type ApiKeyGroupRoute = NonNullable<ApiKey['group_routes']>[number]

// ============================================================================
// API Request/Response Types
// ============================================================================

export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export interface GetApiKeysParams {
  p?: number
  size?: number
  status?: number[]
}

export interface GetApiKeysResponse {
  success: boolean
  message?: string
  data?: {
    items: ApiKey[]
    total: number
    page: number
    page_size: number
  }
}

export interface SearchApiKeysParams {
  keyword?: string
  token?: string
  p?: number
  size?: number
  status?: number[]
}

export interface ApiKeyFormData {
  daily_quota?: number
  auto_transfer?: boolean
  name: string
  remain_quota: number
  expired_time: number
  unlimited_quota: boolean
  model_limits_enabled: boolean
  model_limits: string
  allow_ips: string
  allow_user_quota_query?: boolean
  /** One group for every model. Never sent together with `group_routes`. */
  group?: string
  /** Older servers must reject the edit if they cannot apply the routes. */
  routing_strategy?: 'per_model'
  group_routes?: ApiKeyGroupRoute[]
}

export type ApiKeyUpdateData = Partial<ApiKeyFormData> & {
  id: number
  expected_version?: number
}

export type CCSwitchApp = 'claude' | 'codex' | 'gemini'

// ============================================================================
// Dialog Types
// ============================================================================

export type ApiKeysDialogType =
  | 'create'
  | 'update'
  | 'delete'
  | 'batch-delete'
  | 'cc-switch'
  | 'magpie'
  | 'diagnostic'
