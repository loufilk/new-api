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
import { ImageOff } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { StudioPageHeader } from '../components/page-header'
import { useStudioCatalog } from '../hooks/use-studio-catalog'
import { EditForm } from '../image/components/edit-form'
import { GenerateForm } from '../image/components/generate-form'
import { ImageResults } from '../image/components/results'
import { UpscaleForm } from '../image/components/upscale-form'
import {
  modelsSupporting,
  resolveChoice,
  visibleImageTabs,
} from '../image/lib/modes'
import { useStudioDraftStore, type ImageTab } from '../stores/draft-store'

const TAB_LABELS: Record<ImageTab, string> = {
  generate: 'Generate image',
  edit: 'Edit image',
  upscale: 'Make sharper',
}

function ImageWorkspace() {
  const { t } = useTranslation()
  const catalog = useStudioCatalog()
  const storedTab = useStudioDraftStore((state) => state.image.tab)
  const setImage = useStudioDraftStore((state) => state.setImage)

  if (catalog.isLoading) return <LoadingState />
  if (catalog.isError) {
    return (
      <ErrorState
        title={t('Could not load your models')}
        onRetry={() => void catalog.refetch()}
      />
    )
  }
  const tabs = visibleImageTabs(catalog.imageModels)
  const tab = resolveChoice(storedTab, tabs)
  if (!tab) {
    return (
      <EmptyState
        icon={ImageOff}
        bordered
        title={t('No image models available')}
        description={t(
          'Your account has no image model yet. The studio uses the same models and balance as the main site.'
        )}
      />
    )
  }

  return (
    <>
      <Tabs
        value={tab}
        onValueChange={(value) => setImage({ tab: value as ImageTab })}
      >
        <TabsList className='max-w-full'>
          {tabs.map((item) => (
            <TabsTrigger key={item} value={item} className='px-3'>
              {t(TAB_LABELS[item])}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>
      {tab === 'generate' ? (
        <GenerateForm
          models={modelsSupporting(catalog.imageModels, 'generate')}
        />
      ) : null}
      {tab === 'edit' ? <EditForm models={catalog.imageModels} /> : null}
      {tab === 'upscale' ? (
        <UpscaleForm
          models={modelsSupporting(catalog.imageModels, 'upscale')}
        />
      ) : null}
      <ImageResults
        onExample={
          tabs.includes('generate')
            ? (prompt) => setImage({ tab: 'generate', prompt })
            : undefined
        }
      />
    </>
  )
}

export function StudioImagePage() {
  const { t } = useTranslation()
  return (
    <div className='mx-auto flex w-full max-w-7xl flex-col gap-4 p-4 sm:p-6'>
      <StudioPageHeader section='image' title={t('Image')} />
      <ImageWorkspace />
    </div>
  )
}
