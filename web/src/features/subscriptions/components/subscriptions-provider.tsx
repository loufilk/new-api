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
import { useQuery } from '@tanstack/react-query'
import React, { useState } from 'react'

import useDialogState from '@/hooks/use-dialog'
import { getAuthSessionEpoch } from '@/lib/auth-session'
import { ROLE } from '@/lib/roles'
import { useAuthStore, type AuthUser } from '@/stores/auth-store'

import { getSubscriptionCompliance } from '../api'
import type { PlanRecord, SubscriptionsDialogType } from '../types'

type SubscriptionsContextType = {
  open: SubscriptionsDialogType | null
  setOpen: (str: SubscriptionsDialogType | null) => void
  currentRow: PlanRecord | null
  setCurrentRow: React.Dispatch<React.SetStateAction<PlanRecord | null>>
  refreshTrigger: number
  triggerRefresh: () => void
  owner: string
  isCurrentOwner: () => boolean
  complianceConfirmed: boolean
  complianceStatus: 'loading' | 'unavailable' | 'unconfirmed' | 'confirmed'
  retryCompliance: () => void
  canManagePancake: boolean
}

const SubscriptionsContext =
  React.createContext<SubscriptionsContextType | null>(null)

function ownerKey(user: AuthUser | null | undefined) {
  return `${getAuthSessionEpoch()}:${user?.id}:${user?.role}`
}

function currentOwner(owner: string) {
  return owner === ownerKey(useAuthStore.getState().auth.user)
}

export function SubscriptionsProvider({
  children,
}: {
  children: React.ReactNode
}) {
  const { user } = useAuthStore((state) => state.auth)
  const owner = ownerKey(user)
  // Do not transfer a plan draft, confirmation or positive decision across sessions.
  return (
    <SubscriptionsSession key={owner} owner={owner} role={user?.role}>
      {children}
    </SubscriptionsSession>
  )
}

function SubscriptionsSession({
  owner,
  role,
  children,
}: {
  owner: string
  role?: number
  children: React.ReactNode
}) {
  const [open, setOpen] = useDialogState<SubscriptionsDialogType>(null)
  const [currentRow, setCurrentRow] = useState<PlanRecord | null>(null)
  const [refreshTrigger, setRefreshTrigger] = useState(0)
  const isCurrentOwner = React.useCallback(() => currentOwner(owner), [owner])
  const canManagePancake = role === ROLE.SUPER_ADMIN
  const enabled = canManagePancake || role === ROLE.ADMIN
  const status = useQuery({
    queryKey: ['admin-subscription-compliance', owner],
    queryFn: async ({ signal }) => {
      if (!currentOwner(owner)) throw new Error('Session changed')
      const confirmed = await getSubscriptionCompliance(signal)
      if (!currentOwner(owner)) throw new Error('Session changed')
      return confirmed
    },
    enabled,
    gcTime: 0,
    staleTime: 0,
    retry: false,
    refetchOnWindowFocus: true,
    meta: { errorToast: false, redirectOnInternalServerError: false },
  })
  const complianceStatus =
    !enabled || status.isPaused
      ? 'unavailable'
      : status.isPending || status.isFetching
        ? 'loading'
        : status.isError || typeof status.data !== 'boolean'
          ? 'unavailable'
          : status.data
            ? 'confirmed'
            : 'unconfirmed'

  const triggerRefresh = () => setRefreshTrigger((prev) => prev + 1)

  return (
    <SubscriptionsContext
      value={{
        open,
        setOpen,
        currentRow,
        setCurrentRow,
        refreshTrigger,
        triggerRefresh,
        owner,
        isCurrentOwner,
        complianceStatus,
        complianceConfirmed: complianceStatus === 'confirmed',
        retryCompliance: () => {
          if (enabled && isCurrentOwner()) void status.refetch()
        },
        canManagePancake,
      }}
    >
      {children}
    </SubscriptionsContext>
  )
}

// eslint-disable-next-line react-refresh/only-export-components
export const useSubscriptions = () => {
  const ctx = React.useContext(SubscriptionsContext)
  if (!ctx) {
    throw new Error(
      'useSubscriptions has to be used within <SubscriptionsProvider>'
    )
  }
  return ctx
}
