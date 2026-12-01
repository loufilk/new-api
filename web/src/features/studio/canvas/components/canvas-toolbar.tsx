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
import {
  FolderOpen,
  Image as ImageIcon,
  Type,
  Upload,
  Video,
} from 'lucide-react'
import { useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Separator } from '@/components/ui/separator'

import type { StudioCanvasNodeKind } from '../../types'

type CanvasToolbarProps = {
  assetsOpen: boolean
  onToggleAssets: () => void
  onAddNode: (kind: StudioCanvasNodeKind) => void
  onUpload: (files: File[]) => void
}

/** Left rail of the editor: new nodes, uploads and the asset drawer. */
export function CanvasToolbar(props: CanvasToolbarProps) {
  const { t } = useTranslation()
  const fileInput = useRef<HTMLInputElement>(null)

  return (
    <div
      role='toolbar'
      aria-label={t('Canvas tools')}
      aria-orientation='vertical'
      className='bg-background flex shrink-0 flex-col items-center gap-1 border-e p-1.5'
    >
      <Button
        variant='ghost'
        size='icon'
        aria-label={t('Add text node')}
        title={t('Add text node')}
        onClick={() => props.onAddNode('text')}
      >
        <Type aria-hidden='true' />
      </Button>
      <Button
        variant='ghost'
        size='icon'
        aria-label={t('Add image node')}
        title={t('Add image node')}
        onClick={() => props.onAddNode('image')}
      >
        <ImageIcon aria-hidden='true' />
      </Button>
      <Button
        variant='ghost'
        size='icon'
        aria-label={t('Add video node')}
        title={t('Add video node')}
        onClick={() => props.onAddNode('video')}
      >
        <Video aria-hidden='true' />
      </Button>
      <Separator className='my-1' />
      <Button
        variant='ghost'
        size='icon'
        aria-label={t('Upload material')}
        title={t('Upload material')}
        onClick={() => fileInput.current?.click()}
      >
        <Upload aria-hidden='true' />
      </Button>
      <input
        ref={fileInput}
        type='file'
        accept='image/*,video/*'
        multiple
        hidden
        aria-label={t('Upload material')}
        onChange={(event) => {
          props.onUpload([...(event.target.files ?? [])])
          // Picking the same file again must fire a change.
          event.target.value = ''
        }}
      />
      <Button
        variant={props.assetsOpen ? 'secondary' : 'ghost'}
        size='icon'
        aria-label={t('Assets')}
        aria-pressed={props.assetsOpen}
        title={t('Assets')}
        onClick={props.onToggleAssets}
      >
        <FolderOpen aria-hidden='true' />
      </Button>
    </div>
  )
}
