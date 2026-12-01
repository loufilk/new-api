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

import { cn } from '@/lib/utils'

import type { StudioTemplate } from '../../types'
import { TemplateCover } from './template-cover'

type TemplateCardProps = {
  template: StudioTemplate
  onOpen: (template: StudioTemplate) => void
  /** `list` is the compact row used by the asset library's list view. */
  layout?: 'grid' | 'list'
}

/** Template tile: generated cover, title and the model it suits. */
export function TemplateCard(props: TemplateCardProps) {
  const { t } = useTranslation()
  const template = props.template
  const isList = props.layout === 'list'
  return (
    <button
      type='button'
      className={cn(
        'bg-card hover:border-primary/50 focus-visible:ring-ring/50 flex w-full min-w-0 overflow-hidden rounded-lg border text-start transition-colors outline-none focus-visible:ring-3',
        isList ? 'items-center gap-2 p-2' : 'flex-col'
      )}
      onClick={() => props.onOpen(template)}
    >
      <TemplateCover
        template={template}
        className={
          isList
            ? 'size-12 shrink-0 rounded-md [&_svg]:size-5'
            : 'aspect-[4/3] w-full'
        }
      />
      <span className={cn('flex min-w-0 flex-col gap-0.5', !isList && 'p-2')}>
        <span className='truncate text-sm font-medium'>
          {t(template.title)}
        </span>
        <span className='text-muted-foreground truncate text-xs'>
          {t('Suited for {{model}}', { model: template.suitedModel })}
        </span>
      </span>
    </button>
  )
}
