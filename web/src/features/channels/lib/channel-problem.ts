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
import type { Channel } from '../types'

export type ChannelProblem = 'no_credit' | 'bad_key'

export const CHANNEL_PROBLEM_LABEL: Record<ChannelProblem, string> = {
  no_credit: 'Upstream out of credit',
  bad_key: 'Upstream key rejected',
}

const NO_CREDIT =
  /insufficient|quota|balance|credit|billing|arrears|payment required|\b402\b|余额|额度|欠费/i
const BAD_KEY =
  /unauthori[sz]ed|authentication|invalid.{0,20}(key|token)|(key|token).{0,20}(invalid|expired|revoked)|\b401\b|密钥|令牌/i

export function channelDisabledReason(channel: Channel): string {
  try {
    const info: unknown = JSON.parse(channel.other_info || '{}')
    if (info && typeof info === 'object' && 'status_reason' in info) {
      return String(info.status_reason ?? '')
    }
  } catch {
    return ''
  }
  return ''
}

/**
 * An explicit shutdown reason takes precedence over historical incidents.
 */
export function channelProblem(channel: Channel): ChannelProblem | null {
  if (channel.status === 3) {
    const reason = channelDisabledReason(channel)
    if (NO_CREDIT.test(reason)) return 'no_credit'
    if (BAD_KEY.test(reason)) return 'bad_key'
  }
  if (
    channel.upstream_balance_exhausted ||
    (channel.balance_updated_time > 0 && channel.balance <= 0)
  ) {
    return 'no_credit'
  }
  return null
}

export type FailureSnapshot = {
  metrics_available: boolean
  channels: {
    channel_id: number
    last_failure_at: number | null
    upstream_balance_exhausted: boolean
  }[]
}

/** A recent incident is a hint, never a live balance or a reason to disable a channel. */
export function withChannelFailures(
  rows: Channel[],
  snapshot?: FailureSnapshot
): Channel[] {
  if (!snapshot?.metrics_available || !snapshot.channels?.length) return rows
  const incidents = new Map(
    snapshot.channels
      .filter((entry) => entry.upstream_balance_exhausted === true)
      .map((entry) => [entry.channel_id, entry.last_failure_at])
  )
  return rows.map((row) => {
    const when = incidents.get(row.id)
    if (!when || (row.balance > 0 && row.balance_updated_time > when)) {
      return row
    }
    return { ...row, upstream_balance_exhausted: true }
  })
}
