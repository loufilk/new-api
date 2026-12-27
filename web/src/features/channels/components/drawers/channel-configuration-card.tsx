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
import { Check, CircleAlert } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

import {
  channelConfigurationBlockClassName,
  type ChannelConfigurationStatus,
} from '../../lib/channel-configuration'

/** Marks settings that differ from the defaults, and those with an error. */
export function ChannelConfigurationStatusIndicator(props: {
  status: ChannelConfigurationStatus
}) {
  const { t } = useTranslation()
  if (props.status === 'idle') return null
  const hasError = props.status === 'error'
  const label = hasError ? t('Error') : t('Configured')
  const StatusIcon = hasError ? CircleAlert : Check
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            role='img'
            aria-label={label}
            className={cn(
              'inline-flex shrink-0 items-center',
              hasError ? 'text-destructive' : 'text-success'
            )}
          />
        }
      >
        <StatusIcon className='size-4' aria-hidden='true' />
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

/** One card of advanced settings, named after its heading. */
export function ChannelConfigurationCard(props: {
  title: string
  icon: ReactNode
  status: ChannelConfigurationStatus
  disabled?: boolean
  children: ReactNode
}) {
  return (
    <div
      role='group'
      aria-label={props.title}
      className={channelConfigurationBlockClassName(props.status, 'space-y-4')}
    >
      <div className='flex items-center gap-2.5'>
        <span className='text-muted-foreground' aria-hidden='true'>
          {props.icon}
        </span>
        <h4 className='min-w-0 flex-1 text-sm font-semibold tracking-tight'>
          {props.title}
        </h4>
        <ChannelConfigurationStatusIndicator status={props.status} />
      </div>
      <fieldset
        disabled={props.disabled}
        className='min-w-0 space-y-4 disabled:opacity-60'
      >
        {props.children}
      </fieldset>
    </div>
  )
}
