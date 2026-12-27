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
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

import { GROUP_STATE_META, type GroupState } from './group-state'

export function GroupStateBadge(props: {
  state: GroupState
  className?: string
}) {
  const { t } = useTranslation()
  const meta = GROUP_STATE_META[props.state]
  return (
    <span
      className={cn(
        'inline-flex shrink-0 items-center gap-1.5 text-sm font-medium whitespace-nowrap',
        meta.text,
        props.className
      )}
    >
      <span aria-hidden className={cn('size-2 rounded-full', meta.dot)} />
      {t(meta.label)}
    </span>
  )
}
