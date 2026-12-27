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
import { useQueryClient } from '@tanstack/react-query'
import { Power, PowerOff, Pencil, Edit, Scale } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { DataTableRowActionMenu } from '@/components/data-table/core/row-action-menu'
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
} from '@/components/ui/dropdown-menu'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import type { Row } from '@/lib/console-table'
import { useAuthStore } from '@/stores/auth-store'

import { handleEnableTagChannels, handleDisableTagChannels } from '../lib'
import type { Channel } from '../types'
import { useChannels } from './channels-provider'

interface DataTableTagRowActionsProps {
  row: Row<Channel & { tag?: string }>
}

export function DataTableTagRowActions({ row }: DataTableTagRowActionsProps) {
  const { t } = useTranslation()
  const tag = row.original.tag
  const { setOpen, setCurrentTag, setCurrentRow } = useChannels()
  const queryClient = useQueryClient()
  const canWrite = hasPermission(
    useAuthStore((state) => state.auth.user),
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.WRITE
  )

  if (!tag) return null

  const handleEnableAll = () => {
    handleEnableTagChannels(tag, queryClient)
  }

  const handleDisableAll = () => {
    handleDisableTagChannels(tag, queryClient)
  }

  const handleBatchEdit = () => {
    setCurrentTag(tag)
    setOpen('tag-batch-edit')
  }

  const handleEditRouting = () => {
    setCurrentRow(row.original)
    setOpen('routing')
  }

  const handleEditTag = () => {
    setCurrentTag(tag)
    setOpen('edit-tag')
  }

  return (
    <DataTableRowActionMenu ariaLabel={t('Open menu')}>
      <DropdownMenuItem onClick={handleEditTag}>
        {t('Edit Tag')}
        <DropdownMenuShortcut>
          <Edit size={16} />
        </DropdownMenuShortcut>
      </DropdownMenuItem>

      <DropdownMenuItem disabled={!canWrite} onClick={handleEditRouting}>
        {t('Priority and weight')}
        <DropdownMenuShortcut>
          <Scale size={16} />
        </DropdownMenuShortcut>
      </DropdownMenuItem>

      {/* Batch Edit */}
      <DropdownMenuItem onClick={handleBatchEdit}>
        {t('Batch Edit')}
        <DropdownMenuShortcut>
          <Pencil size={16} />
        </DropdownMenuShortcut>
      </DropdownMenuItem>

      <DropdownMenuSeparator />

      {/* Enable All */}
      <DropdownMenuItem onClick={handleEnableAll}>
        {t('Enable All')}
        <DropdownMenuShortcut>
          <Power size={16} />
        </DropdownMenuShortcut>
      </DropdownMenuItem>

      {/* Disable All */}
      <DropdownMenuItem onClick={handleDisableAll}>
        {t('Disable All')}
        <DropdownMenuShortcut>
          <PowerOff size={16} />
        </DropdownMenuShortcut>
      </DropdownMenuItem>
    </DataTableRowActionMenu>
  )
}
