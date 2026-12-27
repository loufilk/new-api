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
import { useEffect, useRef } from 'react'
import type { UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  CHANNEL_FORM_DEFAULT_VALUES,
  transformChannelToFormDefaults,
  type ChannelFormValues,
} from '../lib'
import type { Channel } from '../types'

type LoadChannelFormParams = {
  form: UseFormReturn<ChannelFormValues>
  open: boolean
  isEditing: boolean
  channelId: number | null
  channel: Channel | undefined
  /** Called with the mapping and models the form now starts from. */
  onLoad: (mapping?: string, models?: string) => void
}

/** Fills the form when the editor opens and empties it when it closes. */
export function useLoadChannelForm(props: LoadChannelFormParams) {
  const { form, open, isEditing, channelId, channel, onLoad } = props
  const loaded = useRef<{ channelId: number; snapshot: string } | null>(null)

  useEffect(() => {
    if (!open) {
      form.reset(CHANNEL_FORM_DEFAULT_VALUES)
      loaded.current = null
      onLoad()
      return
    }
    if (!isEditing) {
      form.reset(CHANNEL_FORM_DEFAULT_VALUES)
      onLoad()
      return
    }
    if (!channel) return
    // Model selectors also change values without setting RHF's dirty flag.
    // Refresh untouched forms, while retaining every kind of unsaved input.
    if (
      loaded.current?.channelId === channelId &&
      loaded.current?.snapshot !== JSON.stringify(form.getValues())
    ) {
      return
    }
    const defaults = transformChannelToFormDefaults(channel)
    form.reset(defaults)
    onLoad(defaults.model_mapping, defaults.models)
    loaded.current = {
      channelId: channel.id,
      snapshot: JSON.stringify(form.getValues()),
    }
  }, [isEditing, channelId, channel, form, open, onLoad])
}

type ChannelProviderDefaultsParams = {
  form: UseFormReturn<ChannelFormValues>
  isEditing: boolean
  type: number
  baseUrl: string | undefined
  addMode: string | undefined
  supportsMultipleKeys: boolean
}

/** Settings that follow the provider, and a hint for a common address typo. */
export function useChannelProviderDefaults(
  props: ChannelProviderDefaultsParams
) {
  const { t } = useTranslation()
  const { form, isEditing, type, baseUrl, addMode, supportsMultipleKeys } =
    props

  useEffect(() => {
    if (isEditing) return
    if (type === 45 && !form.getValues('base_url')) {
      form.setValue('base_url', 'https://ark.cn-beijing.volces.com')
    }
    if (type === 18 && !form.getValues('other')) {
      form.setValue('other', 'v2.1')
    }
  }, [type, isEditing, form])

  useEffect(() => {
    if (isEditing || supportsMultipleKeys) return
    if (addMode && addMode !== 'single') {
      form.setValue('multi_key_mode', 'single', {
        shouldDirty: true,
        shouldValidate: true,
      })
    }
  }, [form, isEditing, addMode, supportsMultipleKeys])

  useEffect(() => {
    if (!baseUrl?.endsWith('/v1')) return
    const timer = setTimeout(() => {
      toast.warning(
        t(
          'Warning: Base URL should not end with /v1. New API will handle it automatically. This may cause request failures.'
        ),
        { duration: 5000 }
      )
    }, 500)
    return () => clearTimeout(timer)
  }, [baseUrl, type, t])
}
