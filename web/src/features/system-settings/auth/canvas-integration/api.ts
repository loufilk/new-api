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

const configSchema = z.object({
  enabled: z.boolean(),
  site_url: z.string(),
  redirect_uris: z.array(z.string()),
  allowed_groups: z.array(z.string()),
  token_name: z.string(),
  code_ttl_seconds: z.number().int(),
  secret_configured: z.boolean(),
  secret_slots: z.number().int(),
  configuration_source: z.enum(['database', 'environment', 'default']),
  status: z.enum(['disabled', 'incomplete', 'ready']),
  missing_fields: z.array(
    z
      .enum(['site_url', 'redirect_uris', 'secret', 'configuration'])
      .catch('configuration')
  ),
  // Never cache the free-form validation_error or legacy group names.
  validation_code: z
    .enum(['CANVAS_LINK_LEGACY_GROUPS', 'CANVAS_LINK_CONFIG_REVIEW_REQUIRED'])
    .catch('CANVAS_LINK_CONFIG_REVIEW_REQUIRED')
    .optional(),
  suggested_redirect_uri: z.string(),
  authorize_path: z.string(),
  exchange_path: z.string(),
  text_token_enabled: z.boolean(),
  text_token_name: z.string(),
  text_models: z.array(z.string()),
  /** Issued text keys a save with the text key off could not delete yet. */
  text_tokens_pending_revocation: z.number().int().optional(),
})

export type CanvasIntegrationConfig = z.infer<typeof configSchema>
export type CanvasIntegrationUpdate = Pick<
  CanvasIntegrationConfig,
  | 'enabled'
  | 'site_url'
  | 'redirect_uris'
  | 'allowed_groups'
  | 'token_name'
  | 'text_token_enabled'
  | 'text_token_name'
  | 'text_models'
> & { secret?: string }

// Match only the status and the stable code on the actual HTTP response.
const writeError = z.object({
  response: z.object({
    status: z.number(),
    data: z.object({ code: z.string() }),
  }),
})

export function canvasWriteIssue(error: unknown) {
  const result = writeError.safeParse(error)
  if (!result.success) return
  const {
    status,
    data: { code },
  } = result.data.response
  if (status === 400 && code === 'CANVAS_LINK_INVALID_CONFIG') return 'invalid'
  if (status !== 409) return
  if (code === 'CANVAS_LINK_CONFIG_CHANGED') return 'changed'
  if (code === 'CANVAS_LINK_CONFIG_REVIEW_REQUIRED') return 'review'
}

const requestOptions = { skipErrorHandler: true }
// Refresh credentials before a write if needed; never replay the write on 401.
const writeOptions = {
  ...requestOptions,
  // Bounds transport only, not credential refresh or server commit.
  timeout: 30_000,
  singleUseAuthorization: true,
  skipAuthRefresh: true,
}

function responseData(response: unknown): unknown {
  requireServerSuccess(response)
  const parsed = z
    .object({ success: z.literal(true), data: z.unknown() })
    .safeParse(response)
  if (!parsed.success) {
    throw createServerError({ message: 'Invalid server response' })
  }
  return parsed.data.data
}

export async function getCanvasIntegration(signal?: AbortSignal) {
  const response = await api.get('/api/option/canvas-link', {
    ...requestOptions,
    timeout: 15_000,
    signal,
  })
  return configSchema.parse(responseData(response.data))
}

// This request never supplies an editor snapshot or populates the config cache.
export async function reviewCanvasKeyName(signal: AbortSignal) {
  const response = await api.get('/api/option/canvas-link', {
    ...requestOptions,
    params: { review_legacy_name: '1' },
    skipAuthRefresh: true,
    timeout: 15_000,
    signal,
  })
  if (response.status !== 200) return null
  const result = z
    .strictObject({
      success: z.literal(true),
      data: z.strictObject({
        validation_code: z.literal('CANVAS_LINK_V1_NAME_CONFLICT'),
        saved_enabled: z.boolean(),
      }),
    })
    .safeParse(response.data)
  return result.success ? result.data.data.saved_enabled : null
}

export async function updateCanvasIntegration(
  values: CanvasIntegrationUpdate,
  signal: AbortSignal
) {
  const response = await api.put('/api/option/canvas-link', values, {
    ...writeOptions,
    signal,
  })
  return configSchema.parse(responseData(response.data))
}

export async function rotateCanvasSecret(
  keepPrevious: boolean,
  signal: AbortSignal
) {
  const response = await api.post(
    '/api/option/canvas-link/rotate-secret',
    { keep_previous: keepPrevious },
    { ...writeOptions, signal }
  )
  return z
    .object({ secret: z.string().min(1), config: configSchema })
    .parse(responseData(response.data))
}

export async function deactivatePreviousCanvasSecret(signal: AbortSignal) {
  const response = await api.put(
    '/api/option/canvas-link',
    { remove_previous_secret: true },
    { ...writeOptions, signal }
  )
  return configSchema.parse(responseData(response.data))
}

/** Matches the deployed Canvas server's public callback, including a base path. */
export function canvasCallbackUrl(siteUrl: string): string {
  try {
    const url = new URL(siteUrl.trim())
    if (
      !['https:', 'http:'].includes(url.protocol) ||
      url.username ||
      url.password ||
      url.search ||
      url.hash
    ) {
      return ''
    }
    return `${url.href.replace(/\/+$/, '')}/api/auth/callback`
  } catch {
    return ''
  }
}

export function isCanvasCallbackUrl(value: string): boolean {
  try {
    const url = new URL(value)
    return (
      ['https:', 'http:'].includes(url.protocol) &&
      !url.username &&
      !url.password &&
      !url.hash &&
      !url.searchParams.has('code') &&
      !url.searchParams.has('state')
    )
  } catch {
    return false
  }
}
