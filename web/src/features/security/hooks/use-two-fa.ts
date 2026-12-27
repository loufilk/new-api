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
import { useCallback } from 'react'

import type { TwoFAStatus } from '@/features/profile/types'
import { useAuthSessionEpoch } from '@/hooks/use-auth-session-epoch'
import { AuthOperationError } from '@/lib/secure-verification'

import { get2FAStatus } from '../api'

// ============================================================================
// Two-FA Hook
// ============================================================================

const DEFAULT_STATUS: TwoFAStatus = {
  enabled: false,
  locked: false,
  backup_codes_remaining: 0,
}

export function useTwoFA(enabled = true) {
  const epoch = useAuthSessionEpoch()
  const { data, isPending, isFetching, error, refetch } = useQuery({
    queryKey: ['two-fa-status', epoch],
    queryFn: () => get2FAStatus(),
    enabled,
    retry: false,
    gcTime: 0,
    refetchOnWindowFocus: false,
    meta: { errorToast: false },
  })
  const fetchStatus = useCallback(async () => {
    if (enabled) await refetch()
  }, [enabled, refetch])

  return {
    status: data ?? DEFAULT_STATUS,
    loading: isPending || isFetching,
    error: error ? AuthOperationError.from(error).message : undefined,
    refetch: fetchStatus,
  }
}
