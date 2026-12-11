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

import type { RowData } from '@tanstack/react-table'

import { Checkbox } from '@/components/ui/checkbox'
import type { ColumnDef, Row } from '@/lib/console-table'

export function createSelectionColumn<T extends RowData>(options: {
  selectAllLabel: string
  rowLabel: string | ((row: Row<T>) => string)
  className?: string
}): ColumnDef<T> {
  return {
    id: 'select',
    header: ({ table }) => (
      <Checkbox
        checked={table.getIsAllPageRowsSelected()}
        indeterminate={
          table.getIsSomePageRowsSelected() &&
          !table.getIsAllPageRowsSelected()
        }
        onCheckedChange={(value) => table.toggleAllPageRowsSelected(!!value)}
        aria-label={options.selectAllLabel}
        className={options.className}
      />
    ),
    cell: ({ row }) => (
      <Checkbox
        checked={row.getIsSelected()}
        onCheckedChange={(value) => row.toggleSelected(!!value)}
        aria-label={
          typeof options.rowLabel === 'function'
            ? options.rowLabel(row)
            : options.rowLabel
        }
        className={options.className}
      />
    ),
    enableSorting: false,
    enableHiding: false,
    size: 40,
  }
}
