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
import { useNavigate } from '@tanstack/react-router'
import { Copy, Star } from 'lucide-react'
import { nanoid } from 'nanoid'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

import { useStudioCatalog } from '../../hooks/use-studio-catalog'
import { useStudioActions } from '../../lib/actions'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import { useStudioPreferencesStore } from '../../stores/preferences-store'
import type { StudioTemplate } from '../../types'
import {
  instantiateTemplateDocument,
  recipeFromTemplate,
} from '../lib/template-logic'
import { TemplateCover } from './template-cover'

type TemplateDetailDialogProps = {
  /** null keeps the dialog closed. */
  template: StudioTemplate | null
  onClose: () => void
}

function TemplateDetail(props: { template: StudioTemplate }) {
  const { t } = useTranslation()
  const template = props.template
  const parameters = [
    { label: t('Aspect ratio'), value: template.ratio },
    { label: t('Output clarity'), value: template.resolution },
  ]
  if (template.count !== undefined) {
    parameters.push({ label: t('Count'), value: String(template.count) })
  }
  if (template.duration !== undefined) {
    parameters.push({
      label: t('Video length'),
      value: t('{{seconds}} seconds', { seconds: template.duration }),
    })
  }
  if (template.document) {
    parameters.push({
      label: t('Nodes'),
      value: String(template.document.nodes.length),
    })
  }

  return (
    <div className='flex flex-col gap-4'>
      <section aria-label={t('Effect')}>
        <TemplateCover
          template={template}
          className='aspect-video w-full rounded-lg'
        />
        <p className='text-muted-foreground mt-2 text-xs'>
          {t('Suited for {{model}}', { model: template.suitedModel })}
        </p>
      </section>
      <section className='flex flex-col gap-1.5'>
        <div className='flex items-center justify-between gap-2'>
          <h3 className='text-sm font-medium'>{t('Prompt text')}</h3>
          <CopyButton
            value={template.prompt}
            size='sm'
            aria-label={t('Copy prompt')}
          />
        </div>
        <p className='bg-muted rounded-md p-3 text-sm break-words whitespace-pre-wrap'>
          {template.prompt}
        </p>
      </section>
      <section className='flex flex-col gap-1.5'>
        <h3 className='text-sm font-medium'>{t('Parameters')}</h3>
        <dl className='grid grid-cols-2 gap-2 text-sm sm:grid-cols-4'>
          {parameters.map((parameter) => (
            <div key={parameter.label} className='rounded-md border p-2'>
              <dt className='text-muted-foreground text-xs'>
                {parameter.label}
              </dt>
              <dd className='font-medium'>{parameter.value}</dd>
            </div>
          ))}
        </dl>
      </section>
      <section className='flex flex-col gap-1.5'>
        <h3 className='text-sm font-medium'>{t('Materials to prepare')}</h3>
        {template.materials.length === 0 ? (
          <p className='text-muted-foreground text-sm'>
            {t('Nothing to prepare. You can generate right away.')}
          </p>
        ) : (
          <ul className='flex list-disc flex-col gap-1 ps-5 text-sm'>
            {template.materials.map((material) => (
              <li key={material}>{t(material)}</li>
            ))}
          </ul>
        )}
      </section>
    </div>
  )
}

/** Template details with "做同款" and "收藏". Nothing is submitted from here. */
export function TemplateDetailDialog(props: TemplateDetailDialogProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const actions = useStudioActions()
  const catalog = useStudioCatalog()
  const template = props.template
  const favorite = useStudioPreferencesStore((state) =>
    template ? state.favoriteTemplates.includes(template.id) : false
  )

  const remake = () => {
    if (!template) return
    if (template.kind === 'canvas') {
      const canvas = useStudioCanvasStore.getState().createCanvas({
        name: t(template.title),
        document: instantiateTemplateDocument(
          template.document ?? { nodes: [], edges: [] },
          nanoid
        ),
        templateId: template.id,
      })
      void navigate({
        to: '/studio/canvas/$canvasId',
        params: { canvasId: canvas.id },
      })
      return
    }
    const recipe = recipeFromTemplate(
      template,
      template.kind === 'video' ? catalog.videoModels : catalog.imageModels
    )
    if (recipe) actions.remake(recipe)
  }

  return (
    <Dialog
      open={template !== null}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={template ? t(template.title) : ''}
      description={template ? t(template.description) : undefined}
      footer={
        template ? (
          <>
            <Button
              variant='outline'
              aria-pressed={favorite}
              onClick={() =>
                useStudioPreferencesStore
                  .getState()
                  .setFavoriteTemplates([template.id], !favorite)
              }
            >
              <Star
                aria-hidden='true'
                className={cn(favorite && 'fill-amber-400 text-amber-500')}
              />
              {favorite ? t('Remove from favorites') : t('Add to favorites')}
            </Button>
            <Button onClick={remake}>
              <Copy aria-hidden='true' />
              {t('Remake')}
            </Button>
          </>
        ) : null
      }
    >
      {template ? <TemplateDetail template={template} /> : null}
    </Dialog>
  )
}
