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
import { useTranslation } from 'react-i18next'

import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'

export function BillingExplainer(props: { displayTiers: boolean }) {
  const { t } = useTranslation()
  const steps = [
    {
      title: t('Look at the unit'),
      body: t(
        'Chat models are priced per 1M tokens, with input, output and cached input listed separately. Image and video models are priced per call or per second.'
      ),
    },
    {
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
      title: t('Some models have tiers'),
      body: t(
        'Very long input or a faster mode can cost more. Open a model to see every tier in one table.'
      ),
    },
  ]
  return (
    <Collapsible className='w-full'>
      <CollapsibleTrigger className='text-muted-foreground hover:text-foreground focus-visible:ring-ring/50 group mx-auto flex min-h-8 items-center gap-1 rounded-full px-3 text-sm outline-none focus-visible:ring-2'>
        {t('How billing works')}
        <ChevronDown
          aria-hidden
          className='size-4 transition-transform duration-200 group-aria-expanded:rotate-180'
        />
      </CollapsibleTrigger>
      <CollapsibleContent>
        <ol className='mx-auto mt-3 grid max-w-5xl gap-x-10 gap-y-5 text-start sm:grid-cols-3'>
          {steps.map((step) => (
            <li key={step.title} className='space-y-1'>
              <h2 className='text-sm font-semibold'>{step.title}</h2>
              <p className='text-muted-foreground text-sm leading-6'>
                {step.body}
              </p>
            </li>
          ))}
        </ol>
      </CollapsibleContent>
    </Collapsible>
  )
}
