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
import { ChevronDown } from 'lucide-react'
import { type ReactNode, useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'

import { ChannelConfigurationStatusIndicator } from './channel-configuration-card'

/** One of the form's always visible blocks: a heading above a single card. */
export function ChannelFormBlock(props: {
  title: string
  children: ReactNode
}) {
  const id = useId()

  return (
    <section aria-labelledby={id} className='flex min-w-0 flex-col gap-3'>
      <h3 id={id} className='px-1 text-base font-semibold tracking-tight'>
        {props.title}
      </h3>
      <div className='border-border/60 bg-card flex flex-col gap-5 rounded-xl border p-4 sm:p-5'>
        {props.children}
      </div>
    </section>
  )
}

type ChannelAdvancedBlockProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** Names of the cards that differ from the defaults. */
  configured: string[]
  hasError: boolean
  children: ReactNode
}

/**
 * Settings most channels never need. It starts closed and names what is set,
 * so nothing changed here stays hidden.
 */
export function ChannelAdvancedBlock(props: ChannelAdvancedBlockProps) {
  const { t } = useTranslation()
  const id = useId()
  // Opened once, the cards stay mounted and keep what was typed into them.
  const [opened, setOpened] = useState(props.open)
  if (props.open && !opened) setOpened(true)

  return (
    <Collapsible
      open={props.open}
      onOpenChange={props.onOpenChange}
      className='border-border/60 bg-card shrink-0 rounded-xl border'
    >
      <h3>
        <CollapsibleTrigger
          type='button'
          aria-labelledby={`${id}-title`}
          aria-describedby={`${id}-summary`}
          className='group hover:bg-muted/40 focus-visible:ring-ring/50 flex w-full items-center gap-4 rounded-xl p-4 text-start transition-colors outline-none focus-visible:ring-[3px] sm:px-5'
        >
          <span className='min-w-0 flex-1'>
            <span
              id={`${id}-title`}
              className='block text-base font-semibold tracking-tight'
            >
              {t('Advanced')}
            </span>
            <span
              id={`${id}-summary`}
              className='text-muted-foreground mt-0.5 block text-sm font-normal'
            >
              {props.configured.length > 0
                ? t('Set: {{names}}', { names: props.configured.join(' · ') })
                : t('Most channels need no changes here')}
            </span>
          </span>
          {props.hasError && (
            <ChannelConfigurationStatusIndicator status='error' />
          )}
          <ChevronDown
            className='text-muted-foreground size-5 shrink-0 transition-transform group-data-panel-open:rotate-180'
            aria-hidden='true'
          />
        </CollapsibleTrigger>
      </h3>
      <CollapsibleContent
        keepMounted
        className='border-border/60 border-t p-4 sm:p-5'
      >
        {opened && props.children}
      </CollapsibleContent>
    </Collapsible>
  )
}
