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

const invalidConfigSchema = z.object({
  validation_code: z.enum([
    'LEGACY_TOKEN_NAME_CONFLICT',
    'INVALID_CONFIGURATION',
  ]),
})

const configSchema = z.object({
  edit_revision: z.string().regex(/^[a-f0-9]{64}$/),
  validation_code: z.never().optional(),
  validation_error: z.never().optional(),
  enabled: z.boolean(),
  site_url: z.string(),
  redirect_uris: z.array(z.string()),
  canvas_groups: z.array(z.string()),
  allowed_groups: z.array(z.string()),
  token_name: z.string(),
  code_ttl_seconds: z.number().int(),
  secret_configured: z.boolean(),
  secret_slots: z.number().int(),
  configuration_source: z.enum(['database', 'environment', 'default']),
  status: z.enum(['disabled', 'incomplete', 'ready']),
  missing_fields: z.array(z.string()),
  suggested_redirect_uri: z.string(),
  authorize_path: z.string(),
  exchange_path: z.string(),
  text_token_enabled: z.boolean(),
  text_token_name: z.string(),
  text_models: z.array(z.string()),
  /** Issued text keys a save with the text key off could not delete yet. */
  text_tokens_pending_revocation: z.number().int().min(-1).optional(),
  revocation_revision: z
    .string()
    .regex(/^[a-f0-9]{64}$/)
    .optional(),
})

export type CanvasIntegrationConfig = z.infer<typeof configSchema>
export type CanvasIntegrationUpdate = Pick<
  CanvasIntegrationConfig,
  | 'edit_revision'
  | 'enabled'
  | 'site_url'
  | 'redirect_uris'
  | 'allowed_groups'
  | 'canvas_groups'
  | 'token_name'
  | 'text_token_enabled'
  | 'text_token_name'
  | 'text_models'
> & { secret?: string }

const editOptions = {
  skipErrorHandler: true,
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
    skipErrorHandler: true,
    disableDuplicate: true,
    signal,
  })
  const data = responseData(response.data)
  const invalid = invalidConfigSchema.safeParse(data)
  if (invalid.success) return invalid.data
  return configSchema.parse(data)
}

export async function updateCanvasIntegration(
  values:
    | CanvasIntegrationUpdate
    | { edit_revision: string; retry_revocation: string }
) {
  const response = await api.put(
    '/api/option/canvas-link/edit',
    values,
    editOptions
  )
  return configSchema.parse(responseData(response.data))
}

export async function rotateCanvasSecret(
  revision: string,
  keepPrevious: boolean
) {
  const response = await api.post(
    '/api/option/canvas-link/edit/rotate-secret',
    { edit_revision: revision, keep_previous: keepPrevious },
    editOptions
  )
  return z
    .object({ secret: z.string().min(1), config: configSchema })
    .parse(responseData(response.data))
}

export async function deactivatePreviousCanvasSecret(revision: string) {
  const response = await api.put(
    '/api/option/canvas-link/edit',
    { edit_revision: revision, remove_previous_secret: true },
    editOptions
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
