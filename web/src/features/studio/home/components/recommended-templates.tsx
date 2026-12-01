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

import { TemplateCard } from '../../templates/components/template-card'
import { STUDIO_TEMPLATES } from '../../templates/data'

/** "推荐模板": one row of the most recommended official templates. */
export function RecommendedTemplates() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const templates = [...STUDIO_TEMPLATES]
    .sort((a, b) => b.recommended - a.recommended)
    .slice(0, 6)
  if (templates.length === 0) return null

  return (
    <section
      aria-label={t('Recommended templates')}
      className='flex min-w-0 flex-col gap-3'
    >
      <div className='flex items-center justify-between gap-2'>
        <h2 className='text-base font-semibold'>
          {t('Recommended templates')}
        </h2>
        <Button
          variant='ghost'
          size='sm'
          render={<Link to='/studio/templates' />}
        >
          {t('View more')}
        </Button>
      </div>
      <ul className='flex gap-3 overflow-x-auto pb-1'>
        {templates.map((template) => (
          <li key={template.id} className='w-44 shrink-0 sm:w-52'>
            <TemplateCard
              template={template}
              onOpen={(picked) =>
                void navigate({
                  to: '/studio/templates',
                  search: { tab: picked.kind, template: picked.id },
                })
              }
            />
          </li>
        ))}
      </ul>
    </section>
  )
}
