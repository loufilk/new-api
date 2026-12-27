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
import { zodResolver } from '@hookform/resolvers/zod'
import { useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useHiddenClickUnlock } from '@/hooks/use-hidden-click-unlock'

import type { TaskPluginOption } from '../api'
import { useChannels } from '../components/channels-provider'
import { CHANNEL_TYPE_TASK_PLUGIN } from '../constants'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelFormSchema,
  channelsQueryKeys,
  parseModelsString,
  type ChannelFormValues,
} from '../lib'
import {
  getChannelAdvancedStatus,
  type ChannelProviderTarget,
} from '../lib/channel-configuration'
import type { Channel } from '../types'
import { useChannelDiscovery } from './use-channel-discovery'
import { useChannelEditorQueries } from './use-channel-editor-queries'
import { useChannelEditorView } from './use-channel-editor-view'
import { useChannelKeyDisclosure } from './use-channel-key-disclosure'
import { useChannelModelList } from './use-channel-model-list'
import { useChannelPermissions } from './use-channel-permissions'
import { useChannelPlugin } from './use-channel-plugin'
import { useChannelSubmit } from './use-channel-submit'
import { useClipboardConnection } from './use-clipboard-connection'
import {
  useChannelProviderDefaults,
  useLoadChannelForm,
} from './use-load-channel-form'
import { useModelRedirects } from './use-model-redirects'
import { useSelectChannelProvider } from './use-select-channel-provider'

export type ChannelMutateDrawerProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: Channel | null
}

type PluginLoginRequest = {
  channelId: number
  keyIndex: number | null
  add?: boolean
  plugin: TaskPluginOption
}

/** State and actions of the channel form, shared with its sections. */
export function useChannelEditor(props: ChannelMutateDrawerProps) {
  const { open, onOpenChange, currentRow } = props
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { setOpen } = useChannels()
  const permissions = useChannelPermissions()
  const { canEditSensitive, canBindTaskPlugin } = permissions

  const isEditing = Boolean(currentRow)
  const channelId = currentRow?.id ?? null
  const sensitiveLocked = isEditing && !canEditSensitive
  const view = useChannelEditorView({ open, isEditing, channelId })
  const { choosingProvider, setChoosingProvider, chooseProvider, showErrors } =
    view

  const queries = useChannelEditorQueries({
    open,
    channelId,
    formVisible: !choosingProvider,
    canBindTaskPlugin,
  })
  const channel = isEditing ? queries.channelQuery.data?.data : undefined
  const isMultiKeyChannel = channel?.channel_info?.is_multi_key === true
  const pluginOptions = queries.pluginOptionsQuery.data

  const form = useForm<ChannelFormValues>({
    resolver: zodResolver(channelFormSchema),
    defaultValues: CHANNEL_FORM_DEFAULT_VALUES,
  })
  // Watch values once for conditional fields and configuration indicators.
  const values = useWatch({ control: form.control }) as ChannelFormValues
  const { errors, dirtyFields } = form.formState
  const type = values.type
  const plugin = useChannelPlugin(
    values,
    canBindTaskPlugin ? pluginOptions : undefined
  )
  const advancedStatus = getChannelAdvancedStatus(values, errors, plugin.bound)

  const pluginKey = values.task_plugin_key || ''
  const hasProvider = isEditing ? Boolean(channel) : view.providerChosen
  const provider = useMemo<ChannelProviderTarget | null>(() => {
    if (!hasProvider) return null
    return type === CHANNEL_TYPE_TASK_PLUGIN
      ? { kind: 'plugin', key: pluginKey }
      : { kind: 'builtin', type }
  }, [hasProvider, type, pluginKey])
  const selectProvider = useSelectChannelProvider({
    form,
    isEditing,
    canEditSensitive,
    canBindTaskPlugin,
    plugins: pluginOptions,
    current: provider,
    onSelected: chooseProvider,
  })

  const redirects = useModelRedirects(form, view)
  useLoadChannelForm({
    form,
    open,
    isEditing,
    channelId,
    channel,
    onLoad: redirects.resetSync,
  })

  const supportsMultipleKeys =
    type !== 57 && !(type === 41 && values.vertex_key_type === 'api_key')
  useChannelProviderDefaults({
    form,
    isEditing,
    type,
    baseUrl: values.base_url,
    addMode: values.multi_key_mode,
    supportsMultipleKeys,
  })
  const volcEngineUnlock = useHiddenClickUnlock({
    requiredClicks: 10,
    disabled: type !== 45 || sensitiveLocked,
    onUnlock: () => {
      toast.info(t('Doubao custom API address editing unlocked'))
    },
  })
  const lockVolcEngineAddress = volcEngineUnlock.reset
  useEffect(() => {
    if (!open) lockVolcEngineAddress()
  }, [open, lockVolcEngineAddress])

  const models = useChannelModelList({
    form,
    values,
    allModels: queries.allModels,
    extensions: plugin.extensions,
    plugins: pluginOptions,
  })
  // The models saved with the channel, to tell added ones apart.
  const savedModelsValue = form.formState.defaultValues?.models
  const savedModels = useMemo(
    () => parseModelsString(savedModelsValue ?? ''),
    [savedModelsValue]
  )
  const discovery = useChannelDiscovery({
    form,
    values,
    open,
    isEditing,
    channelId,
    channel,
    plugin: plugin.bound,
    canEditSensitive,
    canOperateChannel: permissions.canOperateChannel,
    onMissingKey: useCallback(() => showErrors('key'), [showErrors]),
  })
  const setBatchSource = redirects.setBatchSource
  const batchSource = discovery.models.length > 0 ? 'upstream' : 'channel'
  const connection = useClipboardConnection(
    form,
    open && !isEditing && !choosingProvider
  )
  const keyDisclosure = useChannelKeyDisclosure(open, channelId)

  // Outlives the drawer: "Save and log in" closes it, then logs in.
  const [loginRequest, setLoginRequest] = useState<PluginLoginRequest | null>(
    null
  )
  // Login acts on the saved channel, so a plugin picked in this edit waits
  // for the save.
  const loginChannelId =
    isEditing && !dirtyFields.type && !dirtyFields.task_plugin_key
      ? channelId
      : null
  const [paramOverrideEditorOpen, setParamOverrideEditorOpen] = useState(false)
  const [routesEditorOpen, setRoutesEditorOpen] = useState(false)

  const submission = useChannelSubmit({
    form,
    currentRow,
    channel,
    isEditing,
    isMultiKeyChannel,
    ready: isEditing ? Boolean(channel) : hasProvider && canEditSensitive,
    sensitiveLocked,
    loginPlugin: plugin.hasLogin ? plugin.bound : undefined,
    pluginConfigSchema: plugin.configSchema,
    showErrors,
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
      if (channelId) {
        void queryClient.invalidateQueries({
          queryKey: channelsQueryKeys.detail(channelId),
        })
      }
      onOpenChange(false)
      setOpen(null)
    },
    onLoginNeeded: useCallback((id: number, loginPlugin: TaskPluginOption) => {
      setLoginRequest({ channelId: id, keyIndex: null, plugin: loginPlugin })
    }, []),
  })
  const { isSubmitting } = submission

  const changeOpen = (
    nextOpen: boolean,
    details: { reason: string; cancel: () => void }
  ) => {
    if (!nextOpen && isSubmitting) return
    if (
      !nextOpen &&
      choosingProvider &&
      provider &&
      details.reason === 'escape-key'
    ) {
      details.cancel()
      setChoosingProvider(false)
      return
    }
    onOpenChange(nextOpen)
    if (!nextOpen) form.reset(CHANNEL_FORM_DEFAULT_VALUES)
  }

  return {
    open,
    changeOpen,
    formRef: view.formRef,
    providerControlRef: view.providerControlRef,
    isEditing,
    channelId,
    channel,
    isMultiKeyChannel,
    sensitiveLocked,
    ...permissions,
    view,
    queries,
    form,
    values,
    advancedStatus,
    plugin,
    provider,
    selectProvider,
    supportsMultipleKeys,
    isBatchMode:
      values.multi_key_mode === 'batch' ||
      values.multi_key_mode === 'multi_to_single',
    volcEngineUnlock,
    models,
    savedModels,
    discovery,
    redirects,
    openBatchMapping: () => setBatchSource(batchSource),
    connection,
    keyDisclosure,
    loginRequest,
    setLoginRequest,
    loginChannelId,
    paramOverrideEditorOpen,
    setParamOverrideEditorOpen,
    routesEditorOpen,
    setRoutesEditorOpen,
    submission,
    isSubmitting,
  }
}

export type ChannelEditor = ReturnType<typeof useChannelEditor>
