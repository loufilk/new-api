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
import { useCallback } from 'react'
import type { UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import type { TaskPluginOption } from '../api'
import { CHANNEL_TYPE_OPTIONS, CHANNEL_TYPE_TASK_PLUGIN } from '../constants'
import { formatModelsArray, type ChannelFormValues } from '../lib'
import {
  supportsEmptyStreamWaiver,
  type ChannelProviderTarget,
} from '../lib/channel-configuration'
import { nextTaskPluginBaseUrl } from '../lib/task-plugin-base-url'

type SelectChannelProviderParams = {
  form: UseFormReturn<ChannelFormValues>
  isEditing: boolean
  canEditSensitive: boolean
  canBindTaskPlugin: boolean
  plugins: TaskPluginOption[] | undefined
  current: ChannelProviderTarget | null
  onSelected: (target: ChannelProviderTarget) => void
}

function isSameProvider(
  a: ChannelProviderTarget,
  b: ChannelProviderTarget | null
): boolean {
  if (a.kind === 'builtin') return b?.kind === 'builtin' && a.type === b.type
  return b?.kind === 'plugin' && a.key === b.key
}

/** Applies a provider to the draft and keeps what the admin already typed. */
export function useSelectChannelProvider(props: SelectChannelProviderParams) {
  const { t } = useTranslation()
  const {
    form,
    isEditing,
    canEditSensitive,
    canBindTaskPlugin,
    plugins,
    current,
    onSelected,
  } = props

  return useCallback(
    (target: ChannelProviderTarget) => {
      if (!canEditSensitive) return
      if (isSameProvider(target, current)) {
        onSelected(target)
        return
      }
      const needsName = !isEditing && !current && !form.getValues('name').trim()
      let canWaive: boolean
      if (target.kind === 'plugin') {
        if (!canBindTaskPlugin) return
        const plugin = plugins?.find((item) => item.key === target.key)
        if (!plugin) return
        canWaive = supportsEmptyStreamWaiver(CHANNEL_TYPE_TASK_PLUGIN, plugin)
        const previousKey = form.getValues('task_plugin_key')
        const previousPlugin = plugins?.find((item) => item.key === previousKey)
        form.setValue('type', CHANNEL_TYPE_TASK_PLUGIN, { shouldDirty: true })
        form.setValue('task_plugin_key', plugin.key, { shouldDirty: true })
        // Settings belong to the plugin that declared them.
        if (previousKey !== plugin.key) {
          form.setValue('plugin_config', {}, { shouldDirty: true })
          form.setValue('plugin_config_draft', null, { shouldDirty: true })
        }
        if (!plugin.responsesWebsocket) {
          form.setValue('responses_websocket_enabled', false, {
            shouldDirty: true,
          })
        }
        if (plugin.login && form.getValues('multi_key_mode') === 'batch') {
          form.setValue('multi_key_mode', 'single', { shouldDirty: true })
        }
        if (needsName) form.setValue('name', plugin.name)
        if (plugin.models.length) {
          form.setValue('models', formatModelsArray(plugin.models), {
            shouldDirty: true,
          })
        }
        const baseUrl = nextTaskPluginBaseUrl(
          form.getValues('base_url'),
          previousPlugin?.baseUrl,
          plugin.baseUrl
        )
        if (baseUrl !== null) {
          form.setValue('base_url', baseUrl, {
            shouldDirty: true,
            shouldValidate: true,
          })
        }
      } else {
        if (
          !Number.isSafeInteger(target.type) ||
          target.type <= 0 ||
          target.type === CHANNEL_TYPE_TASK_PLUGIN
        ) {
          return
        }
        canWaive = supportsEmptyStreamWaiver(
          target.type,
          undefined,
          form.getValues('advanced_custom')
        )
        form.setValue('type', target.type, { shouldDirty: true })
        if (needsName) {
          const label = CHANNEL_TYPE_OPTIONS.find(
            (option) => option.value === target.type
          )?.label
          form.setValue('name', label ? t(label) : `#${target.type}`)
        }
      }
      // Only an explicit switch to an incompatible provider resets the draft.
      // Never clear stored preferences on load or on missing plugin metadata.
      if (!canWaive && form.getValues('no_charge_empty_failure')) {
        form.setValue('no_charge_empty_failure', false, { shouldDirty: true })
        toast.info(
          t(
            'Empty-stream waiver turned off in this draft because the new provider has no confirmed support.'
          )
        )
      }
      onSelected(target)
    },
    [
      form,
      isEditing,
      canEditSensitive,
      canBindTaskPlugin,
      plugins,
      current,
      onSelected,
      t,
    ]
  )
}
