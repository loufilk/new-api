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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { resolveLocalizedText } from '@/lib/localized-text'

import type { TaskPluginOption } from '../api'
import { CHANNEL_TYPE_OPTIONS, CHANNEL_TYPE_TASK_PLUGIN } from '../constants'
import type { ChannelFormValues } from '../lib'
import { getChannelPluginExtensions } from '../lib/channel-plugin-extensions'

/** What the bound plugin, or a plugin that extends the provider, brings along. */
export function useChannelPlugin(
  values: ChannelFormValues,
  options: TaskPluginOption[] | undefined
) {
  const { t, i18n } = useTranslation()
  const type = values.type
  const extendKeys = values.task_extend_plugin_keys
  const extensions = useMemo(
    () =>
      options ? getChannelPluginExtensions(type, options, extendKeys) : [],
    [type, options, extendKeys]
  )
  const isPluginChannel = type === CHANNEL_TYPE_TASK_PLUGIN
  const bound = isPluginChannel
    ? options?.find((item) => item.key === values.task_plugin_key)
    : undefined
  const typeLabel =
    CHANNEL_TYPE_OPTIONS.find((option) => option.value === type)?.label ||
    `#${type}`
  const hasSettings =
    Object.keys(bound?.channelConfig?.properties ?? {}).length > 0

  return {
    extensions,
    bound,
    providerLabel:
      bound?.name ||
      (isPluginChannel && values.task_plugin_key) ||
      t(typeLabel),
    // Credentials of a plugin with its own login come from that login, so a
    // credential panel replaces the key input.
    hasLogin: bound?.login === true,
    configSchema: hasSettings ? bound?.channelConfig : undefined,
    keyHint: resolveLocalizedText(bound?.keyHint, i18n.language),
    responsesWebsocket: isPluginChannel
      ? bound?.responsesWebsocket === true
      : undefined,
  }
}
