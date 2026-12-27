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
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'

import { CHANNEL_TYPE_WARNINGS } from '../../../constants'
import { CHANNEL_TYPE_ADVANCED_CUSTOM } from '../../../lib'
import { useChannelEditorContext } from '../channel-editor-context'
import { ChannelPluginConfigFields } from '../channel-plugin-config-fields'
import { ChannelAddressField } from './channel-address-field'
import { ChannelCustomRoutesField } from './channel-custom-routes-field'
import { ChannelKeySection } from './channel-key-section'
import { ChannelProviderFields } from './channel-provider-fields'

/** Where requests go and which key they use. */
export function ChannelConnectionFields() {
  const { t } = useTranslation()
  const { values, plugin, models, sensitiveLocked, isSubmitting } =
    useChannelEditorContext()
  const warning = CHANNEL_TYPE_WARNINGS[values.type]

  return (
    <>
      {warning && (
        <Alert>
          <AlertDescription>{t(warning)}</AlertDescription>
        </Alert>
      )}
      <fieldset
        disabled={sensitiveLocked}
        className='min-w-0 space-y-5 disabled:opacity-60'
      >
        <ChannelProviderFields />
        <ChannelAddressField />
        {values.type === CHANNEL_TYPE_ADVANCED_CUSTOM && (
          <ChannelCustomRoutesField />
        )}
        <ChannelKeySection />
        {plugin.configSchema && values.task_plugin_key && (
          <div
            role='group'
            aria-label={t('Plugin settings')}
            className='space-y-3'
          >
            <h4 className='text-sm font-medium'>{t('Plugin settings')}</h4>
            <ChannelPluginConfigFields
              pluginKey={values.task_plugin_key}
              schema={plugin.configSchema}
              models={models.names}
              disabled={sensitiveLocked || isSubmitting}
            />
          </div>
        )}
      </fieldset>
    </>
  )
}
