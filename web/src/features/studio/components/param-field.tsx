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

import { cn } from '@/lib/utils'

type ParamFieldProps = {
  label: string
  /** Right-aligned content on the label row. */
  aside?: ReactNode
  className?: string
  children: ReactNode
}

/** Caption plus control, for controls that carry their own accessible name. */
export function ParamField(props: ParamFieldProps) {
  return (
    <div className={cn('flex min-w-0 flex-col gap-1.5', props.className)}>
      <div className='flex min-h-7 items-center justify-between gap-2'>
        <span className='text-sm font-medium'>{props.label}</span>
        {props.aside}
      </div>
      {props.children}
    </div>
  )
}
