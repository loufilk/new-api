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
import { Check, Copy, Trash2 } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { DataTableBulkActions as BulkActionsToolbar } from '@/components/data-table'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import type { AdminTableSelection } from '@/features/admin-table-selection'
import type { Table } from '@/lib/console-table'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorStatus } from '@/lib/server-error-message'

import { deleteRedemptions } from '../api'
import type { Redemption } from '../types'

type DataTableBulkActionsProps = {
  table: Table<Redemption>
  selection: AdminTableSelection
}

export function DataTableBulkActions(props: DataTableBulkActionsProps) {
  const { t } = useTranslation()
  const [copied, setCopied] = useState(false)
  const copying = useRef(false)
  const copyReset = useRef<number | undefined>(undefined)
  useEffect(() => {
    return () => window.clearTimeout(copyReset.current)
  }, [])
  const [deleteTargets, setDeleteTargets] = useState<Redemption[] | null>(null)
  const selectedRows = props.table.getFilteredSelectedRowModel().rows
  const [isPending, setIsPending] = useState(false)
  const pending = useRef(false)
  const deleteSelected = async () => {
    if (
      !deleteTargets?.length ||
      pending.current ||
      !props.selection.isCurrent()
    )
      return
    const ids = deleteTargets.map((code) => code.id)
    pending.current = true
    setIsPending(true)
    try {
      const count = await props.selection.run((config) =>
        deleteRedemptions(ids, config)
      )
      if (props.selection.isCurrent()) {
        toast.success(
          t('Successfully deleted {{count}} redemption codes', { count })
        )
        props.table.resetRowSelection()
      }
      props.selection.invalidateOwnedLists(['redemptions'], 1)
    } catch (error) {
      if (!props.selection.isCurrent()) return
      if (getServerErrorStatus(error) === 401) {
        props.table.resetRowSelection()
        toast.error(t('Unauthorized'), {
          description: t('Refresh the list and try again.'),
        })
        props.selection.invalidateOwnedLists(['redemptions'], 1)
      } else handleServerError(error)
    } finally {
      pending.current = false
      if (props.selection.isCurrent()) setIsPending(false)
    }
  }
  const contentToCopy = useMemo(
    () =>
      selectedRows
        .map((row) => `${row.original.name}\t${row.original.key}`)
        .join('\n'),
    [selectedRows]
  )
  const copySelected = async () => {
    const selection = props.selection
    if (!contentToCopy || copying.current || !selection.isCurrent()) return
    copying.current = true
    try {
      const clipboard = navigator.clipboard
      const writeText = clipboard?.writeText
      if (!selection.isCurrent()) return
      if (typeof writeText !== 'function')
        throw new Error('Clipboard unavailable')
      // Exactly one browser write per fresh gesture. A denied or canceled write
      // must never fall back to another clipboard operation.
      await writeText.call(clipboard, contentToCopy)
      if (!selection.isCurrent()) return
      setCopied(true)
      window.clearTimeout(copyReset.current)
      copyReset.current = window.setTimeout(() => {
        if (selection.isCurrent()) setCopied(false)
      }, 2000)
    } catch {
      if (selection.isCurrent()) {
        setCopied(false)
        toast.error(t('Failed to copy to clipboard'))
      }
    } finally {
      copying.current = false
    }
  }

  return (
    <>
      <BulkActionsToolbar table={props.table} entityName={t('redemption code')}>
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                type='button'
                variant='outline'
                size='icon'
                className='size-8'
                aria-label={copied ? t('Copied') : t('Copy selected codes')}
                onClick={() => void copySelected()}
              >
                {copied ? (
                  <Check className='text-success' aria-hidden />
                ) : (
                  <Copy aria-hidden />
                )}
              </Button>
            }
          />
          <TooltipContent>
            {copied ? t('Codes copied!') : t('Copy selected codes')}
          </TooltipContent>
        </Tooltip>
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                variant='destructive'
                size='icon'
                className='size-8'
                aria-label={t('Delete selected redemption codes')}
                disabled={isPending}
                onClick={() =>
                  props.selection.isCurrent() &&
                  setDeleteTargets(selectedRows.map((row) => row.original))
                }
              />
            }
          >
            <Trash2 aria-hidden='true' />
          </TooltipTrigger>
          <TooltipContent>
            {t('Delete selected redemption codes')}
          </TooltipContent>
        </Tooltip>
      </BulkActionsToolbar>
      <ConfirmDialog
        destructive
        open={deleteTargets !== null}
        onOpenChange={(open) => {
          if (!open && !isPending) setDeleteTargets(null)
        }}
        title={t('Delete {{count}} redemption codes?', {
          count: deleteTargets?.length ?? 0,
        })}
        desc={t('This action cannot be undone.')}
        confirmText={t('Delete')}
        disabled={!deleteTargets?.length}
        isLoading={isPending}
        handleConfirm={() => void deleteSelected()}
      />
    </>
  )
}
