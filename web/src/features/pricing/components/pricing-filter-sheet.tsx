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
import { SlidersHorizontal } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
} from '@/components/drawer-layout'
import { Button } from '@/components/ui/button'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from '@/components/ui/sheet'

import { PricingSidebar, type PricingSidebarProps } from './pricing-sidebar'

/** The market filters behind a button, for screens without room for a side column. */
export function PricingFilterSheet(props: {
  filters: PricingSidebarProps
  activeCount: number
  resultCount: number
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetTrigger render={<Button type='button' variant='outline' />}>
        <SlidersHorizontal aria-hidden />
        {t('Filter')}{' '}
        {props.activeCount > 0 && (
          <span className='bg-foreground text-background rounded px-1.5 text-xs leading-5 tabular-nums'>
            {props.activeCount}
          </span>
        )}
      </SheetTrigger>
      <SheetContent
        side='left'
        className={sideDrawerContentClassName('w-[min(22rem,88vw)]')}
      >
        <SheetHeader className='sr-only'>
          <SheetTitle>{t('Filter')}</SheetTitle>
          <SheetDescription>
            {t('Pick a group to see its models and prices.')}
          </SheetDescription>
        </SheetHeader>
        <div className='min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 pt-14 pb-5'>
          <PricingSidebar {...props.filters} />
        </div>
        <SheetFooter className={sideDrawerFooterClassName('grid-cols-1')}>
          <Button type='button' size='lg' onClick={() => setOpen(false)}>
            {t('Show {{count}} models', { count: props.resultCount })}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
