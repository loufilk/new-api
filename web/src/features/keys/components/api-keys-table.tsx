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
import { getRouteApi } from '@tanstack/react-router'
import { Database } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DISABLED_ROW_DESKTOP,
  DISABLED_ROW_MOBILE,
  DataTablePage,
  useDebouncedColumnFilter,
  useDataTable,
} from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { StatusBadge } from '@/components/status-badge'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from '@/components/ui/empty'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { useTableUrlState } from '@/hooks/use-table-url-state'
import {
  flexRender,
  type ColumnFiltersState,
  type Table as TanstackTable,
} from '@/lib/console-table'
import { createServerError } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import { getApiKeys, searchApiKeys } from '../api'
import {
  API_KEY_STATUS,
  API_KEY_STATUS_OPTIONS,
  API_KEY_STATUSES,
  ERROR_MESSAGES,
} from '../constants'
import type { ApiKey } from '../types'
import { ApiKeyQuotaCell } from './api-key-quota-cell'
import { ApiKeyActivityCell } from './api-key-timestamp-cell'
import {
  ApiKeyCell,
  ModelLimitsCell,
  IpRestrictionsCell,
} from './api-keys-cells'
import { useApiKeysColumns } from './api-keys-columns'
import { useApiKeys } from './api-keys-provider'
import { DataTableBulkActions } from './data-table-bulk-actions'
import { DataTableRowActions } from './data-table-row-actions'

const route = getRouteApi('/_authenticated/keys/')
const API_KEYS_COLUMN_VISIBILITY_STORAGE_KEY = 'api-keys:column-visibility'
const API_KEYS_MOBILE_SKELETON_IDS = Array.from(
  { length: 5 },
  (_, index) => `api-key-mobile-skeleton-${index + 1}`
)

function isDisabledApiKeyRow(apiKey: ApiKey) {
  return (apiKey.effective_status ?? apiKey.status) !== API_KEY_STATUS.ENABLED
}

function ApiKeysMobileSkeleton() {
  return (
    <div className='min-w-0 space-y-3'>
      {API_KEYS_MOBILE_SKELETON_IDS.map((id) => (
        <div
          key={id}
          className='border-border/60 bg-card space-y-2 rounded-xl border p-3.5'
        >
          <div className='flex items-center justify-between'>
            <Skeleton className='h-4 w-32' />
            <Skeleton className='h-5 w-16 rounded-md' />
          </div>
          <div className='flex items-center justify-between gap-3'>
            <Skeleton className='h-7 w-44' />
            <Skeleton className='h-8 w-16' />
          </div>
          <Skeleton className='h-3 w-28' />
        </div>
      ))}
    </div>
  )
}

function ApiKeysMobileList({
  table,
  isLoading,
  now,
}: {
  table: TanstackTable<ApiKey>
  isLoading: boolean
  now: number
}) {
  const { t } = useTranslation()
  const rows = table.getRowModel().rows
  const visibleColumns = new Set(
    table.getVisibleLeafColumns().map(({ id }) => id)
  )
  const showGroup = visibleColumns.has('group')
  const showQuota = visibleColumns.has('quota')
  const showModels = visibleColumns.has('model_limits')
  const showIPs = visibleColumns.has('allow_ips')
  const showActivity = visibleColumns.has('activity_time')
  const showExpiry = visibleColumns.has('expired_time')

  if (isLoading) return <ApiKeysMobileSkeleton />

  if (!rows.length) {
    return (
      <div className='rounded-lg border p-8'>
        <Empty className='border-none p-0'>
          <EmptyHeader>
            <EmptyMedia variant='icon'>
              <Database className='size-6' />
            </EmptyMedia>
            <EmptyTitle>{t('No API Keys Found')}</EmptyTitle>
            <EmptyDescription>
              {t(
                'No API keys available. Create your first API key to get started.'
              )}
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      </div>
    )
  }

  return (
    <div className='min-w-0 space-y-3'>
      <div className='bg-background sticky top-0 z-10 space-y-2'>
        <label className='flex min-h-9 w-fit items-center gap-2 px-3 text-sm'>
          <Checkbox
            checked={table.getIsAllPageRowsSelected()}
            indeterminate={
              table.getIsSomePageRowsSelected() &&
              !table.getIsAllPageRowsSelected()
            }
            onCheckedChange={(value) =>
              table.toggleAllPageRowsSelected(!!value)
            }
          />
          {t('Select all')}
        </label>
        <DataTableBulkActions table={table} placement='inline' />
      </div>
      {rows.map((row) => {
        const apiKey = row.original
        const statusConfig =
          API_KEY_STATUSES[apiKey.effective_status ?? apiKey.status]
        const visibleCells = row.getVisibleCells()
        const groupCell = visibleCells.find(
          (cell) => cell.column.id === 'group'
        )
        const expiryCell = visibleCells.find(
          (cell) => cell.column.id === 'expired_time'
        )

        return (
          <div
            key={row.id}
            className={cn(
              'border-border/60 bg-card min-w-0 space-y-2 rounded-2xl border p-4 text-xs leading-4',
              isDisabledApiKeyRow(apiKey) && DISABLED_ROW_MOBILE
            )}
          >
            <div className='flex items-start gap-3'>
              <Checkbox
                checked={row.getIsSelected()}
                onCheckedChange={(value) => row.toggleSelected(!!value)}
                aria-label={`${t('Select row')}: ${apiKey.name}`}
                className='mt-0.5'
              />
              {visibleColumns.has('name') && (
                <div className='min-w-0 flex-1 text-sm leading-5 font-semibold break-words'>
                  {apiKey.name}
                </div>
              )}
              {visibleColumns.has('status') && statusConfig && (
                <StatusBadge
                  label={t(statusConfig.label)}
                  variant={statusConfig.variant}
                  copyable={false}
                  className='ms-auto shrink-0 px-0 text-xs font-normal'
                />
              )}
            </div>

            <div className='flex min-w-0 items-center justify-end gap-2'>
              {visibleColumns.has('key') && (
                <div className='min-w-0 flex-1 [&_button:first-child]:max-w-full [&_button:first-child]:min-w-0 [&_button:first-child]:shrink [&_button:first-child]:truncate [&_button:first-child]:px-0'>
                  <ApiKeyCell apiKey={apiKey} />
                </div>
              )}
              <DataTableRowActions row={row} />
            </div>

            {(showGroup || showQuota) && (
              <div className='min-w-0 space-y-3 py-1'>
                {groupCell && (
                  <div className='min-w-0'>
                    {flexRender(
                      groupCell.column.columnDef.cell,
                      groupCell.getContext()
                    )}
                  </div>
                )}
                {showQuota && (
                  <ApiKeyQuotaCell apiKey={apiKey} now={now} variant='card' />
                )}
              </div>
            )}

            {(showModels || showIPs) && (
              <div className='flex flex-wrap items-center gap-x-5 gap-y-1'>
                {showModels && (
                  <ModelLimitsCell apiKey={apiKey} detailsTrigger='click' />
                )}
                {showIPs && (
                  <IpRestrictionsCell apiKey={apiKey} detailsTrigger='click' />
                )}
              </div>
            )}

            {(showActivity || showExpiry) && (
              <div
                className={cn(
                  'grid items-start gap-3 border-t pt-2',
                  showActivity && showExpiry && 'grid-cols-3'
                )}
              >
                {showActivity && (
                  <div className={cn('min-w-0', showExpiry && 'col-span-2')}>
                    <ApiKeyActivityCell
                      apiKey={apiKey}
                      now={now}
                      layout='columns'
                    />
                  </div>
                )}
                {expiryCell && (
                  <div className='min-w-0 space-y-1 [&_[data-slot=status-badge]]:text-xs [&_[data-slot=status-badge]]:font-normal'>
                    <div className='text-muted-foreground'>{t('Expires')}</div>
                    {flexRender(
                      expiryCell.column.columnDef.cell,
                      expiryCell.getContext()
                    )}
                  </div>
                )}
              </div>
            )}
          </div>
        )
      })}
    </div>
  )
}

export function ApiKeysTable() {
  const { t } = useTranslation()
  const { refreshTrigger } = useApiKeys()
  const [now, setNow] = useState(() => Date.now())
  const [tokenFilters, setTokenFilters] = useState<ColumnFiltersState>([])
  const columns = useApiKeysColumns(now)

  useEffect(() => {
    const intervalId = window.setInterval(() => {
      setNow(Date.now())
    }, 30_000)

    return () => window.clearInterval(intervalId)
  }, [])

  const {
    globalFilter,
    onGlobalFilterChange,
    columnFilters,
    onColumnFiltersChange,
    pagination,
    onPaginationChange,
    ensurePageInRange,
  } = useTableUrlState({
    search: route.useSearch(),
    navigate: route.useNavigate(),
    pagination: { defaultPage: 1, defaultPageSize: 20 },
    globalFilter: { enabled: true, key: 'filter' },
    columnFilters: [{ columnId: 'status', searchKey: 'status', type: 'array' }],
  })

  const {
    value: tokenFilter,
    inputValue: tokenFilterInput,
    setInputValue: setTokenFilterInput,
    resetInput: resetTokenFilterInput,
  } = useDebouncedColumnFilter({
    columnFilters: tokenFilters,
    columnId: '_tokenSearch',
    onColumnFiltersChange: (updater) => {
      setTokenFilters(updater)
      onPaginationChange((previous) => ({ ...previous, pageIndex: 0 }))
    },
  })
  const shouldSearch = Boolean(globalFilter?.trim() || tokenFilter.trim())
  const statusFilter = columnFilters.find(
    (filter) => filter.id === 'status'
  )?.value
  const statuses = Array.isArray(statusFilter) ? statusFilter.map(Number) : []

  // Fetch data with React Query
  // eslint-disable-next-line @tanstack/query/exhaustive-deps
  const { data, isLoading, isFetching, isError, refetch } = useQuery({
    queryKey: [
      'keys',
      pagination.pageIndex + 1,
      pagination.pageSize,
      globalFilter,
      tokenFilter,
      statuses,
      refreshTrigger,
    ],
    queryFn: async () => {
      const result = shouldSearch
        ? await searchApiKeys({
            keyword: globalFilter,
            token: tokenFilter,
            p: pagination.pageIndex + 1,
            size: pagination.pageSize,
            status: statuses,
          })
        : await getApiKeys({
            p: pagination.pageIndex + 1,
            size: pagination.pageSize,
            status: statuses,
          })

      if (!result.success) {
        throw createServerError(
          result,
          t(
            shouldSearch
              ? ERROR_MESSAGES.SEARCH_FAILED
              : ERROR_MESSAGES.LOAD_FAILED
          )
        )
      }

      return {
        items: result.data?.items || [],
        total: result.data?.total || 0,
      }
    },
    placeholderData: (previousData) => previousData,
  })

  const apiKeys = data?.items || []

  const { table } = useDataTable({
    data: apiKeys,
    columns,
    enableRowSelection: true,
    getRowId: (row) => String(row.id),
    columnFilters,
    columnVisibilityStorageKey: API_KEYS_COLUMN_VISIBILITY_STORAGE_KEY,
    globalFilter,
    pagination,
    globalFilterFn: () => true,
    onPaginationChange,
    onGlobalFilterChange,
    onColumnFiltersChange,
    manualPagination: true,
    manualFiltering: true,
    totalCount: data?.total || 0,
    ensurePageInRange,
  })

  // Selection is page-local. Query changes must never transfer checkmarks to
  // unrelated credentials; stable ids additionally protect background reordering.
  const selectionScope = JSON.stringify([
    pagination.pageIndex,
    pagination.pageSize,
    globalFilter,
    tokenFilter,
    statuses,
  ])
  // The v9 React view changes on every selected-state/option update. Depend
  // only on the stable table action so selecting a row is not itself a reset.
  const resetSelection = table.resetRowSelection
  useEffect(() => {
    resetSelection()
  }, [selectionScope, resetSelection])

  const columnVisibility = table.state.columnVisibility
  useEffect(() => {
    // Restore the dates hidden by the previous default when adopting the combined time column.
    if (
      columnVisibility.activity_time === undefined &&
      columnVisibility.created_time === false &&
      columnVisibility.accessed_time === false &&
      columnVisibility.expired_time === false
    ) {
      table.setColumnVisibility((previous) => ({
        ...previous,
        activity_time: true,
        expired_time: true,
      }))
    }
  }, [columnVisibility, table])

  if (isError) {
    return (
      <ErrorState
        title={t(
          shouldSearch
            ? ERROR_MESSAGES.SEARCH_FAILED
            : ERROR_MESSAGES.LOAD_FAILED
        )}
        onRetry={() => void refetch()}
      />
    )
  }

  return (
    <DataTablePage
      table={table}
      columns={columns}
      isLoading={isLoading}
      isFetching={isFetching}
      emptyTitle={t('No API Keys Found')}
      emptyDescription={t(
        'No API keys available. Create your first API key to get started.'
      )}
      skeletonKeyPrefix='api-keys-skeleton'
      applyHeaderSize
      toolbarProps={{
        searchPlaceholder: t('Filter by name...'),
        searchDebounceMs: 500,
        hasAdditionalFilters: !!tokenFilterInput,
        onReset: resetTokenFilterInput,
        additionalSearch: (
          <Input
            placeholder={t('Filter by API key...')}
            aria-label={t('Filter by API key...')}
            autoComplete='off'
            spellCheck={false}
            value={tokenFilterInput}
            onChange={(e) => setTokenFilterInput(e.target.value)}
            className='flex-1 basis-32 sm:w-50 sm:flex-none lg:w-60'
          />
        ),
        filters: [
          {
            columnId: 'status',
            title: t('Status'),
            options: API_KEY_STATUS_OPTIONS,
            singleSelect: true,
          },
        ],
      }}
      mobile={
        <ApiKeysMobileList table={table} isLoading={isLoading} now={now} />
      }
      getRowClassName={(row) =>
        isDisabledApiKeyRow(row.original) ? DISABLED_ROW_DESKTOP : undefined
      }
      bulkActions={<DataTableBulkActions table={table} />}
    />
  )
}
