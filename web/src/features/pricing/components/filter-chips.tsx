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
import type { ReactNode } from 'react'

import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

export interface FilterChip {
  value: string
  label: string
  count?: number
  leading?: ReactNode
}

export function FilterChips(props: {
  title: string
  descriptionId?: string
  value: string
  options: FilterChip[]
  onChange: (value: string) => void
}) {
  return (
    <div
      role='group'
      aria-label={props.title}
      aria-describedby={props.descriptionId}
      className='flex min-w-0 flex-wrap gap-1.5'
    >
      {props.options.map((option) => {
        const active = props.value === option.value
        return (
          <Button
            key={option.value}
            type='button'
            variant='outline'
            size='sm'
            aria-pressed={active}
            aria-label={[option.label, option.count]
              .filter((part) => part != null)
              .join(' ')}
            className={cn(
              'h-auto min-h-7 max-w-full gap-1.5 px-2 py-1 text-xs font-normal',
              active && 'border-foreground/60 bg-muted font-medium'
            )}
            onClick={() => props.onChange(option.value)}
          >
            {option.leading}
            <span className='min-w-0 text-start [overflow-wrap:anywhere] whitespace-normal'>
              {option.label}
            </span>
            {option.count != null && (
              <span className='bg-muted text-muted-foreground rounded px-1 tabular-nums'>
                {option.count}
              </span>
            )}
          </Button>
        )
      })}
    </div>
  )
}
