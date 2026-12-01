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
import { getSelf } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { useStudioNotificationStore } from '../stores/notification-store'

let inFlight: Promise<void> | null = null

/**
 * Re-read the shared account balance from the main site.
 *
 * `announceTopUp` is set when the user comes back to the tab: a higher
 * balance then means a top-up arrived while they were on the wallet page.
 */
export function refreshStudioBalance(announceTopUp = false): Promise<void> {
  if (inFlight) return inFlight
  inFlight = (async () => {
    try {
      const before = useAuthStore.getState().auth.user
      if (!before) return
      const response = await getSelf()
      const latest = response?.data
      const current = useAuthStore.getState().auth.user
      if (!response?.success || !latest || current?.id !== before.id) return
      if (typeof latest.quota !== 'number') return
      useAuthStore.getState().auth.setUser({
        ...current,
        quota: latest.quota,
        used_quota: latest.used_quota ?? current.used_quota,
        group: latest.group ?? current.group,
      })
      if (announceTopUp && latest.quota > (before.quota ?? 0)) {
        useStudioNotificationStore
          .getState()
          .push({ kind: 'balance', title: 'Top-up received' })
      }
    } catch {
      // The balance shown stays as it was; the next refresh tries again.
    } finally {
      inFlight = null
    }
  })()
  return inFlight
}
