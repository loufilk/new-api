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

import { AssetPickerDialog } from '../../components/asset-picker-dialog'
import { ParamField } from '../../components/param-field'
import {
  createDraftFile,
  releaseDraftFile,
  type DraftFile,
} from '../../stores/draft-store'
import { IMAGE_UPLOAD_ACCEPT, sourceImageError } from '../lib/uploads'

type SourcePickerProps = {
  label: string
  value: DraftFile | null
  onChange: (value: DraftFile | null) => void
  /** Show a thumbnail of the chosen image. Off when an editor shows it instead. */
  preview?: boolean
}

/** One source image, uploaded or taken from the asset library. */
export function SourcePicker(props: SourcePickerProps) {
  const { t } = useTranslation()
  const input = useRef<HTMLInputElement>(null)
  const [pickerOpen, setPickerOpen] = useState(false)

  const replace = (next: DraftFile | null) => {
    releaseDraftFile(props.value)
    props.onChange(next)
  }

  const upload = (files: FileList | null) => {
    const file = files?.[0]
    if (!file) return
    const error = sourceImageError(file)
    if (error) {
      toast.error(t(error))
      return
    }
    replace(createDraftFile(file))
  }

  return (
    <ParamField label={props.label}>
      <div className='flex flex-wrap items-center gap-2'>
        {props.value && props.preview ? (
          <img
            src={props.value.previewUrl}
            alt={props.value.file.name}
            className='size-16 rounded-md border object-cover'
          />
        ) : null}
        <input
          ref={input}
          type='file'
          hidden
          accept={IMAGE_UPLOAD_ACCEPT}
          aria-label={props.label}
          onChange={(event) => {
            upload(event.target.files)
            event.target.value = ''
          }}
        />
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={() => input.current?.click()}
        >
          <Upload aria-hidden='true' />
          {props.value ? t('Replace image') : t('Upload image')}
        </Button>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={() => setPickerOpen(true)}
        >
          <FolderOpen aria-hidden='true' />
          {t('Choose from assets')}
        </Button>
        {props.value ? (
          <Button
            type='button'
            variant='ghost'
            size='sm'
            onClick={() => replace(null)}
          >
            <X aria-hidden='true' />
            {t('Remove image')}
          </Button>
        ) : null}
      </div>
      {props.value ? null : (
        <p className='text-muted-foreground text-xs'>
          {t('PNG, JPEG or WebP, up to 15MB.')}
        </p>
      )}
      <AssetPickerDialog
        open={pickerOpen}
        onOpenChange={setPickerOpen}
        mediaType='image'
        max={1}
        onPick={(files) => replace(files[0] ?? null)}
      />
    </ParamField>
  )
}
