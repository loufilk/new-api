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
import {
  Code,
  Globe,
  HeartPulse,
  NotebookPen,
  RefreshCw,
  Settings,
} from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { CHANNEL_TYPE_TASK_PLUGIN } from '../../constants'
import type { ChannelAdvancedBlock as BlockName } from '../../lib/channel-configuration'
import { ChannelPassthroughSettings } from '../channel-passthrough-settings'
import { ChannelQuickOptions } from '../channel-quick-options'
import { ChannelConfigurationCard } from './channel-configuration-card'
import { useChannelEditorContext } from './channel-editor-context'
import { ChannelAdvancedBlock } from './channel-form-block'
import { ChannelModelDetectionFields } from './sections/channel-model-detection-fields'
import { ChannelNetworkFields } from './sections/channel-network-fields'
import { ChannelNotesFields } from './sections/channel-notes-fields'
import { ChannelOverrideFields } from './sections/channel-override-fields'
import { ChannelRequestProcessingFields } from './sections/channel-request-processing-fields'
import { ChannelTestingFields } from './sections/channel-testing-fields'

type AdvancedCard = {
  title: string
  icon: ReactNode
  fields: ReactNode
  /** The whole card needs the sensitive-write permission. */
  sensitive?: boolean
}

export function ChannelAdvancedSettings() {
  const { t } = useTranslation()
  const {
    view,
    values,
    advancedStatus,
    plugin,
    discovery,
    redirects,
    sensitiveLocked,
    isSubmitting,
  } = useChannelEditorContext()

  const cards: Record<
    Exclude<BlockName, 'passthrough' | 'claudeRequests'>,
    AdvancedCard
  > = {
    overrideRules: {
      title: t('Override Rules'),
      icon: <Code className='size-4' />,
      fields: <ChannelOverrideFields />,
    },
    testing: {
      title: t('Test and auto-disable'),
      icon: <HeartPulse className='size-4' />,
      fields: <ChannelTestingFields />,
    },
    requestProcessing: {
      title: t('Request processing'),
      icon: <Settings className='size-4' />,
      fields: <ChannelRequestProcessingFields />,
      sensitive: true,
    },
    network: {
      title: t('Upstream connection'),
      icon: <Globe className='size-4' />,
      fields: <ChannelNetworkFields />,
      sensitive: true,
    },
    upstreamModelDetection: {
      title: t('Upstream model checks'),
      icon: <RefreshCw className='size-4' />,
      fields: <ChannelModelDetectionFields />,
      sensitive: true,
    },
    internalNotes: {
      title: t('Internal Notes'),
      icon: <NotebookPen className='size-4' />,
      fields: <ChannelNotesFields />,
    },
  }
  const titles: Record<BlockName, string> = {
    passthrough: t('Pass-through'),
    claudeRequests: t('Claude-format requests'),
    overrideRules: cards.overrideRules.title,
    requestProcessing: cards.requestProcessing.title,
    network: cards.network.title,
    upstreamModelDetection: cards.upstreamModelDetection.title,
    testing: cards.testing.title,
    internalNotes: cards.internalNotes.title,
  }
  const blocks = Object.keys(titles) as BlockName[]
  const renderCard = (name: keyof typeof cards) => {
    const card = cards[name]
    return (
      <ChannelConfigurationCard
        title={card.title}
        icon={card.icon}
        status={advancedStatus[name]}
        disabled={card.sensitive === true && sensitiveLocked}
      >
        {card.fields}
      </ChannelConfigurationCard>
    )
  }

  return (
    <ChannelAdvancedBlock
      open={view.advancedOpen}
      onOpenChange={view.setAdvancedOpen}
      configured={blocks
        .filter((block) => advancedStatus[block] !== 'idle')
        .map((block) => titles[block])}
      hasError={blocks.some((block) => advancedStatus[block] === 'error')}
    >
      <div className='grid min-w-0 items-start gap-5 lg:grid-cols-2'>
        <div className='flex min-w-0 flex-col gap-5'>
          {/* Wide screens show these switches in the header instead. */}
          {!redirects.viewportWide && (
            <ChannelQuickOptions
              channelType={values.type}
              modelFetchable={discovery.fetchable}
              responsesWebsocket={plugin.responsesWebsocket}
              plugin={plugin.bound}
              sensitiveLocked={sensitiveLocked}
              disabled={isSubmitting}
              className='rounded-lg border'
            />
          )}
          <ChannelPassthroughSettings
            channelType={values.type}
            relaysRequests={
              values.type !== CHANNEL_TYPE_TASK_PLUGIN ||
              plugin.bound?.provider === true
            }
            statuses={advancedStatus}
            disabled={sensitiveLocked || isSubmitting}
          />
          {renderCard('overrideRules')}
        </div>
        <div className='flex min-w-0 flex-col gap-5'>
          {renderCard('requestProcessing')}
          {renderCard('network')}
          {discovery.fetchable && renderCard('upstreamModelDetection')}
          {renderCard('testing')}
          {renderCard('internalNotes')}
        </div>
      </div>
    </ChannelAdvancedBlock>
  )
}
