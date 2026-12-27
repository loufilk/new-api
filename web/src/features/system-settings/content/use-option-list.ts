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
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useUpdateOption } from '../hooks/use-update-option'
import { parseOptionList } from '../utils/option-list'

/**
 * A list kept in one system option. Confirming a dialog saves the whole list at
 * once, so there is no second Save button to forget.
 */
export function useOptionList<T extends { id: number }>(
  optionKey: string,
  data: string
) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const loaded = useMemo(() => parseOptionList<T>(data), [data])
  // Shows what was just saved until the settings have been read again.
  const [saved, setSaved] = useState<{ from: string; items: T[] } | null>(null)
  if (saved && saved.from !== data) setSaved(null)
  const items = saved?.from === data ? saved.items : (loaded ?? [])

  /** Returns whether the list was saved; a failed request reports itself. */
  const save = async (next: T[]) => {
    if (loaded === null) {
      toast.error(t('Failed to load settings'))
      return false
    }
    try {
      await updateOption.mutateAsync({
        key: optionKey,
        value: JSON.stringify(next),
      })
    } catch {
      return false
    }
    setSaved({ from: data, items: next })
    return true
  }

  return { items, save, isSaving: updateOption.isPending }
}
