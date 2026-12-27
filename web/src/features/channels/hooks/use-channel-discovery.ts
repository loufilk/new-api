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
import { useCallback, useMemo } from 'react'
import type { UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import type { TaskPluginOption } from '../api'
import { CHANNEL_TYPE_TASK_PLUGIN, ERROR_MESSAGES } from '../constants'
import { CHANNEL_TYPE_ADVANCED_CUSTOM, type ChannelFormValues } from '../lib'
import { isBuiltinChannelModelFetchable } from '../lib/model-discovery-capability'
import type { Channel } from '../types'
import {
  useChannelModelDiscovery,
  type ChannelModelDiscoveryRequest,
} from './use-channel-model-discovery'

/** Stable empty list so memoized consumers do not re-run on every render. */
const NO_UPSTREAM_MODELS: string[] = []

type ChannelDiscoveryParams = {
  form: UseFormReturn<ChannelFormValues>
  values: ChannelFormValues
  open: boolean
  isEditing: boolean
  channelId: number | null
  channel: Channel | undefined
  plugin: TaskPluginOption | undefined
  canEditSensitive: boolean
  canOperateChannel: boolean
  onMissingKey: () => void
}

/** Whether, and with which settings, the upstream's model list can be read. */
export function useChannelDiscovery(props: ChannelDiscoveryParams) {
  const { t } = useTranslation()
  const { form, values, isEditing, channelId, plugin, onMissingKey } = props
  const type = values.type

  // Ordinary edits use the saved channel. Advanced Custom retains its existing
  // preview path, which reuses the saved credential on the server.
  const usesDraft =
    !isEditing ||
    (type === CHANNEL_TYPE_ADVANCED_CUSTOM && props.canEditSensitive)
  const allowed = usesDraft ? props.canEditSensitive : props.canOperateChannel
  // Ordinary edits fetch SAVED settings. An unsaved change from Coding Plan
  // to ordinary VolcEngine must not trigger discovery on the old plan.
  const savedVolcEngineFetchable =
    usesDraft ||
    props.channel?.type !== 45 ||
    isBuiltinChannelModelFetchable(props.channel)
  // A plugin channel lists models when its plugin has relay routes. A plugin
  // that logs in has no credential before the channel is saved.
  const fetchable =
    (isBuiltinChannelModelFetchable({ type, base_url: values.base_url }) &&
      savedVolcEngineFetchable) ||
    (plugin?.provider === true && (isEditing || plugin.login !== true))

  const draftKey = isEditing ? undefined : values.key
  const draftChannelId = isEditing ? (channelId ?? undefined) : undefined
  const pluginKey =
    type === CHANNEL_TYPE_TASK_PLUGIN ? values.task_plugin_key : undefined
  const baseUrl = values.base_url || ''
  const advancedCustom = values.advanced_custom
  const headerOverride = values.header_override
  const proxy = values.proxy
  const draftRequest = useMemo<ChannelModelDiscoveryRequest>(
    () => ({
      kind: 'preview',
      data: {
        type,
        key: draftKey,
        channel_id: draftChannelId,
        task_plugin_key: pluginKey,
        base_url: baseUrl,
        advanced_custom: advancedCustom,
        header_override: headerOverride,
        proxy,
      },
    }),
    [
      type,
      draftKey,
      draftChannelId,
      pluginKey,
      baseUrl,
      advancedCustom,
      headerOverride,
      proxy,
    ]
  )
  const savedRequest = useMemo<ChannelModelDiscoveryRequest>(
    () => ({ kind: 'saved', channelId: channelId || 0 }),
    [channelId]
  )
  const discovery = useChannelModelDiscovery({
    enabled:
      props.open &&
      allowed &&
      fetchable &&
      (!isEditing || Boolean(props.channel)),
    request: usesDraft ? draftRequest : savedRequest,
  })

  const fetchModels = discovery.fetch
  const fetch = useCallback(async () => {
    if (!fetchable) {
      toast.error(t('This channel type does not support fetching models'))
      return
    }
    if (!allowed) {
      toast.error(t("You don't have necessary permission"))
      return
    }
    if (
      !isEditing &&
      form.getValues('type') !== CHANNEL_TYPE_ADVANCED_CUSTOM &&
      !form.getValues('key')?.trim()
    ) {
      form.setError('key', {
        type: 'manual',
        message: ERROR_MESSAGES.REQUIRED_KEY,
      })
      onMissingKey()
      return
    }
    await fetchModels()
  }, [isEditing, allowed, fetchable, form, t, fetchModels, onMissingKey])

  return {
    status: discovery.status,
    error: discovery.error,
    models:
      discovery.status === 'success' ? discovery.models : NO_UPSTREAM_MODELS,
    fetchable,
    allowed,
    usesDraft,
    fetch,
  }
}
