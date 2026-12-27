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
  ChevronDown,
  Layers3,
  Percent,
  ReceiptText,
  Ruler,
  type LucideIcon,
} from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'

export function BillingExplainer(props: { displayTiers: boolean }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const steps: { icon: LucideIcon; title: string; body: string }[] = [
    {
      icon: Ruler,
      title: t('Look at the unit'),
      body: t(
        'Chat models are priced per 1M tokens, with input, output and cached input listed separately. Image and video models are priced per call or per second.'
      ),
    },
    {
      icon: Percent,
      title: t('The multiplier is already included'),
      body: props.displayTiers
        ? t(
            'Every price here already includes the price tier multiplier. Pick a tier to see what it costs there.'
          )
        : t(
            'Every price here already includes the group multiplier. With no group chosen you see the lowest price; pick a group to see what your key would pay.'
          ),
    },
    {
      icon: Layers3,
      title: t('Some models have tiers'),
      body: t(
        'Very long input or a faster mode can cost more. Open a model to see every tier in one table.'
      ),
    },
  ]
  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className='bg-card rounded-xl border'
    >
      <CollapsibleTrigger className='focus-visible:ring-ring/50 group flex w-full items-center gap-3 rounded-xl p-3 text-start outline-none focus-visible:ring-3 sm:px-4'>
        <span
          aria-hidden
          className='bg-muted flex size-9 shrink-0 items-center justify-center rounded-lg'
        >
          <ReceiptText className='size-4' />
        </span>
        <span className='min-w-0 flex-1'>
          <span className='block text-sm font-semibold'>
            {t('How billing works')}
          </span>
          <span className='text-muted-foreground block text-sm'>
            {t(
              'Prices already include the multiplier. Input, output and cached input are billed separately.'
            )}
          </span>
        </span>
        <span className='flex shrink-0 items-center gap-1 text-sm'>
          <span className='hidden sm:inline'>
            {open ? t('Hide explanation') : t('Show explanation')}
          </span>
          <ChevronDown
            aria-hidden
            className='text-muted-foreground size-4 transition-transform duration-200 group-aria-expanded:rotate-180'
          />
        </span>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <ol className='grid gap-x-8 gap-y-5 border-t p-4 sm:grid-cols-3 sm:p-5'>
          {steps.map((step) => (
            <li key={step.title} className='flex gap-3'>
              <step.icon
                aria-hidden
                className='text-muted-foreground mt-0.5 size-4 shrink-0'
              />
              <div className='space-y-1'>
                <h2 className='text-sm font-semibold'>{step.title}</h2>
                <p className='text-muted-foreground text-sm leading-6'>
                  {step.body}
                </p>
              </div>
            </li>
          ))}
        </ol>
      </CollapsibleContent>
    </Collapsible>
  )
}
