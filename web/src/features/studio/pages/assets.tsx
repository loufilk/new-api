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
import { ArrowLeft, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

import type { LibraryTab } from '../assets/components/library-toolbar'
import { LibraryView } from '../assets/components/library-view'
import { StorageUsage } from '../assets/components/storage-usage'
import { TrashView } from '../assets/components/trash-view'
import { StudioPageHeader } from '../components/page-header'

/** "资产": works, materials and favourites, with the recycle bin top right. */
export function StudioAssetsPage() {
  const { t } = useTranslation()
  const search = useSearch({ from: '/studio/assets' })
  const navigate = useNavigate({ from: '/studio/assets' })
  const tab = search.tab ?? 'works'
  const open = (next: LibraryTab | 'trash') =>
    void navigate({ search: { tab: next } })

  return (
    <div className='mx-auto flex w-full max-w-7xl flex-col gap-4 p-4 sm:p-6'>
      <StudioPageHeader section='assets' title={t('Assets')}>
        <StorageUsage />
        {tab === 'trash' ? (
          <Button variant='outline' size='sm' onClick={() => open('works')}>
            <ArrowLeft aria-hidden='true' />
            {t('Back to assets')}
          </Button>
        ) : (
          <Button variant='outline' size='sm' onClick={() => open('trash')}>
            <Trash2 aria-hidden='true' />
            {t('Recycle bin')}
          </Button>
        )}
      </StudioPageHeader>
      {tab === 'trash' ? (
        <TrashView />
      ) : (
        <>
          <Tabs
            value={tab}
            onValueChange={(value) => open(value as LibraryTab)}
          >
            <TabsList>
              <TabsTrigger value='works'>{t('Works')}</TabsTrigger>
              <TabsTrigger value='materials'>{t('Materials')}</TabsTrigger>
              <TabsTrigger value='favorites'>{t('Favorites')}</TabsTrigger>
            </TabsList>
          </Tabs>
          <LibraryView key={tab} tab={tab} />
        </>
      )}
    </div>
  )
}
