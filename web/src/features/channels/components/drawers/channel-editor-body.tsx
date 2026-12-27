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

import { CHANNEL_TYPE_NEW_API } from '../../constants'
import { ChannelAdvancedSettings } from './channel-advanced-settings'
import { useChannelEditorContext } from './channel-editor-context'
import { ChannelFormBlock } from './channel-form-block'
import { ChannelConnectionFields } from './sections/channel-connection-fields'
import { ChannelGroupsField } from './sections/channel-groups-field'
import { ChannelIdentityFields } from './sections/channel-identity-fields'
import { ChannelModelActions } from './sections/channel-model-actions'
import { ChannelModelDiscovery } from './sections/channel-model-discovery'
import { ChannelModelMapping } from './sections/channel-model-mapping'
import { ChannelModelsField } from './sections/channel-models-field'
import { ChannelPriorityFields } from './sections/channel-priority-fields'
import { ChannelUpstreamPluginsField } from './sections/channel-upstream-plugins-field'

/** The form itself: basics and models side by side, the rest folded away. */
export function ChannelEditorBody() {
  const { t } = useTranslation()
  const { values, discovery, queries, canBindTaskPlugin } =
    useChannelEditorContext()

  return (
    <>
      <div className='grid min-w-0 shrink-0 items-start gap-6 lg:grid-cols-2'>
        <ChannelFormBlock title={t('Basics')}>
          <ChannelIdentityFields />
          <ChannelConnectionFields />
          <ChannelPriorityFields />
        </ChannelFormBlock>
        <ChannelFormBlock title={t('Models & Groups')}>
          {values.type === CHANNEL_TYPE_NEW_API &&
            canBindTaskPlugin &&
            queries.pluginOptionsQuery.isSuccess && (
              <ChannelUpstreamPluginsField />
            )}
          <div
            data-channel-block='models'
            tabIndex={-1}
            className='flex min-w-0 flex-col gap-4 outline-none'
          >
            <ChannelModelsField />
            <ChannelModelActions />
            {discovery.fetchable && <ChannelModelDiscovery />}
          </div>
          <div className='border-border/60 border-t pt-5'>
            <ChannelGroupsField />
          </div>
          <div
            data-channel-block='mapping'
            tabIndex={-1}
            className='border-border/60 border-t pt-5 outline-none'
          >
            <ChannelModelMapping />
          </div>
        </ChannelFormBlock>
      </div>
      <ChannelAdvancedSettings />
    </>
  )
}
