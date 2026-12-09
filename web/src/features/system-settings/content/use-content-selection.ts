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

export function useContentSelection<T extends { id: number }>(
  rows: T[],
  remove: (remaining: T[], single: boolean, count: number) => void
) {
  const [pending, setPending] = useState<{
    source: T[]
    ids: ReadonlySet<number>
    single: boolean
  } | null>(null)
  // A refresh can reuse a numeric ID for different content. Ask for a new
  // confirmation whenever the list being edited has changed.
  if (pending && pending.source !== rows) setPending(null)

  const [ids, setIds] = useState<ReadonlySet<number>>(() => new Set())
  const selected = useMemo(
    () => new Set(rows.filter((row) => ids.has(row.id)).map((row) => row.id)),
    [rows, ids]
  )
  // A refreshed list can drop selected rows. Forget those IDs before an editor reuses them.
  if (selected.size !== ids.size) setIds(selected)

  function toggleOne(id: number, checked: boolean) {
    setIds((previous) => {
      if (previous.has(id) === checked) return previous
      const next = new Set(previous)
      if (checked) next.add(id)
      else next.delete(id)
      return next
    })
  }
  function toggleAll(checked: boolean) {
    setIds(new Set(checked ? rows.map((row) => row.id) : []))
  }
  function requestDelete(row?: T) {
    const targets = row ? new Set([row.id]) : selected
    if (targets.size) {
      setPending({ source: rows, ids: targets, single: row !== undefined })
    }
  }
  const dialog = {
    open: pending !== null && pending.source === rows,
    onOpenChange(open: boolean) {
      if (!open) setPending(null)
    },
    handleConfirm() {
      if (!pending || pending.source !== rows) return
      remove(
        rows.filter((row) => !pending.ids.has(row.id)),
        pending.single,
        pending.ids.size
      )
      setPending(null)
    },
  }
  return {
    selected,
    toggleOne,
    toggleAll,
    requestDelete,
    dialog,
    deletingOne: pending?.single,
    deleteCount: pending?.ids.size ?? 0,
  }
}
