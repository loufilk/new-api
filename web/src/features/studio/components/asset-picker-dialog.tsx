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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

import { readStudioAssetFile, useStudioAssetStore } from '../stores/asset-store'
import { createDraftFile, type DraftFile } from '../stores/draft-store'
import type { StudioMediaType } from '../types'
import { AssetMedia } from './asset-media'

type AssetPickerDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  mediaType: StudioMediaType
  /** How many assets may be picked at once. */
  max: number
  onPick: (files: DraftFile[]) => void
}

/** "从资产选择": pick works or materials already stored in the library. */
export function AssetPickerDialog(props: AssetPickerDialogProps) {
  const { t } = useTranslation()
  const assets = useStudioAssetStore((state) => state.assets)
  const [selected, setSelected] = useState<string[]>([])
  const [loading, setLoading] = useState(false)
  const choices = assets.filter(
    (asset) => asset.mediaType === props.mediaType && !asset.deletedAt
  )

  const toggle = (id: string) => {
    if (selected.includes(id)) {
      setSelected(selected.filter((item) => item !== id))
    } else if (props.max === 1) {
      setSelected([id])
    } else if (selected.length < props.max) {
      setSelected([...selected, id])
    }
  }

  const confirm = async () => {
    setLoading(true)
    const picked: DraftFile[] = []
    for (const id of selected) {
      const asset = choices.find((item) => item.id === id)
      const file = asset ? await readStudioAssetFile(asset) : null
      if (file) picked.push(createDraftFile(file, id))
    }
    setLoading(false)
    if (picked.length < selected.length) {
      toast.error(t('This asset can no longer be read.'))
    }
    if (picked.length > 0) props.onPick(picked)
    setSelected([])
    props.onOpenChange(false)
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Choose from assets')}
      description={t('Pick up to {{count}}', { count: props.max })}
      contentClassName='sm:max-w-3xl'
      footer={
        <>
          <Button variant='outline' onClick={() => props.onOpenChange(false)}>
            {t('Cancel')}
          </Button>
          <Button
            disabled={selected.length === 0 || loading}
            onClick={() => void confirm()}
          >
            {t('Use selected')}
          </Button>
        </>
      }
    >
      {choices.length === 0 ? (
        <EmptyState
          title={t('No assets yet')}
          description={t('Generated works and uploaded materials appear here.')}
          className='min-h-48'
        />
      ) : (
        <ul className='grid max-h-[60vh] grid-cols-3 gap-2 overflow-y-auto sm:grid-cols-4'>
          {choices.map((asset) => (
            <li key={asset.id}>
              <button
                type='button'
                aria-pressed={selected.includes(asset.id)}
                aria-label={asset.name}
                className={cn(
                  'block aspect-square w-full overflow-hidden rounded-md border',
                  selected.includes(asset.id) && 'ring-primary ring-2'
                )}
                onClick={() => toggle(asset.id)}
              >
                <AssetMedia asset={asset} />
              </button>
            </li>
          ))}
        </ul>
      )}
    </Dialog>
  )
}
