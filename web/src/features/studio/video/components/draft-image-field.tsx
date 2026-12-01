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
import { FolderOpen } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { ReferenceUploader } from '@/features/image-generation/components/ReferenceUploader'

import { AssetPickerDialog } from '../../components/asset-picker-dialog'
import {
  createDraftFile,
  releaseDraftFile,
  type DraftFile,
} from '../../stores/draft-store'

type DraftImageFieldProps = {
  /** Accessible name of the upload area, e.g. "First frame". */
  label: string
  description: string
  items: DraftFile[]
  max: number
  onChange: (items: DraftFile[]) => void
}

/** Images attached to a draft: upload, paste, drop or "从资产选择". */
export function DraftImageField(props: DraftImageFieldProps) {
  const { t } = useTranslation()
  const [pickerOpen, setPickerOpen] = useState(false)

  const add = (incoming: DraftFile[]) => {
    // A single slot is replaced; a list is filled up to the model's limit.
    if (props.max === 1) {
      const next = incoming.slice(0, 1)
      for (const item of [...props.items, ...incoming.slice(1)]) {
        releaseDraftFile(item)
      }
      props.onChange(next)
      return
    }
    const room = Math.max(props.max - props.items.length, 0)
    for (const item of incoming.slice(room)) releaseDraftFile(item)
    if (incoming.length > room) {
      toast.error(t('Up to {{count}} reference images', { count: props.max }))
    }
    if (room > 0) props.onChange([...props.items, ...incoming.slice(0, room)])
  }

  const addFiles = (files: File[]) => {
    const images = files.filter((file) => file.type.startsWith('image/'))
    if (images.length < files.length) {
      toast.error(t('Only image files can be used here.'))
    }
    if (images.length > 0) add(images.map((file) => createDraftFile(file)))
  }

  const remove = (id: string) => {
    releaseDraftFile(props.items.find((item) => item.id === id))
    props.onChange(props.items.filter((item) => item.id !== id))
  }

  return (
    <div className='flex min-w-0 flex-col gap-2'>
      <ReferenceUploader
        pickerLabel={props.label}
        description={props.description}
        items={props.items.map((item) => ({
          id: item.id,
          file: item.file,
          previewUrl: item.previewUrl,
          name: item.file.name,
          size: item.file.size,
          mime: item.file.type,
        }))}
        maxAllowed={props.max}
        disabled={false}
        errorKey={null}
        onAddFiles={addFiles}
        onRemove={remove}
      />
      <Button
        type='button'
        variant='outline'
        size='sm'
        className='self-start'
        onClick={() => setPickerOpen(true)}
      >
        <FolderOpen aria-hidden='true' />
        {t('Choose from assets')}
      </Button>
      <AssetPickerDialog
        open={pickerOpen}
        onOpenChange={setPickerOpen}
        mediaType='image'
        max={props.max}
        onPick={add}
      />
    </div>
  )
}
