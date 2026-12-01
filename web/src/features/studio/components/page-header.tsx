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
import { CircleHelp } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from '@/components/ui/popover'

import { STUDIO_GUIDES } from '../constants'
import { useStudioShellStore } from '../stores/shell-store'
import type { StudioSection } from '../types'

type StudioPageHeaderProps = {
  section: StudioSection
  title: string
  description?: string
  /** Right-aligned actions. */
  children?: ReactNode
}

/** Page title with the "玩法说明" popover required beside it. */
export function StudioPageHeader(props: StudioPageHeaderProps) {
  const { t } = useTranslation()
  const steps = STUDIO_GUIDES[props.section]
  const open = useStudioShellStore((state) => state.guideOpen)
  const setOpen = useStudioShellStore((state) => state.setGuideOpen)

  return (
    <header className='flex flex-wrap items-center gap-x-3 gap-y-2'>
      <div className='min-w-0'>
        <div className='flex items-center gap-1'>
          <h1 className='text-xl font-semibold tracking-tight'>
            {props.title}
          </h1>
          {steps ? (
            <Popover open={open} onOpenChange={setOpen}>
              <PopoverTrigger
                render={<Button type='button' variant='ghost' size='sm' />}
              >
                <CircleHelp aria-hidden='true' />
                {t('How it works')}
              </PopoverTrigger>
              <PopoverContent align='start' className='w-80'>
                <PopoverHeader>
                  <PopoverTitle>{t('How it works')}</PopoverTitle>
                </PopoverHeader>
                <ol className='flex list-decimal flex-col gap-1.5 ps-5 text-sm'>
                  {steps.map((step) => (
                    <li key={step}>{t(step)}</li>
                  ))}
                </ol>
              </PopoverContent>
            </Popover>
          ) : null}
        </div>
        {props.description ? (
          <p className='text-muted-foreground text-sm'>{props.description}</p>
        ) : null}
      </div>
      {props.children ? (
        <div className='ms-auto flex items-center gap-2'>{props.children}</div>
      ) : null}
    </header>
  )
}
