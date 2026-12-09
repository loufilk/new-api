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
import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'

import { useUpdateOption } from '../hooks/use-update-option'
import { nextContentRowId, parseContentRows } from './utils'

// Server refreshes replace the local value, but unrelated renders keep edits.
export function useContentDraft<T>(incoming: T) {
  const [source, setSource] = useState(incoming)
  const [draft, setDraft] = useState(incoming)
  if (source !== incoming) {
    setSource(incoming)
    setDraft(incoming)
  }
  return [draft, setDraft] as const
}

export function useContentRows<T extends { id: number }>(data: string) {
  return useContentDraft(useMemo(() => parseContentRows<T>(data), [data]))
}

export function useContentVisibility(enabled: boolean, optionKey: string) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const [isEnabled, setEnabled] = useContentDraft(enabled)
  async function toggleEnabled(checked: boolean) {
    try {
      await updateOption.mutateAsync({ key: optionKey, value: checked })
      setEnabled(checked)
      toast.success(t('Setting saved'))
    } catch (error) {
      handleServerError(error, t('Failed to update setting'))
    }
  }
  return { updateOption, isEnabled, toggleEnabled }
}

type ContentRow<F> = F & { id: number }

export function useContentRowEditor<F extends object>(
  rows: ContentRow<F>[],
  replace: (rows: ContentRow<F>[]) => void
) {
  type Edit = { row: ContentRow<F> | null }
  const [edit, setEdit] = useState<Edit | null>(null)
  if (edit?.row && !rows.includes(edit.row)) setEdit(null)

  // Form validation may finish after a refresh or after another dialog opens.
  const current = useRef<{ edit: Edit | null; rows: ContentRow<F>[] } | null>(
    null
  )
  useLayoutEffect(() => {
    current.current = { edit, rows }
    return () => {
      current.current = null
    }
  }, [edit, rows])

  function close() {
    current.current = null
    setEdit(null)
  }

  function apply(values: F) {
    const snapshot = current.current
    if (!edit || snapshot?.edit !== edit) return false
    const updated = edit.row
      ? snapshot.rows.map((row) =>
          row === edit.row ? { ...row, ...values } : row
        )
      : [...snapshot.rows, { id: nextContentRowId(snapshot.rows), ...values }]
    replace(updated)
    close()
    return true
  }

  return {
    active: edit !== null,
    row: edit?.row,
    begin: (row: ContentRow<F> | null) => setEdit({ row }),
    close,
    onOpenChange: (open: boolean) => {
      if (!open) close()
    },
    apply,
  }
}
