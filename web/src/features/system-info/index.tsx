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
import { getRouteApi, useNavigate } from '@tanstack/react-router'
import { lazy, Suspense } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { SystemInstancesPanel } from './components/system-instances-panel'
import { SystemTasksPanel } from './components/system-tasks-panel'

const SpeedBillingPanel = lazy(() =>
  import('@/features/system-settings/billing/speed-billing').then((module) => ({
    default: module.SpeedBillingPanel,
  }))
)

const route = getRouteApi('/_authenticated/system-info/')

export function SystemInfo() {
  const { t } = useTranslation()
  const navigate = useNavigate({ from: '/system-info/' })
  const { tab } = route.useSearch()

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        <span className='inline-flex min-w-0 items-center gap-2'>
          <span className='truncate'>{t('System Info')}</span>
          <Badge variant='outline' className='shrink-0'>
            Root
          </Badge>
        </span>
      </SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <Tabs
          value={tab ?? 'instances'}
          onValueChange={(value: string) =>
            void navigate({
              search: value === 'speed-billing' ? { tab: value } : {},
            })
          }
          className='gap-4'
        >
          <TabsList>
            <TabsTrigger value='instances'>
              {t('Instances and tasks')}
            </TabsTrigger>
            <TabsTrigger value='speed-billing'>
              {t('Speed billing status')}
            </TabsTrigger>
          </TabsList>
          <TabsContent value='instances' className='space-y-4'>
            <SystemInstancesPanel />
            <SystemTasksPanel />
          </TabsContent>
          <TabsContent value='speed-billing'>
            <Suspense fallback={<LoadingState />}>
              <SpeedBillingPanel />
            </Suspense>
          </TabsContent>
        </Tabs>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
