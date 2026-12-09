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
import { useEffect, useRef } from 'react'
import type {
  DefaultValues,
  FieldPath,
  FieldPathValue,
  FieldValues,
  UseFormReturn,
} from 'react-hook-form'

type RefreshableForm<T extends FieldValues> = Pick<
  UseFormReturn<T>,
  'getFieldState' | 'formState' | 'setValue' | 'resetDefaultValues'
>

/** Refresh saved defaults without clearing edits, errors or a pending submit. */
export function syncSettingsFormDefaults<T extends FieldValues>(
  form: RefreshableForm<T>,
  values: DefaultValues<T>
) {
  const pendingFields: [string, unknown][] = Object.entries(values)
  for (const [name, value] of pendingFields) {
    if (value && typeof value === 'object' && !Array.isArray(value)) {
      const children = Object.entries(value)
      if (children.length > 0) {
        pendingFields.push(
          ...children.map(([key, child]): [string, unknown] => [
            `${name}.${key}`,
            child,
          ])
        )
        continue
      }
    }
    const field = name as FieldPath<T>
    if (!form.getFieldState(field, form.formState).isDirty) {
      form.setValue(field, value as FieldPathValue<T, FieldPath<T>>)
    }
  }
  // Unlike reset(), this retains isSubmitting and recomputes which edits have
  // actually been acknowledged by the server (including partial saves).
  form.resetDefaultValues(values)
}

/**
 * Refresh a react-hook-form instance whenever the saved defaults change.
 * Guards against naively resetting on every render by tracking the last
 * serialized snapshot of the defaults.
 */
export function useResetForm<TFieldValues extends FieldValues>(
  form: RefreshableForm<TFieldValues>,
  values: DefaultValues<TFieldValues> | undefined
) {
  const lastSerializedDefaults = useRef<string | null>(null)

  useEffect(() => {
    if (!values) return

    const serializedDefaults = JSON.stringify(values)
    if (serializedDefaults === lastSerializedDefaults.current) {
      return
    }

    syncSettingsFormDefaults<TFieldValues>(form, values)
    lastSerializedDefaults.current = serializedDefaults
  }, [values, form])
}
