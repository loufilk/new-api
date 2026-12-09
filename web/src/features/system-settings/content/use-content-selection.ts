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

export function useContentSelection(rows: readonly { id: number }[]) {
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
  return { selected, toggleOne, toggleAll }
}
