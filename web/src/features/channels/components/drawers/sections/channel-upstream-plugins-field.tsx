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

import { MultiSelect } from '@/components/multi-select'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { PluginIcon } from '@/features/task-plugins/components/plugin-icon'

import { supportsNewAPIUpstream } from '../../../lib/channel-plugin-extensions'
import { useChannelEditorContext } from '../channel-editor-context'

/** Task plugins a New API channel reaches on the upstream gateway. */
export function ChannelUpstreamPluginsField() {
  const { t } = useTranslation()
  const { form, models, queries, canEditSensitive } = useChannelEditorContext()
  const plugins = queries.pluginOptionsQuery.data
  const options = useMemo(
    () =>
      (plugins ?? []).filter(supportsNewAPIUpstream).map((plugin) => ({
        value: plugin.key,
        label: plugin.name,
        hint: plugin.key,
        icon: <PluginIcon plugin={plugin} size={16} />,
      })),
    [plugins]
  )

  return (
    <FormField
      control={form.control}
      name='task_extend_plugin_keys'
      render={({ field }) => (
        <FormItem>
          <FormLabel>{t('Upstream task plugins')}</FormLabel>
          <FormControl>
            <MultiSelect
              options={options}
              selected={field.value ?? []}
              onChange={models.changeUpstreamPlugins}
              placeholder={t(
                'Select the task plugins installed on the upstream gateway'
              )}
              maxVisibleChips={8}
              disabled={!canEditSensitive}
            />
          </FormControl>
          <FormDescription>
            {t(
              'This channel serves the models of every selected plugin. The upstream New API gateway must have the same plugins installed.'
            )}
          </FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
