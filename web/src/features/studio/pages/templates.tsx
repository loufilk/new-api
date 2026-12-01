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
import { useNavigate, useSearch } from '@tanstack/react-router'
import { LayoutTemplate, Search } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { Input } from '@/components/ui/input'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { ChoiceChips } from '../components/choice-chips'
import { StudioPageHeader } from '../components/page-header'
import { STUDIO_TEMPLATE_CATEGORIES } from '../templates/categories'
import { TemplateCard } from '../templates/components/template-card'
import { TemplateDetailDialog } from '../templates/components/template-detail-dialog'
import { STUDIO_TEMPLATES } from '../templates/data'
import {
  filterTemplates,
  sortTemplates,
  visibleTemplateCategories,
  type TemplateCategoryFilter,
  type TemplateSort,
} from '../templates/lib/template-logic'
import type { StudioTemplateKind } from '../types'

/** "模板": official templates by kind and use, each with a "做同款" entry. */
export function StudioTemplatesPage() {
  const { t } = useTranslation()
  const search = useSearch({ from: '/studio/templates' })
  const navigate = useNavigate({ from: '/studio/templates' })
  const [query, setQuery] = useState('')
  const [sort, setSort] = useState<TemplateSort>('recommended')
  const [pickedCategory, setPickedCategory] =
    useState<TemplateCategoryFilter>('all')

  const opened =
    STUDIO_TEMPLATES.find((template) => template.id === search.template) ?? null
  const tab: StudioTemplateKind = search.tab ?? opened?.kind ?? 'image'
  const categories = visibleTemplateCategories(STUDIO_TEMPLATES, tab)
  // A category picked in another tab may not be listed in this one.
  const category =
    pickedCategory !== 'all' && categories.includes(pickedCategory)
      ? pickedCategory
      : 'all'
  const templates = sortTemplates(
    filterTemplates(STUDIO_TEMPLATES, {
      kind: tab,
      category,
      query,
      translate: (key) => t(key),
    }),
    sort
  )
  const categoryOptions: { value: TemplateCategoryFilter; label: string }[] = [
    { value: 'all', label: t('All') },
    ...STUDIO_TEMPLATE_CATEGORIES.filter((item) =>
      categories.includes(item.value)
    ).map((item) => ({ value: item.value, label: t(item.label) })),
  ]

  return (
    <div className='mx-auto flex w-full max-w-7xl flex-col gap-4 p-4 sm:p-6'>
      <StudioPageHeader section='templates' title={t('Templates')} />
      <div className='relative'>
        <Search
          aria-hidden='true'
          className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2'
        />
        <Input
          type='search'
          className='pl-8'
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          placeholder={t('Search templates')}
          aria-label={t('Search templates')}
        />
      </div>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <Tabs
          className='max-w-full min-w-0'
          value={tab}
          onValueChange={(value) =>
            void navigate({
              search: (prev) => ({
                ...prev,
                tab: value as StudioTemplateKind,
              }),
            })
          }
        >
          <TabsList className='max-w-full justify-start overflow-x-auto'>
            <TabsTrigger value='image'>{t('Image templates')}</TabsTrigger>
            <TabsTrigger value='video'>{t('Video templates')}</TabsTrigger>
            <TabsTrigger value='canvas'>{t('Canvas templates')}</TabsTrigger>
          </TabsList>
        </Tabs>
        <ChoiceChips
          label={t('Sort')}
          value={sort}
          onChange={setSort}
          options={[
            { value: 'recommended', label: t('Recommended') },
            { value: 'newest', label: t('Newest') },
          ]}
        />
      </div>
      <ChoiceChips
        label={t('Category')}
        value={category}
        onChange={setPickedCategory}
        options={categoryOptions}
      />
      {templates.length === 0 ? (
        <EmptyState
          icon={LayoutTemplate}
          title={t('No templates found')}
          description={t('Try another keyword or category.')}
        />
      ) : (
        <ul className='grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5'>
          {templates.map((template) => (
            <li key={template.id} className='min-w-0'>
              <TemplateCard
                template={template}
                onOpen={(item) =>
                  void navigate({
                    search: (prev) => ({ ...prev, template: item.id }),
                  })
                }
              />
            </li>
          ))}
        </ul>
      )}
      <TemplateDetailDialog
        template={opened}
        onClose={() =>
          void navigate({
            search: (prev) => ({ ...prev, template: undefined }),
          })
        }
      />
    </div>
  )
}
