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
import { useQuery } from '@tanstack/react-query'
import { X } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { searchUsers } from '@/features/users/api'
import { useDebounce } from '@/hooks/use-debounce'
import { requireServerSuccess } from '@/lib/server-error-message'

export type AccountChoice = { id: number; username: string }

export function AccountPicker(props: {
  excluded: readonly number[]
  onPick: (account: AccountChoice) => void
}) {
  const { t } = useTranslation()
  const [keyword, setKeyword] = useState('')
  const term = useDebounce(keyword.trim(), 300)
  const search = useQuery({
    queryKey: ['admin-group-account-search', term],
    queryFn: async () =>
      requireServerSuccess(await searchUsers({ keyword: term, page_size: 8 }))
        .data?.items ?? [],
    enabled: term !== '',
  })
  const choices = (search.data ?? []).filter(
    ({ id }) => !props.excluded.includes(id)
  )
  return (
    <div className='space-y-2'>
      <Input
        value={keyword}
        aria-label={t('Username or user ID')}
        placeholder={t('Search by username or user ID to add')}
        onChange={(event) => setKeyword(event.target.value)}
      />
      {term !== '' && search.isSuccess && choices.length === 0 && (
        <p role='status' className='text-muted-foreground text-xs'>
          {t('No users found.')}
        </p>
      )}
      {term !== '' && choices.length > 0 && (
        <ul
          aria-label={t('Search users')}
          className='divide-y overflow-hidden rounded-lg border'
        >
          {choices.map(({ id, username }) => (
            <li key={id}>
              <Button
                type='button'
                variant='ghost'
                className='h-9 w-full justify-between rounded-none px-3 font-normal'
                onClick={() => {
                  props.onPick({ id, username })
                  setKeyword('')
                }}
              >
                <span className='truncate'>{username}</span>
                <span className='text-muted-foreground text-xs'>#{id}</span>
              </Button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

export function AccountChips(props: {
  accounts: readonly AccountChoice[]
  onRemove: (id: number) => void
}) {
  const { t } = useTranslation()
  return (
    <ul
      aria-label={t('Authorized accounts')}
      className='flex flex-wrap gap-1.5'
    >
      {props.accounts.map(({ id, username }) => (
        <li
          key={id}
          className='bg-muted flex max-w-full items-center gap-1 rounded-md py-1 ps-2 pe-1 text-sm'
        >
          <span className='truncate'>{username}</span>
          <span className='text-muted-foreground text-xs'>#{id}</span>
          <Button
            type='button'
            variant='ghost'
            size='icon-xs'
            aria-label={t('Remove {{group}}', { group: username })}
            onClick={() => props.onRemove(id)}
          >
            <X aria-hidden='true' />
          </Button>
        </li>
      ))}
    </ul>
  )
}
