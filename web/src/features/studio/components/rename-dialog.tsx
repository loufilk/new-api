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

type RenameFormProps = {
  /** Caption of the name field. */
  label: string
  /** Current name. */
  name: string
  maxLength: number
  onRename: (name: string) => void
  onClose: () => void
}

type RenameDialogProps = RenameFormProps & {
  open: boolean
  title: string
}

function RenameForm(props: RenameFormProps) {
  const { t } = useTranslation()
  const inputId = useId()
  const [name, setName] = useState(props.name)
  return (
    <form
      className='flex flex-col gap-4'
      onSubmit={(event) => {
        event.preventDefault()
        if (!name.trim()) return
        props.onRename(name)
        props.onClose()
      }}
    >
      <div className='flex flex-col gap-2'>
        <Label htmlFor={inputId}>{props.label}</Label>
        <Input
          id={inputId}
          value={name}
          maxLength={props.maxLength}
          autoFocus
          onChange={(event) => setName(event.target.value)}
        />
      </div>
      <div className='flex justify-end gap-2'>
        <Button type='button' variant='outline' onClick={props.onClose}>
          {t('Cancel')}
        </Button>
        <Button type='submit' disabled={!name.trim()}>
          {t('Save')}
        </Button>
      </div>
    </form>
  )
}

/** Renames an asset or a canvas. The field starts over each time it opens. */
export function RenameDialog(props: RenameDialogProps) {
  return (
    <Dialog
      open={props.open}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={props.title}
      contentClassName='sm:max-w-md'
    >
      {props.open ? (
        <RenameForm
          label={props.label}
          name={props.name}
          maxLength={props.maxLength}
          onRename={props.onRename}
          onClose={props.onClose}
        />
      ) : null}
    </Dialog>
  )
}
