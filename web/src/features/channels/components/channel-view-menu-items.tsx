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
import { useTranslation } from 'react-i18next'

import type { DataTableViewMode } from '@/components/data-table'
import {
  DropdownMenuCheckboxItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
} from '@/components/ui/dropdown-menu'

import { useChannels } from './channels-provider'

export function ChannelViewMenuItems(props: {
  viewMode: DataTableViewMode
  onViewModeChange: (mode: DataTableViewMode) => void
  resizingAvailable: boolean
  resizing: boolean
  onResizingChange: (resizing: boolean) => void
}) {
  const { t } = useTranslation()
  const { sensitiveVisible, setSensitiveVisible } = useChannels()

  return (
    <>
      <DropdownMenuRadioGroup
        aria-label={t('View mode')}
        value={props.viewMode}
        onValueChange={(value) =>
          props.onViewModeChange(value as DataTableViewMode)
        }
      >
        <DropdownMenuRadioItem value='table'>
          {t('Table view')}
        </DropdownMenuRadioItem>
        <DropdownMenuRadioItem value='card'>
          {t('Card view')}
        </DropdownMenuRadioItem>
      </DropdownMenuRadioGroup>
      <DropdownMenuSeparator />
      <DropdownMenuCheckboxItem
        checked={!sensitiveVisible}
        onCheckedChange={(hidden) => setSensitiveVisible(!hidden)}
      >
        {t('Hide sensitive data')}
      </DropdownMenuCheckboxItem>
      {props.resizingAvailable && (
        <DropdownMenuCheckboxItem
          checked={props.resizing}
          onCheckedChange={props.onResizingChange}
        >
          {t('Resize columns')}
        </DropdownMenuCheckboxItem>
      )}
      <DropdownMenuSeparator />
    </>
  )
}
