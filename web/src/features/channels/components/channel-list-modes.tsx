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
import { getRouteApi } from '@tanstack/react-router'
import { X } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  DropdownMenuCheckboxItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
} from '@/components/ui/dropdown-menu'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { useAuthStore } from '@/stores/auth-store'

import type { ChannelSortBy } from '../types'
import { useChannels } from './channels-provider'

const route = getRouteApi('/_authenticated/channels/')

function useTagModeToggle() {
  const { setEnableTagMode } = useChannels()
  return (enabled: boolean) => {
    localStorage.setItem('enable-tag-mode', String(enabled))
    setEnableTagMode(enabled)
  }
}

function ChannelSortMenu() {
  const { t } = useTranslation()
  const navigate = route.useNavigate()
  const { sorting, setSorting } = useChannels()
  const field = (sorting[0]?.id ?? 'priority') as ChannelSortBy
  const desc = sorting[0]?.desc ?? true
  const fields: { value: ChannelSortBy; label: string }[] = [
    { value: 'priority', label: t('Priority') },
    { value: 'id', label: t('ID') },
    { value: 'name', label: t('Name') },
    { value: 'balance', label: t('Balance') },
    { value: 'response_time', label: t('Response') },
    { value: 'test_time', label: t('Last Tested') },
  ]
  const applySort = (id: ChannelSortBy, descending: boolean) => {
    setSorting([{ id, desc: descending }])
    void navigate({
      search: (previous) => ({ ...previous, page: 1 }),
      replace: true,
    })
  }

  return (
    <DropdownMenuSub>
      <DropdownMenuSubTrigger>
        {t('Sort by')}
        <span className='text-muted-foreground ms-auto text-xs'>
          {fields.find((item) => item.value === field)?.label}
        </span>
      </DropdownMenuSubTrigger>
      <DropdownMenuSubContent className='min-w-36'>
        <DropdownMenuRadioGroup
          aria-label={t('Sort channels by')}
          value={field}
          onValueChange={(value) => applySort(value as ChannelSortBy, desc)}
        >
          {fields.map((item) => (
            <DropdownMenuRadioItem key={item.value} value={item.value}>
              {item.label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        <DropdownMenuSeparator />
        <DropdownMenuRadioGroup
          aria-label={t('Order')}
          value={desc ? 'desc' : 'asc'}
          onValueChange={(value) => applySort(field, value === 'desc')}
        >
          <DropdownMenuRadioItem value='desc'>
            {t('Descending')}
          </DropdownMenuRadioItem>
          <DropdownMenuRadioItem value='asc'>
            {t('Ascending')}
          </DropdownMenuRadioItem>
        </DropdownMenuRadioGroup>
      </DropdownMenuSubContent>
    </DropdownMenuSub>
  )
}

export function ChannelListModeItems() {
  const { t } = useTranslation()
  const {
    batchMode,
    setBatchMode,
    enableTagMode,
    reorderEnabled,
    setReorderEnabled,
    sorting,
  } = useChannels()
  const setTagMode = useTagModeToggle()
  const canWrite = hasPermission(
    useAuthStore((state) => state.auth.user),
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.WRITE
  )
  let dragBlocked = ''
  if ((sorting[0]?.id ?? 'priority') !== 'priority') {
    dragBlocked = t('Sort by priority to drag channels')
  } else if (enableTagMode) {
    dragBlocked = t('Disable tag grouping to drag channels')
  } else if (!canWrite) {
    dragBlocked = t('You do not have permission to edit channels')
  }

  return (
    <>
      <ChannelSortMenu />
      <DropdownMenuSeparator />
      <DropdownMenuCheckboxItem
        closeOnClick
        checked={batchMode}
        onCheckedChange={setBatchMode}
      >
        {t('Batch Operations')}
      </DropdownMenuCheckboxItem>
      <DropdownMenuCheckboxItem
        closeOnClick
        checked={reorderEnabled}
        disabled={dragBlocked !== ''}
        onCheckedChange={setReorderEnabled}
      >
        <span className='grid'>
          {t('Drag mode')}
          {dragBlocked && (
            <span className='text-muted-foreground text-xs'>{dragBlocked}</span>
          )}
        </span>
      </DropdownMenuCheckboxItem>
      <DropdownMenuCheckboxItem
        closeOnClick
        checked={enableTagMode}
        onCheckedChange={setTagMode}
      >
        {t('Tag Mode')}
      </DropdownMenuCheckboxItem>
    </>
  )
}

export function ChannelActiveModes() {
  const { t } = useTranslation()
  const { batchMode, setBatchMode, enableTagMode } = useChannels()
  const setTagMode = useTagModeToggle()
  const modes = [
    {
      name: t('Batch Operations'),
      active: batchMode,
      exit: () => setBatchMode(false),
    },
    {
      name: t('Tag Mode'),
      active: enableTagMode,
      exit: () => setTagMode(false),
    },
  ]

  return modes
    .filter((mode) => mode.active)
    .map((mode) => (
      <Button
        key={mode.name}
        type='button'
        variant='outline'
        className='border-primary/30 bg-primary/10 text-primary hover:bg-primary/15 hover:text-primary'
        aria-label={t('Exit {{mode}}', { mode: mode.name })}
        onClick={mode.exit}
      >
        {mode.name}
        <X aria-hidden />
      </Button>
    ))
}
