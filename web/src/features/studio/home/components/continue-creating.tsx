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
import { Link, useNavigate } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { useStudioAssetStore } from '../../stores/asset-store'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import { recentStudioItems, type RecentStudioItem } from '../lib/recent-items'
import { RecentCard } from './recent-card'

/** Starter prompts for accounts with nothing yet. Values are i18n keys. */
const EXAMPLE_PROMPTS = [
  'A product photo of a ceramic mug on a wooden table, soft morning light',
  'A poster for a summer music festival, bold colors, clean layout',
  'A cat walking through a neon-lit alley in the rain, slow tracking shot',
]

type ContinueCreatingProps = {
  onUseExample: (prompt: string) => void
  onStartCreating: () => void
}

/** "继续创作": the last four works or canvases; examples for new users. */
export function ContinueCreating(props: ContinueCreatingProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const assets = useStudioAssetStore((state) => state.assets)
  const canvases = useStudioCanvasStore((state) => state.canvases)
  const items = recentStudioItems(assets, canvases, 4)

  const open = (item: RecentStudioItem) => {
    const canvasId =
      item.type === 'canvas' ? item.canvas.id : item.asset.origin?.canvasId
    if (canvasId) {
      void navigate({ to: '/studio/canvas/$canvasId', params: { canvasId } })
      return
    }
    const video = item.type === 'asset' && item.asset.mediaType === 'video'
    void navigate({ to: video ? '/studio/video' : '/studio/image' })
  }

  if (items.length === 0) {
    return (
      <section
        aria-label={t('Start creating')}
        className='flex min-w-0 flex-col gap-3'
      >
        <h2 className='text-base font-semibold'>{t('Try an example')}</h2>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Nothing here yet. Pick an example to fill the input, or write your own.'
          )}
        </p>
        <ul className='grid gap-2 sm:grid-cols-3'>
          {EXAMPLE_PROMPTS.map((prompt) => (
            <li key={prompt} className='min-w-0'>
              <Button
                type='button'
                variant='outline'
                className='h-full w-full justify-start py-2 text-start whitespace-normal'
                onClick={() => props.onUseExample(t(prompt))}
              >
                {t(prompt)}
              </Button>
            </li>
          ))}
        </ul>
        <Button
          type='button'
          className='self-start'
          onClick={props.onStartCreating}
        >
          {t('Start creating')}
        </Button>
      </section>
    )
  }

  return (
    <section
      aria-label={t('Continue creating')}
      className='flex min-w-0 flex-col gap-3'
    >
      <div className='flex items-center justify-between gap-2'>
        <h2 className='text-base font-semibold'>{t('Continue creating')}</h2>
        <Button variant='ghost' size='sm' render={<Link to='/studio/assets' />}>
          {t('View all')}
        </Button>
      </div>
      <ul className='grid grid-cols-2 gap-3 lg:grid-cols-4'>
        {items.map((item) => (
          <li key={`${item.type}:${item.id}`} className='min-w-0'>
            <RecentCard item={item} onOpen={open} />
          </li>
        ))}
      </ul>
    </section>
  )
}
