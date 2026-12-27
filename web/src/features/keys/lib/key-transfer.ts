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
import { requireServerSuccess } from '@/lib/server-error-message'

import type { ApiKey } from '../types'

const transfer = z.object({
  transfer_id: z.number().int().positive(),
  version: z.number().int().nonnegative(),
  group: z.string().min(1),
  successor: z.string().min(1).optional(),
  original_ratio: z.number().nonnegative(),
  target_ratio: z.number().nonnegative().nullable(),
  available: z.boolean(),
})
export type TransferQuote = z.infer<typeof transfer>
export type TransferDecision = 'confirm' | 'decline'

export async function getTransferQuote(
  entry: ApiKey,
  signal: AbortSignal,
  epoch: number
) {
  const result = await api.get(`/api/token/${entry.id}/transfer`, {
    signal,
    authSessionEpoch: epoch,
    disableDuplicate: true,
    skipErrorHandler: true,
    skipBusinessError: true,
  })
  const quote = transfer.parse(requireServerSuccess(result.data).data)
  if (
    quote.transfer_id !== entry.pending_transfer_id ||
    quote.group !== entry.group ||
    quote.version !== entry.settings_version ||
    (quote.available && (!quote.successor || quote.target_ratio == null))
  ) {
    throw new Error('Stale transfer quote')
  }
  return quote
}

export async function decideTransfer(
  id: number,
  quote: TransferQuote,
  decision: TransferDecision,
  epoch: number
) {
  if (
    decision === 'confirm' &&
    (!quote.available || quote.target_ratio == null || !quote.successor)
  ) {
    throw new Error('No transfer target')
  }
  const result = await api.post(
    `/api/token/${id}/transfer`,
    {
      decision,
      transfer_id: quote.transfer_id,
      expected_version: quote.version,
      ...(decision === 'confirm'
        ? { successor: quote.successor, expected_ratio: quote.target_ratio }
        : {}),
    },
    { authSessionEpoch: epoch, skipErrorHandler: true, skipBusinessError: true }
  )
  requireServerSuccess(result.data)
}
