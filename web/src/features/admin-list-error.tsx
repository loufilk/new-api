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
import type { UseQueryResult } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'

type Shape = 'page' | 'response' | 'rows'

function validList(value: unknown, shape: Shape): boolean {
  if (shape === 'rows') return Array.isArray(value)
  if (!value || typeof value !== 'object') return false
  if (shape === 'response') {
    return (
      'success' in value &&
      value.success === true &&
      'data' in value &&
      validList(value.data, 'page')
    )
  }
  return (
    'items' in value &&
    Array.isArray(value.items) &&
    'total' in value &&
    typeof value.total === 'number' &&
    Number.isInteger(value.total) &&
    value.total >= 0
  )
}

// Keep query keys, filters and pagination intact. Never pass another page's
// placeholder rows or a failed refresh's previous selection to row actions.
export function useAdminListState<T>(
  query: UseQueryResult<T, unknown>,
  shape: Shape
) {
  const { t } = useTranslation()
  const valid = !query.isPlaceholderData && validList(query.data, shape)
  const failed =
    query.isError ||
    query.isPaused ||
    (query.isSuccess && !query.isPlaceholderData && !valid)
  const current = query.isSuccess && valid && !failed && !query.isFetching
  const cached = failed && valid && query.dataUpdatedAt > 0
  const error = failed ? (
    <Alert variant='destructive'>
      <AlertTitle>
        {query.isPaused
          ? t('Unavailable')
          : cached
            ? t('Refresh failed')
            : t('Failed to load')}
      </AlertTitle>
      <AlertDescription className='flex flex-wrap items-center gap-2'>
        {cached && (
          <span>
            {t('Cached')} · {t('Last updated')}:{' '}
            {new Date(query.dataUpdatedAt).toLocaleString()}
          </span>
        )}
        <Button
          type='button'
          size='sm'
          variant='outline'
          disabled={query.isFetching}
          aria-busy={query.isFetching}
          onClick={() => void query.refetch({ cancelRefetch: false })}
        >
          {query.isFetching ? t('Refreshing...') : t('Retry')}
        </Button>
      </AlertDescription>
    </Alert>
  ) : null
  return {
    data: current ? query.data : undefined,
    isLoading: !current,
    isFetching: query.isFetching,
    refetch: query.refetch,
    failed,
    error,
  }
}
