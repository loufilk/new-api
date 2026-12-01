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
import { Upload } from 'lucide-react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

import { STUDIO_STORAGE_SAVE_FAILED } from '../../storage/errors'
import { useStudioAssetStore } from '../../stores/asset-store'
import type { StudioMediaType } from '../../types'
import { isMaterialFile } from '../lib/library'

/** Upload button and drop zone of "素材". `empty` is the new-user state. */
export function MaterialUpload(props: { empty: boolean }) {
  const { t } = useTranslation()
  const input = useRef<HTMLInputElement>(null)
  const [dragging, setDragging] = useState(false)

  const upload = async (files: File[]) => {
    const accepted = files.filter(isMaterialFile)
    if (accepted.length < files.length) {
      toast.error(t('Only image, video and audio files can be uploaded.'))
    }
    let uploaded = 0
    try {
      for (const file of accepted) {
        await useStudioAssetStore.getState().addAsset({
          kind: 'material',
          mediaType: file.type.split('/', 1)[0] as StudioMediaType,
          name: file.name,
          blob: file,
        })
        uploaded += 1
      }
    } catch (error) {
      // Storage is full or unreachable: the remaining files would fail too.
      toast.error(
        t(error instanceof Error ? error.message : STUDIO_STORAGE_SAVE_FAILED)
      )
    }
    if (uploaded > 0) {
      toast.success(t('{{count}} uploaded', { count: uploaded }))
    }
  }

  return (
    <div
      data-testid='material-drop-zone'
      className={cn(
        'flex flex-col items-center justify-center gap-2 rounded-lg border border-dashed p-4 text-center',
        props.empty && 'min-h-64',
        dragging && 'border-primary bg-primary/5'
      )}
      onDragOver={(event) => {
        event.preventDefault()
        setDragging(true)
      }}
      onDragLeave={() => setDragging(false)}
      onDrop={(event) => {
        event.preventDefault()
        setDragging(false)
        void upload([...event.dataTransfer.files])
      }}
    >
      {props.empty ? (
        <p className='font-medium'>{t('No materials yet')}</p>
      ) : null}
      <p className='text-muted-foreground text-sm'>
        {t('Drop images, videos or audio here, or choose files to upload.')}
      </p>
      <Button type='button' onClick={() => input.current?.click()}>
        <Upload aria-hidden='true' />
        {t('Upload materials')}
      </Button>
      <input
        ref={input}
        type='file'
        multiple
        hidden
        accept='image/*,video/*,audio/*'
        aria-label={t('Upload materials')}
        onChange={(event) => {
          void upload([...(event.target.files ?? [])])
          event.target.value = ''
        }}
      />
    </div>
  )
}
