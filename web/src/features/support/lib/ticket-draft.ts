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
import { getAuthSessionEpoch } from '@/lib/auth-session'
import { useAuthStore } from '@/stores/auth-store'

import type { SupportTicketCategory } from '../types'

/** A new ticket with its first text, for a page that sends people to support. */
export type SupportTicketDraft = {
  category: SupportTicketCategory
  subject: string
  message: string
}

declare module '@tanstack/history' {
  interface HistoryState {
    supportTicketDraft?: string
  }
}

// History can outlive a session and survive reloads. Only an opaque reference
// travels with the navigation. A new handoff replaces the previous one.
let pending:
  | { id: string; epoch: number; draft: SupportTicketDraft }
  | undefined

export function prepareTicketDraft(
  id: string,
  owner: number,
  draft: SupportTicketDraft
) {
  if (useAuthStore.getState().auth.user?.id !== owner) return
  pending = { id, epoch: getAuthSessionEpoch(), draft }
}

export function readTicketDraft(id: string | undefined) {
  if (!id || id !== pending?.id || pending.epoch !== getAuthSessionEpoch()) {
    return undefined
  }
  return pending.draft
}

export function clearTicketDraft(id: string | undefined) {
  if (id && pending?.id === id) pending = undefined
}
