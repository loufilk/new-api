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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { getRouteApi, useLocation, useRouter } from '@tanstack/react-router'
import {
  useCallback,
  useLayoutEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  useRef,
} from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DataTablePage, useDataTable } from '@/components/data-table'
import { Alert, AlertDescription } from '@/components/ui/alert'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { useAdminListState } from '@/features/admin-list-error'
import { useMediaQuery } from '@/hooks'
import { useTableUrlState } from '@/hooks/use-table-url-state'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorStatus,
  requireServerSuccess,
} from '@/lib/server-error-message'

import { deleteDeployment, listDeployments, searchDeployments } from '../api'
import { getDeploymentStatusOptions } from '../constants'
import {
  deploymentListKey,
  deploymentListPrefix,
  deploymentOwnerIsCurrent,
  newDeploymentReadScope,
  readOwnedDeployment,
  useDeploymentOwner,
  writeOwnedDeployment,
  type DeploymentReadScope,
} from '../lib/deployment-session'
import type { Deployment } from '../types'
import { useDeploymentsColumns } from './deployments-columns'
import { ExtendDeploymentDialog } from './dialogs/extend-deployment-dialog'
import { RenameDeploymentDialog } from './dialogs/rename-deployment-dialog'
import { UpdateConfigDialog } from './dialogs/update-config-dialog'
import { ViewDetailsDialog } from './dialogs/view-details-dialog'
import { ViewLogsDialog } from './dialogs/view-logs-dialog'

const route = getRouteApi('/_authenticated/model-management/$section')

type DeploymentCommand = {
  kind: 'update' | 'extend' | 'rename' | 'delete' | 'details' | 'logs'
  row: Deployment
  snapshot: object
  scope: DeploymentReadScope
  locationHref: string
}

export function DeploymentsTable() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const isMobile = useMediaQuery('(max-width: 640px)')

  // URL state (use dedicated keys so it won't collide with metadata table)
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
    pagination: {
      pageKey: 'dPage',
      pageSizeKey: 'dPageSize',
      defaultPage: 1,
      defaultPageSize: isMobile ? 8 : 10,
    },
    globalFilter: { enabled: true, key: 'dFilter' },
    columnFilters: [
      { columnId: 'status', searchKey: 'dStatus', type: 'array' },
    ],
  })

  const keyword = globalFilter ?? ''
  const statusFilter =
    (columnFilters.find((f) => f.id === 'status')?.value as string[]) || []
  const activeStatus =
    statusFilter.length > 0 && !statusFilter.includes('all')
      ? statusFilter[0]
      : undefined

  const router = useRouter()
  const locationHref = useLocation({ select: (location) => location.href })
  const owner = useDeploymentOwner()
  const [command, setCommand] = useState<DeploymentCommand | null>(null)
  const activeRef = useRef<DeploymentCommand | null>(null)
  const deleteInFlight = useRef<DeploymentCommand | null>(null)
  const [deleting, setDeleting] = useState<DeploymentCommand | null>(null)
  const listKey = deploymentListKey(owner, {
    keyword,
    status: activeStatus,
    p: pagination.pageIndex + 1,
    page_size: pagination.pageSize,
  })

  const listQuery = useQuery({
    meta: { errorToast: false, redirectOnInternalServerError: false },
    queryKey: listKey,
    enabled: owner !== null,
    gcTime: 30_000,
    queryFn: ({ signal }) =>
      readOwnedDeployment(
        owner,
        async (ownedSignal) => {
          const paging = {
            status: activeStatus,
            p: pagination.pageIndex + 1,
            page_size: pagination.pageSize,
          }
          return requireServerSuccess(
            keyword.trim()
              ? await searchDeployments({ ...paging, keyword }, ownedSignal)
              : await listDeployments(paging, ownedSignal)
          )
        },
        signal
      ),
  })
  const { data, isLoading, isFetching, error } = useAdminListState(
    listQuery,
    'response'
  )

  const deployments = data?.data?.items || []
  const totalCount = data?.data?.total || 0

  // A query state object identifies one resolution of one list key. React
  // Query replaces it on fetch, invalidation and success, even if identical
  // rows are structurally shared. Watch it while a command is open.
  const readSnapshot = () => queryClient.getQueryState(listKey)
  const subscribe = useCallback(
    (notify: () => void) => {
      if (!command) return () => {}
      return queryClient.getQueryCache().subscribe(notify)
    },
    [command, queryClient]
  )
  const snapshot = useSyncExternalStore(subscribe, readSnapshot, readSnapshot)
  const ready =
    !isLoading &&
    snapshot?.status === 'success' &&
    snapshot.fetchStatus === 'idle' &&
    !snapshot.isInvalidated &&
    snapshot.data === data &&
    snapshot.dataUpdatedAt === listQuery.dataUpdatedAt
  const active =
    ready &&
    command &&
    command.scope.owner === owner &&
    command.locationHref === locationHref &&
    command.snapshot === snapshot &&
    deployments.includes(command.row)
      ? command
      : null
  // A filter round-trip or retry must never reopen a retired confirmation.
  if (command && !active) setCommand(null)
  useLayoutEffect(() => {
    activeRef.current = active
    return () => {
      activeRef.current = null
    }
  }, [active])

  function openCommand(kind: DeploymentCommand['kind'], id: Deployment['id']) {
    if (
      !ready ||
      !snapshot ||
      owner === null ||
      !deploymentOwnerIsCurrent(owner) ||
      router.latestLocation.href !== locationHref ||
      readSnapshot() !== snapshot
    )
      return
    const row = deployments.find((item) => item.id === id)
    if (row)
      setCommand({
        kind,
        row,
        snapshot,
        locationHref,
        scope: newDeploymentReadScope(owner),
      })
  }

  function onCommandOpenChange(open: boolean) {
    if (open || !active || activeRef.current !== active) return
    activeRef.current = null
    setCommand(null)
  }

  function canDispatch(id: Deployment['id']) {
    return (
      !!active &&
      activeRef.current === active &&
      active.row.id === id &&
      deploymentOwnerIsCurrent(active.scope.owner) &&
      router.latestLocation.href === active.locationHref &&
      readSnapshot() === active.snapshot
    )
  }

  function reportCommandError(
    id: Deployment['id'],
    error: unknown,
    label: string
  ) {
    if (!active || !canDispatch(id)) return
    if (getServerErrorStatus(error) === 401) {
      // The command is retired. Only the read may refresh authentication.
      // A new write requires a new selection and confirmation.
      onCommandOpenChange(false)
      toast.error(t('Unauthorized'), {
        description: t('Refresh the list and try again.'),
      })
      void queryClient.invalidateQueries({
        queryKey: deploymentListPrefix(active.scope.owner),
      })
      return
    }
    handleServerError(error, label)
  }

  const deleteTarget = active?.kind === 'delete' ? active.row : null
  const isDeleting = !!active && deleting === active
  const handleDelete = async () => {
    if (
      !active ||
      !deleteTarget ||
      deleteInFlight.current === active ||
      !canDispatch(deleteTarget.id)
    )
      return
    deleteInFlight.current = active
    setDeleting(active)
    try {
      const res = await writeOwnedDeployment(
        active.scope,
        () => canDispatch(deleteTarget.id),
        (config) => deleteDeployment(deleteTarget.id, config)
      )
      if (!canDispatch(deleteTarget.id)) return
      if (res?.success) {
        toast.success(t('Deleted successfully'))
        queryClient.invalidateQueries({
          queryKey: deploymentListPrefix(active.scope.owner),
        })
      } else {
        handleServerError(res, t('Delete failed'))
      }
    } catch (err) {
      reportCommandError(deleteTarget.id, err, t('Delete failed'))
    } finally {
      if (deleteInFlight.current === active) deleteInFlight.current = null
      if (deploymentOwnerIsCurrent(active.scope.owner)) {
        setDeleting((pending) => (pending === active ? null : pending))
        onCommandOpenChange(false)
      }
    }
  }

  const columns = useDeploymentsColumns({
    onViewLogs: (id) => openCommand('logs', id),
    onViewDetails: (id) => openCommand('details', id),
    onUpdateConfig: (id) => openCommand('update', id),
    onExtend: (id) => openCommand('extend', id),
    onRename: (id) => openCommand('rename', id),
    onDelete: (deployment) => openCommand('delete', deployment.id),
  })

  const { table } = useDataTable({
    data: deployments,
    columns,
    totalCount,
    columnFilters,
    pagination,
    globalFilter,
    onColumnFiltersChange,
    onPaginationChange,
    onGlobalFilterChange,
    manualPagination: true,
    manualFiltering: true,
    withSortedRowModel: false,
    ensurePageInRange,
  })

  const statusFilterOptions = useMemo(() => {
    return [...getDeploymentStatusOptions(t)].map((opt) => ({
      label: opt.label,
      value: opt.value,
    }))
  }, [t])

  if (owner === null)
    return (
      <Alert variant='destructive'>
        <AlertDescription>{t('Permission denied')}</AlertDescription>
      </Alert>
    )
  if (error) return error

  return (
    <>
      <DataTablePage
        table={table}
        columns={columns}
        isLoading={isLoading}
        isFetching={isFetching}
        emptyTitle={t('No Deployments Found')}
        emptyDescription={t(
          'No deployments available. Create one to get started.'
        )}
        skeletonKeyPrefix='deployment-skeleton'
        applyHeaderSize
        toolbarProps={{
          searchPlaceholder: t('Search deployments...'),
          searchDebounceMs: 500,
          filters: [
            {
              columnId: 'status',
              title: t('Status'),
              options: statusFilterOptions,
              singleSelect: true,
            },
          ],
        }}
      />

      {active?.kind === 'logs' && (
        <ViewLogsDialog
          key={active.scope.generation}
          open
          scope={active.scope}
          deploymentId={active.row.id}
          onOpenChange={onCommandOpenChange}
        />
      )}
      {active?.kind === 'details' && (
        <ViewDetailsDialog
          key={active.scope.generation}
          open
          scope={active.scope}
          deploymentId={active.row.id}
          onOpenChange={onCommandOpenChange}
        />
      )}
      {active?.kind === 'update' && (
        <UpdateConfigDialog
          key={active.scope.generation}
          scope={active.scope}
          open
          deploymentId={active.row.id}
          onOpenChange={onCommandOpenChange}
          canDispatch={canDispatch}
          reportCommandError={reportCommandError}
        />
      )}
      {active?.kind === 'extend' && (
        <ExtendDeploymentDialog
          key={active.scope.generation}
          scope={active.scope}
          open
          deploymentId={active.row.id}
          onOpenChange={onCommandOpenChange}
          canDispatch={canDispatch}
          reportCommandError={reportCommandError}
        />
      )}
      {active?.kind === 'rename' && (
        <RenameDeploymentDialog
          key={active.scope.generation}
          scope={active.scope}
          open
          deploymentId={active.row.id}
          currentName={
            active.row.container_name ||
            active.row.deployment_name ||
            active.row.name ||
            ''
          }
          onOpenChange={onCommandOpenChange}
          canDispatch={canDispatch}
          reportCommandError={reportCommandError}
        />
      )}
      {deleteTarget && (
        <AlertDialog open onOpenChange={onCommandOpenChange}>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>{t('Confirm delete')}</AlertDialogTitle>
              <AlertDialogDescription>
                {t(
                  'Are you sure you want to delete deployment "{{name}}"? This action cannot be undone.',
                  {
                    name:
                      deleteTarget?.container_name ||
                      deleteTarget?.deployment_name ||
                      deleteTarget?.id,
                  }
                )}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel disabled={isDeleting}>
                {t('Cancel')}
              </AlertDialogCancel>
              <AlertDialogAction
                onClick={handleDelete}
                disabled={isDeleting}
                variant='destructive'
              >
                {isDeleting ? t('Deleting...') : t('Delete')}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      )}
    </>
  )
}
