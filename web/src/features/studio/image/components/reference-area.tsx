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
import { FolderOpen, Upload, X } from 'lucide-react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  getReferenceTotalBytes,
  validateReferenceFiles,
} from '@/features/image-generation/lib/reference-validation'

import { AssetPickerDialog } from '../../components/asset-picker-dialog'
import { ParamField } from '../../components/param-field'
import {
  createDraftFile,
  releaseDraftFile,
  type DraftFile,
} from '../../stores/draft-store'
import { IMAGE_UPLOAD_ACCEPT } from '../lib/uploads'

type ReferenceAreaProps = {
  model: string
  /** Most references the model accepts; the caller hides the area at 0. */
  max: number
  references: DraftFile[]
  onChange: (references: DraftFile[]) => void
}

/** Reference images for the generate tab: none, one, or several to blend. */
export function ReferenceArea(props: ReferenceAreaProps) {
  const { t } = useTranslation()
  const input = useRef<HTMLInputElement>(null)
  const [pickerOpen, setPickerOpen] = useState(false)
  const room = props.max - props.references.length

  const add = (incoming: DraftFile[]) => {
    const error = validateReferenceFiles({
      files: incoming.map((item) => item.file),
      existingTotalBytes: getReferenceTotalBytes(
        props.references.map((item) => item.file)
      ),
      existingCount: props.references.length,
      model: props.model,
    })
    if (error) {
      for (const item of incoming) releaseDraftFile(item)
      toast.error(t(error.messageKey))
      return
    }
    props.onChange([...props.references, ...incoming])
  }

  const remove = (item: DraftFile) => {
    releaseDraftFile(item)
    props.onChange(props.references.filter((other) => other.id !== item.id))
  }

  return (
    <ParamField
      label={t('Reference images')}
      aside={
        <span className='text-muted-foreground text-xs tabular-nums'>
          {props.references.length}/{props.max}
        </span>
      }
    >
      <ul className='flex flex-wrap gap-2'>
        {props.references.map((item, index) => (
          <li key={item.id} className='relative size-20'>
            <img
              src={item.previewUrl}
              alt={item.file.name}
              className='size-full rounded-md border object-cover'
            />
            <span className='bg-background/80 absolute bottom-1 left-1 rounded px-1 text-xs'>
              {t('Image {{index}}', { index: index + 1 })}
            </span>
            <Button
              type='button'
              variant='secondary'
              size='icon-xs'
              className='absolute top-1 right-1'
              aria-label={t('Remove image {{index}}', { index: index + 1 })}
              onClick={() => remove(item)}
            >
              <X aria-hidden='true' />
            </Button>
          </li>
        ))}
      </ul>
      <div className='flex flex-wrap items-center gap-2'>
        <input
          ref={input}
          type='file'
          hidden
          multiple
          accept={IMAGE_UPLOAD_ACCEPT}
          aria-label={t('Upload reference images')}
          onChange={(event) => {
            const files = [...(event.target.files ?? [])]
            event.target.value = ''
            if (files.length > 0) {
              add(files.map((file) => createDraftFile(file)))
            }
          }}
        />
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={room <= 0}
          onClick={() => input.current?.click()}
        >
          <Upload aria-hidden='true' />
          {t('Upload reference images')}
        </Button>
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={room <= 0}
          onClick={() => setPickerOpen(true)}
        >
          <FolderOpen aria-hidden='true' />
          {t('Choose from assets')}
        </Button>
      </div>
      <p className='text-muted-foreground text-xs'>
        {t(
          'No image: text to image. One image: follow the reference. Several: blend them. Type @ in the prompt to point at an image.'
        )}
      </p>
      <AssetPickerDialog
        open={pickerOpen}
        onOpenChange={setPickerOpen}
        mediaType='image'
        max={Math.max(1, room)}
        onPick={add}
      />
    </ParamField>
  )
}
