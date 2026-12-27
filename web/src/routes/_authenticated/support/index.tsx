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
import { createFileRoute, useLocation } from '@tanstack/react-router'
import { useState, useEffect } from 'react'

import { SupportCenter } from '@/features/support'
import { supportTicketSearch } from '@/features/support/email/schema'
import {
  clearTicketDraft,
  readTicketDraft,
} from '@/features/support/lib/ticket-draft'
import { useAuthSessionEpoch } from '@/hooks/use-auth-session-epoch'

export const Route = createFileRoute('/_authenticated/support/')({
  validateSearch: supportTicketSearch,
  component: SupportRoute,
})

function SupportRoute() {
  const epoch = useAuthSessionEpoch()
  const id = useLocation({
    select: ({ state }) =>
      typeof state.supportTicketDraft === 'string'
        ? state.supportTicketDraft
        : undefined,
  })
  return <SupportView key={`${epoch}:${id ?? ''}`} id={id} />
}

function SupportView({ id }: { id?: string }) {
  const search = supportTicketSearch(Route.useSearch())
  const navigate = Route.useNavigate()
  const [draft] = useState(() => readTicketDraft(id))
  useEffect(() => {
    clearTicketDraft(id)
  }, [id])
  return (
    <SupportCenter
      ticketId={search.ticket}
      draft={draft}
      onDraftClosed={() => {
        // Otherwise reloading the page would open the form again.
        void navigate({
          search: true,
          replace: true,
          state: { supportTicketDraft: undefined },
        })
      }}
      onTicketSelect={(ticket) => {
        void navigate({ search: { ticket } })
      }}
    />
  )
}
