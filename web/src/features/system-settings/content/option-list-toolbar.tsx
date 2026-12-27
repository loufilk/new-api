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
import { Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { SettingsSwitchField } from '../components/settings-form-layout'
import { SettingsSaveEntry } from '../components/settings-save'
import { useUpdateOption } from '../hooks/use-update-option'

type OptionListToolbarProps = {
  addLabel: string
  onAdd: () => void
  selectedCount: number
  onDeleteSelected: () => void
  /** Whether customers see this list, and the option that stores it. */
  enabled: boolean
  enabledKey: string
}

export function OptionListToolbar(props: OptionListToolbarProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const [enabled, setEnabled] = useState(props.enabled)
  const [loaded, setLoaded] = useState(props.enabled)
  if (loaded !== props.enabled) {
    setLoaded(props.enabled)
    setEnabled(props.enabled)
  }

  return (
    <div className='flex flex-wrap items-center justify-between gap-2'>
      <SettingsSaveEntry
        changes={enabled === props.enabled ? 0 : 1}
        onSave={() =>
          updateOption.mutateAsync({ key: props.enabledKey, value: enabled })
        }
        onDiscard={() => setEnabled(props.enabled)}
      />
      <div className='flex flex-wrap items-center gap-2'>
        <Button onClick={props.onAdd} size='sm'>
          <Plus data-icon='inline-start' />
          {props.addLabel}
        </Button>
        {props.selectedCount > 0 && (
          <Button
            onClick={props.onDeleteSelected}
            size='sm'
            variant='destructive'
          >
            <Trash2 data-icon='inline-start' />
            {t('Delete (')}
            {props.selectedCount})
          </Button>
        )}
      </div>
      <SettingsSwitchField
        checked={enabled}
        onCheckedChange={setEnabled}
        label={t('Enable')}
        className='py-0'
      />
    </div>
  )
}
