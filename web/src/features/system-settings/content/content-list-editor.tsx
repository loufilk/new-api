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
import { Plus, Trash2, Save } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table/static/static-data-table'
import { StaticRowActions } from '@/components/data-table/static/static-row-actions'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'

import { SettingsSwitchField } from '../components/settings-form-layout'
import { useContentSelection } from './use-content-selection'

type Props<T extends { id: number }> = {
  rows: T[]
  displayRows?: T[]
  columns: StaticDataTableColumn<T>[]
  emptyContent: string
  addLabel: string
  dirty: boolean
  saving: boolean
  enabled: boolean
  onToggle: (checked: boolean) => void
  onAdd: () => void
  onSave: () => void
  onEdit: (row: T) => void
  onRemove: (remaining: T[], single: boolean, count: number) => void
  describeRemoval: (single: boolean, count: number) => string
}

export function ContentListEditor<T extends { id: number }>(props: Props<T>) {
  const { t } = useTranslation()
  const {
    selected,
    toggleOne,
    toggleAll,
    requestDelete,
    dialog,
    deletingOne,
    deleteCount,
  } = useContentSelection(props.rows, props.onRemove)
  return (
    <div className='space-y-4'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex flex-wrap items-center gap-2'>
          <Button onClick={props.onAdd} size='sm'>
            <Plus className='mr-2 h-4 w-4' />
            {props.addLabel}
          </Button>
          <Button
            onClick={() => requestDelete()}
            size='sm'
            variant='destructive'
            disabled={selected.size === 0}
          >
            <Trash2 className='mr-2 h-4 w-4' />
            {t('Delete (')}
            {selected.size})
          </Button>
          <Button
            onClick={props.onSave}
            size='sm'
            variant='secondary'
            disabled={!props.dirty || props.saving}
          >
            <Save className='mr-2 h-4 w-4' />
            {props.saving ? t('Saving...') : t('Save Settings')}
          </Button>
        </div>
        <SettingsSwitchField
          checked={props.enabled}
          disabled={props.saving}
          onCheckedChange={props.onToggle}
          label={t('Enabled')}
          className='py-0'
        />
      </div>
      <StaticDataTable
        data={props.displayRows ?? props.rows}
        getRowKey={(row) => row.id}
        emptyContent={props.emptyContent}
        columns={[
          {
            id: 'select',
            className: 'w-12',
            header: (
              <Checkbox
                checked={
                  props.rows.length > 0 && selected.size === props.rows.length
                }
                onCheckedChange={toggleAll}
              />
            ),
            cell: (row) => (
              <Checkbox
                checked={selected.has(row.id)}
                onCheckedChange={(checked) => toggleOne(row.id, checked)}
              />
            ),
          },
          ...props.columns,
          {
            id: 'actions',
            header: t('Actions'),
            cell: (row) => (
              <StaticRowActions
                editLabel={t('Edit')}
                deleteLabel={t('Delete')}
                menuLabel={t('Open menu')}
                onEdit={() => props.onEdit(row)}
                onDelete={() => requestDelete(row)}
              />
            ),
          },
        ]}
      />
      <ConfirmDialog
        {...dialog}
        title={t('Are you sure?')}
        desc={props.describeRemoval(deletingOne === true, deleteCount)}
        confirmText={t('Delete')}
        destructive
      />
    </div>
  )
}
