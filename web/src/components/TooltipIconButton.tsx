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
import type { ComponentProps, ReactElement } from 'react'

import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'

type TooltipIconButtonProps = Pick<
  ComponentProps<typeof Button>,
  'onClick' | 'disabled' | 'className' | 'aria-busy'
> & {
  'aria-label': string
  children: ReactElement
  size?: 'icon' | 'icon-sm'
}

export function TooltipIconButton({
  children,
  size = 'icon-sm',
  ...props
}: TooltipIconButtonProps) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={<Button variant='ghost' size={size} {...props} />}
      >
        {children}
      </TooltipTrigger>
      <TooltipContent>{props['aria-label']}</TooltipContent>
    </Tooltip>
  )
}
