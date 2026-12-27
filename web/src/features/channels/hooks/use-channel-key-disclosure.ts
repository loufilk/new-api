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
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useSecureVerification } from '@/features/auth/secure-verification'
import { useAuthSessionEpoch } from '@/hooks/use-auth-session-epoch'
import { getAuthSessionEpoch } from '@/lib/auth-session'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { createServerError } from '@/lib/server-error-message'

import { getChannelKey } from '../api'

export function useChannelKeyDisclosure(
  open: boolean,
  channelId: number | null
) {
  const { t } = useTranslation()
  const verification = useSecureVerification()
  const cancelVerification = verification.cancel
  const requestVerification = verification.requestVerification
  const [disclosedKey, setDisclosedKey] = useState<{
    channelId: number
    key: string
  } | null>(null)
  const [isChannelKeyLoading, setIsChannelKeyLoading] = useState(false)
  const operation = useRef<AbortController | null>(null)

  const epoch = useAuthSessionEpoch()
  const target = open ? channelId : null
  const [lastTarget, setLastTarget] = useState({ target, epoch })
  if (target !== lastTarget.target || epoch !== lastTarget.epoch) {
    setLastTarget({ target, epoch })
    setDisclosedKey(null)
    setIsChannelKeyLoading(false)
  }
  useEffect(
    () => () => {
      operation.current?.abort()
      operation.current = null
      cancelVerification()
    },
    [target, epoch, cancelVerification]
  )

  const handleRevealKey = useCallback(async () => {
    if (
      !channelId ||
      !open ||
      operation.current ||
      epoch !== getAuthSessionEpoch()
    ) {
      return
    }
    const current = new AbortController()
    operation.current = current
    try {
      const proof = await requestVerification({
        scope: 'channel.key.read',
        context: { channel_id: channelId },
        title: t('Verify to view channel key'),
        description: t(
          'Use Passkey or 2FA to confirm your identity before revealing this channel key.'
        ),
      })
      if (
        !proof ||
        operation.current !== current ||
        epoch !== getAuthSessionEpoch()
      ) {
        return
      }
      setIsChannelKeyLoading(true)
      const res = await getChannelKey(
        channelId,
        proof.proof_token,
        current.signal
      )
      if (operation.current !== current || epoch !== getAuthSessionEpoch()) {
        return
      }
      if (!res.success) {
        throw createServerError(res, t('Failed to fetch channel key'))
      }
      setDisclosedKey({ channelId, key: res.data?.key ?? '' })
      toast.success(t('Channel key unlocked'))
    } catch (error) {
      if (operation.current === current && !current.signal.aborted) {
        handleServerError(AuthOperationError.from(error))
      }
    } finally {
      if (operation.current === current) {
        operation.current = null
        setIsChannelKeyLoading(false)
      }
    }
  }, [channelId, open, epoch, requestVerification, t])

  const channelKey =
    open && disclosedKey?.channelId === channelId ? disclosedKey.key : null
  return { channelKey, isChannelKeyLoading, handleRevealKey, verification }
}
