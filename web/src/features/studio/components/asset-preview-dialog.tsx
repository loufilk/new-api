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
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { toIntlLocale } from '@/i18n/languages'
import { formatBytes, formatTimestampToDate } from '@/lib/format'

import type { StudioAsset } from '../types'
import { AssetMedia } from './asset-media'

type AssetPreviewDialogProps = {
  /** null keeps the dialog closed. */
  asset: StudioAsset | null
  onClose: () => void
}

/** An asset at full size, with its facts and the prompt that made it. */
export function AssetPreviewDialog(props: AssetPreviewDialogProps) {
  const { i18n } = useTranslation()
  const asset = props.asset
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const facts: string[] = []
  if (asset?.recipe?.model) facts.push(asset.recipe.model)
  if (asset?.width && asset.height) facts.push(`${asset.width}×${asset.height}`)
  if (asset?.size) facts.push(formatBytes(asset.size, locale))
  if (asset) facts.push(formatTimestampToDate(asset.createdAt, 'milliseconds'))

  return (
    <Dialog
      open={asset !== null}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={asset?.name ?? ''}
      description={facts.join(' · ')}
      contentClassName='sm:max-w-3xl'
    >
      {asset ? (
        <div className='flex flex-col gap-3'>
          <div className='bg-muted h-[55vh] overflow-hidden rounded-lg'>
            <AssetMedia asset={asset} controls fit='contain' />
          </div>
          {asset.recipe?.prompt ? (
            <p className='text-sm break-words whitespace-pre-wrap'>
              {asset.recipe.prompt}
            </p>
          ) : null}
        </div>
      ) : null}
    </Dialog>
  )
}
