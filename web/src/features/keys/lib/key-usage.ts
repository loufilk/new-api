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

import { apiUrl } from '@/lib/api-url'

const keyUsage = z.object({
  data: z.object({
    name: z.string(),
    daily_quota: z.number().nonnegative().optional(),
    daily_used_quota: z.number().nonnegative().optional(),
    daily_reset_at: z.number().nonnegative().optional(),
    total_granted: z.number(),
    total_used: z.number(),
    total_available: z.number(),
    unlimited_quota: z.boolean(),
    model_limits: z.record(z.string(), z.boolean()).nullish(),
    model_limits_enabled: z.boolean(),
    expires_at: z.number(),
    user_quota: z
      .object({ total_available: z.number(), total_used: z.number() })
      .optional(),
  }),
})

export type KeyUsage = z.infer<typeof keyUsage>['data']

export type KeyUsageFailure = 'rejected' | 'too_many' | 'unavailable'

export class KeyUsageError extends Error {
  readonly reason: KeyUsageFailure

  constructor(reason: KeyUsageFailure) {
    super(reason)
    this.name = 'KeyUsageError'
    this.reason = reason
  }
}

/** Accept a key as people paste it: with spaces, quotes or a Bearer prefix. */
export function normalizeKey(input: string): string {
  return input
    .trim()
    .replace(/^bearer\s+/i, '')
    .replaceAll(/["'\s]/g, '')
}

/**
 * The key travels in the Authorization header only. The console session is
 * left out so the answer never depends on who is signed in.
 */
export async function fetchKeyUsage(key: string): Promise<KeyUsage> {
  const response = await fetch(apiUrl('/api/usage/token/'), {
    credentials: 'omit',
    cache: 'no-store',
    referrerPolicy: 'no-referrer',
    headers: { Authorization: `Bearer ${key}` },
  })
  if (response.status === 401 || response.status === 403) {
    throw new KeyUsageError('rejected')
  }
  if (response.status === 429) throw new KeyUsageError('too_many')
  if (!response.ok) throw new KeyUsageError('unavailable')
  const parsed = keyUsage.safeParse(await response.json().catch(() => null))
  if (!parsed.success) throw new KeyUsageError('unavailable')
  return parsed.data.data
}
