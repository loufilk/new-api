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
import { useState, type ReactNode } from 'react'
import {
  get,
  useFormState,
  useWatch,
  type Control,
  type FieldPath,
  type FieldValues,
} from 'react-hook-form'

type SettingsWhenOnProps<T extends FieldValues> = {
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  control: Control<T, any, any>
  /** The switch, or an address that turns the feature on by being filled in. */
  name: FieldPath<T>
  /** The settings inside. */
  fields: readonly FieldPath<T>[]
  /** Shows them while off, for example because one of them blocks the switch. */
  alsoWhen?: boolean
  children: ReactNode
}

/**
 * Settings that do nothing while a feature is off, so they only show while it
 * is on. They keep their values. If one of them needs correcting before the
 * form can be saved it shows anyway, and stays until the form has no changes
 * left, so that it does not disappear while someone types in it.
 */
export function SettingsWhenOn<T extends FieldValues>(
  props: SettingsWhenOnProps<T>
) {
  const { control, fields, name } = props
  const on = Boolean(useWatch({ control, name }))
  const { errors, isDirty } = useFormState({ control })
  const needsCorrection = fields.some((field) => Boolean(get(errors, field)))
  const [last, setLast] = useState({ on, shown: on })
  const shown =
    on ||
    needsCorrection ||
    Boolean(props.alsoWhen) ||
    (last.on === on && last.shown && isDirty)
  if (last.on !== on || last.shown !== shown) setLast({ on, shown })
  return shown ? props.children : null
}
