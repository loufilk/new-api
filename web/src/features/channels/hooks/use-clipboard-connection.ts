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
import { useCallback, useEffect, useState } from 'react'
import type { UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  parseChannelConnectionInfo,
  type ChannelConnectionInfo,
} from '@/lib/channel-connection-info'

import type { ChannelFormValues } from '../lib'

/** Offers an address and key copied from another gateway for a new channel. */
export function useClipboardConnection(
  form: UseFormReturn<ChannelFormValues>,
  enabled: boolean
) {
  const { t } = useTranslation()
  const [detected, setDetected] = useState<ChannelConnectionInfo | null>(null)
  const dismiss = useCallback(() => setDetected(null), [])

  const apply = useCallback(
    (connectionInfo: ChannelConnectionInfo) => {
      form.setValue('key', connectionInfo.key, {
        shouldDirty: true,
        shouldValidate: true,
      })
      form.setValue('base_url', connectionInfo.url, {
        shouldDirty: true,
        shouldValidate: true,
      })
      setDetected(null)
      toast.success(t('Connection info filled in'))
    },
    [form, t]
  )

  const paste = useCallback(async () => {
    if (typeof navigator === 'undefined' || !navigator.clipboard?.readText) {
      toast.error(t('Unable to read clipboard'))
      return
    }
    try {
      const parsed = parseChannelConnectionInfo(
        await navigator.clipboard.readText()
      )
      if (parsed) {
        apply(parsed)
        return
      }
      toast.info(t('No connection info found in clipboard'))
    } catch {
      toast.error(t('Unable to read clipboard'))
    }
  }, [apply, t])

  useEffect(() => {
    if (!enabled) return
    if (typeof navigator === 'undefined' || !navigator.clipboard?.readText) {
      return
    }
    let cancelled = false
    void navigator.clipboard
      .readText()
      .then((text) => {
        if (!cancelled) setDetected(parseChannelConnectionInfo(text))
      })
      .catch(() => {
        /* Clipboard detection is best-effort on drawer open. */
      })
    return () => {
      cancelled = true
      setDetected(null)
    }
  }, [enabled])

  return { detected: enabled ? detected : null, dismiss, apply, paste }
}
