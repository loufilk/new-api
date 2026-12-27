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
import { cn } from '@/lib/utils'

import type { CustomerGroupNotice } from './notice'

const LEVEL_TEXT: Record<CustomerGroupNotice['level'], string> = {
  info: 'text-muted-foreground',
  degraded: 'text-warning',
  down: 'text-destructive',
}

export function GroupNoticeText(props: {
  notice: CustomerGroupNotice
  id?: string
  className?: string
}) {
  return (
    <span
      id={props.id}
      className={cn(
        'block min-w-0 text-sm font-normal [overflow-wrap:anywhere]',
        LEVEL_TEXT[props.notice.level],
        props.className
      )}
    >
      {props.notice.message}
    </span>
  )
}
