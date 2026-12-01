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
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

type RenameCanvasDialogProps = {
  /** Current name; the dialog is mounted per rename. */
  name: string
  onRename: (name: string) => void
  onClose: () => void
}

export function RenameCanvasDialog(props: RenameCanvasDialogProps) {
  const { t } = useTranslation()
  const formId = useId()
  const inputId = useId()
  const [name, setName] = useState(props.name)

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Rename canvas')}
      contentClassName='sm:max-w-md'
      footer={
        <>
          <Button variant='outline' onClick={props.onClose}>
            {t('Cancel')}
          </Button>
          <Button type='submit' form={formId} disabled={!name.trim()}>
            {t('Save')}
          </Button>
        </>
      }
    >
      <form
        id={formId}
        className='flex flex-col gap-2'
        onSubmit={(event) => {
          event.preventDefault()
          if (!name.trim()) return
          props.onRename(name)
          props.onClose()
        }}
      >
        <Label htmlFor={inputId}>{t('Canvas name')}</Label>
        <Input
          id={inputId}
          value={name}
          maxLength={80}
          autoFocus
          onChange={(event) => setName(event.target.value)}
        />
      </form>
    </Dialog>
  )
}
