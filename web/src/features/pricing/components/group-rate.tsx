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

/** A group multiplier. Groups above the list price are the filled ones. */
export function GroupRate(props: { ratio: number; className?: string }) {
  return (
    <span
      aria-hidden
      className={cn(
        'inline-flex shrink-0 items-baseline rounded border px-1.5 font-mono text-xs leading-5 font-semibold tabular-nums',
        props.ratio > 1
          ? 'border-foreground bg-foreground text-background'
          : 'bg-background text-foreground border-foreground/25',
        props.className
      )}
    >
      {props.ratio}
      <span className='text-[0.8em] opacity-70'>×</span>
    </span>
  )
}
