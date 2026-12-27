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

import { Alert, AlertDescription } from '@/components/ui/alert'

/** A caution about the draft, with the ways to settle it on the right. */
export function ChannelWarningAlert(props: {
  children: ReactNode
  actions?: ReactNode
}) {
  return (
    <Alert className='border-amber-200 bg-amber-50 text-amber-900 dark:border-amber-500/40 dark:bg-amber-500/10 dark:text-amber-50'>
      <AlertDescription className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
        <span>{props.children}</span>
        {props.actions && (
          <span className='flex shrink-0 flex-wrap gap-2'>{props.actions}</span>
        )}
      </AlertDescription>
    </Alert>
  )
}
