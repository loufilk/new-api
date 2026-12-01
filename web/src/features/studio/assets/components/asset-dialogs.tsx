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

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { toIntlLocale } from '@/i18n/languages'
import { formatBytes, formatTimestampToDate } from '@/lib/format'

import { AssetMedia } from '../../components/asset-media'
import { useStudioAssetStore } from '../../stores/asset-store'
import type { StudioAsset } from '../../types'

type AssetDialogProps = {
  /** null keeps the dialog closed. */
  asset: StudioAsset | null
  onClose: () => void
}

export function AssetPreviewDialog(props: AssetDialogProps) {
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

function RenameForm(props: { asset: StudioAsset; onClose: () => void }) {
  const { t } = useTranslation()
  const [name, setName] = useState(props.asset.name)
  return (
    <form
      className='flex flex-col gap-4'
      onSubmit={(event) => {
        event.preventDefault()
        useStudioAssetStore.getState().renameAsset(props.asset.id, name)
        props.onClose()
      }}
    >
      <div className='flex flex-col gap-2'>
        <Label htmlFor='studio-asset-name'>{t('Name')}</Label>
        <Input
          id='studio-asset-name'
          value={name}
          maxLength={120}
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

export function AssetRenameDialog(props: AssetDialogProps) {
  const { t } = useTranslation()
  return (
    <Dialog
      open={props.asset !== null}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Rename')}
      contentClassName='sm:max-w-md'
    >
      {props.asset ? (
        <RenameForm
          key={props.asset.id}
          asset={props.asset}
          onClose={props.onClose}
        />
      ) : null}
    </Dialog>
  )
}
