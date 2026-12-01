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
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'

type ChoiceChipsProps<T extends string> = {
  /** Accessible name of the group. */
  label: string
  value: T
  options: { value: T; label: string }[]
  onChange: (value: T) => void
  disabled?: boolean
  className?: string
}

/** Single-choice chip row built on the shared toggle group. */
export function ChoiceChips<T extends string>(props: ChoiceChipsProps<T>) {
  return (
    <ToggleGroup
      aria-label={props.label}
      variant='outline'
      size='sm'
      spacing={1}
      className={props.className ?? 'flex-wrap'}
      disabled={props.disabled}
      value={[props.value]}
      onValueChange={(next: string[]) => {
        // Clicking the active chip must not clear a required choice.
        const picked = next.at(-1)
        if (picked !== undefined) props.onChange(picked as T)
      }}
    >
      {props.options.map((option) => (
        <ToggleGroupItem key={option.value} value={option.value}>
          {option.label}
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  )
}
