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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { MoreHorizontal, Plus, Search } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from '@/components/ui/input-group'
import { MarketGroupIcon } from '@/features/pricing/components/market-group-icon'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { useSystemOptions } from '../hooks/use-system-options'
import {
  isGroupConflict,
  refreshGroups,
  saveGroupRates,
  useGroupAccounts,
  type GroupAccess,
  type GroupsData,
  type GroupSettings,
} from './api'
import { GroupDeleteDialog, GroupRenameDialog } from './group-dialogs'
import { GroupDrawer } from './group-drawer'
import { isGroupRate } from './group-form'
import { savedAnnouncements } from './group-incident'
import { GroupIncidentDialog } from './group-incident-dialog'
import { GroupProblems } from './group-problems'
import { GroupRecoveryDialog } from './group-recovery-dialog'

type Editor =
  | { kind: 'create' }
  | { kind: 'report' }
  | {
      kind: 'edit' | 'rename' | 'delete' | 'problem' | 'recovery'
      name: string
    }

export function GroupList(props: {
  data: GroupsData
  reload: () => Promise<GroupsData | undefined>
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const client = useQueryClient()
  const accounts = useGroupAccounts()
  const options = useSystemOptions()
  const announcements = savedAnnouncements(options.data?.data)
  const [query, setQuery] = useState('')
  const [editor, setEditor] = useState<Editor>()
  // Rates and revision must come from the same snapshot, even when the
  // query refreshes in the background while someone is typing.
  const [bulk, setBulk] = useState<{
    base: GroupsData
    edits: Record<string, string>
  }>()
  const [conflict, setConflict] = useState<{
    latest: GroupsData
    changed: GroupSettings[]
  }>()
  const rates = bulk?.edits
  const { groups, usage } = bulk?.base ?? props.data

  const baseRates = new Map(groups.map((group) => [group.name, group.ratio]))
  const changes = Object.entries(rates ?? {}).filter(
    ([name, value]) =>
      baseRates.has(name) &&
      (!value.trim() || Number(value) !== baseRates.get(name))
  )
  const validRates = changes.every(
    ([, value]) => value.trim() !== '' && isGroupRate(Number(value))
  )
  const saveRates = useMutation({
    mutationFn: (revision: number) =>
      saveGroupRates({
        revision,
        rates: Object.fromEntries(
          changes.map(([name, value]) => [name, Number(value)])
        ),
      }),
    onSuccess: async () => {
      setBulk(undefined)
      toast.success(t('Rates saved.'))
      await refreshGroups(client)
    },
    onError: async (error) => {
      if (!isGroupConflict(error)) {
        handleServerError(error, t('Failed to save the group.'))
        return
      }
      const latest = await props.reload()
      if (!latest) {
        handleServerError(error, t('Failed to save the group.'))
        return
      }
      const pending = new Map(changes)
      const changed = latest.groups.filter(
        ({ name, ratio }) =>
          pending.has(name) &&
          Number(pending.get(name)) !== ratio &&
          baseRates.get(name) !== ratio
      )
      if (changed.length) {
        setConflict({ latest, changed })
        return
      }
      setBulk({ base: latest, edits: Object.fromEntries(changes) })
      toast.warning(
        t(
          'Another administrator changed the groups. The latest values are loaded and your own edits are kept. Check them and save again.'
        )
      )
    },
  })

  const resolveConflict = (keepMine: boolean) => {
    if (!conflict) return
    const edits = Object.fromEntries(changes)
    if (!keepMine) {
      for (const group of conflict.changed) delete edits[group.name]
    }
    setBulk({ base: conflict.latest, edits })
    setConflict(undefined)
  }

  const accessLabels: Record<GroupAccess, string> = {
    everyone: t('Everyone'),
    granted: t('Authorized accounts only'),
    assigned: t('Not selectable'),
  }
  const term = query.trim().toLowerCase()
  const matching = groups.filter((group) =>
    [group.name, group.label, group.description].some((text) =>
      text.toLowerCase().includes(term)
    )
  )
  const cannotServe = (group: GroupSettings) =>
    Boolean(usage) && !usage?.[group.name]?.enabled_channels
  // Groups that cannot answer any request need attention first.
  const rows = [
    ...matching.filter(cannotServe),
    ...matching.filter((group) => !cannotServe(group)),
  ]
  const notices = props.data.notices
  const counted = (
    group: GroupSettings,
    field: 'users' | 'keys'
  ): string | number =>
    usage ? formatNumber(usage[group.name]?.[field] ?? 0, locale) : '-'

  const columns: StaticDataTableColumn<GroupSettings>[] = [
    {
      id: 'group',
      header: t('Group'),
      cell: (group) => (
        <button
          type='button'
          disabled={rates !== undefined}
          className='focus-visible:ring-ring flex min-w-0 items-center gap-3 rounded-md text-start focus-visible:ring-2 focus-visible:outline-none enabled:cursor-pointer enabled:hover:underline'
          onClick={() => setEditor({ kind: 'edit', name: group.name })}
        >
          <span className='bg-muted flex size-8 shrink-0 items-center justify-center rounded-lg'>
            <MarketGroupIcon meta={group} />
          </span>
          <span className='min-w-0'>
            <span className='block truncate text-sm font-medium'>
              {group.label || group.name}
            </span>
            {group.label && group.label !== group.name && (
              <span className='text-muted-foreground block truncate text-xs'>
                {group.name}
              </span>
            )}
            <span className='text-muted-foreground block truncate text-xs sm:hidden'>
              {accessLabels[group.access]}
            </span>
          </span>
        </button>
      ),
    },
    {
      id: 'ratio',
      header: t('Rate multiplier'),
      className: 'w-24 sm:w-28',
      cell: (group) => {
        if (!rates) {
          return (
            <span className='tabular-nums'>
              {group.ratio === 0 ? t('0× · Free') : `${group.ratio}×`}
            </span>
          )
        }
        const value = Object.hasOwn(rates, group.name)
          ? rates[group.name]
          : String(group.ratio)
        return (
          <Input
            value={value}
            disabled={saveRates.isPending}
            inputMode='decimal'
            aria-label={t('Rate multiplier of {{group}}', {
              group: group.label || group.name,
            })}
            aria-invalid={value.trim() === '' || !isGroupRate(Number(value))}
            onChange={(event) => {
              const next = event.target.value
              setBulk(
                (draft) =>
                  draft && {
                    ...draft,
                    edits: { ...draft.edits, [group.name]: next },
                  }
              )
            }}
          />
        )
      },
    },
    {
      id: 'access',
      header: t('Who can use it'),
      className: 'hidden w-40 sm:table-cell',
      cellClassName: 'hidden sm:table-cell',
      cell: (group) => (
        <span
          className={group.access === 'everyone' ? '' : 'text-foreground/70'}
        >
          {accessLabels[group.access]}
          {group.access === 'granted' && usage && (
            <span className='text-muted-foreground'>
              {' · '}
              {formatNumber(usage[group.name]?.grants ?? 0, locale)}
            </span>
          )}
        </span>
      ),
    },
    {
      id: 'channels',
      header: t('Channels'),
      className: 'hidden w-28 md:table-cell',
      cellClassName: 'hidden md:table-cell',
      cell: (group) => {
        if (!usage) return '-'
        const count = usage[group.name]
        if (!count?.enabled_channels) {
          return (
            <StatusBadge
              variant='warning'
              copyable={false}
              label={t('None enabled')}
            />
          )
        }
        return (
          <span className='tabular-nums'>
            {count.enabled_channels}/{count.channels}
          </span>
        )
      },
    },
    {
      id: 'users',
      header: t('Users'),
      className: 'hidden w-20 lg:table-cell',
      cellClassName: 'hidden tabular-nums lg:table-cell',
      cell: (group) => counted(group, 'users'),
    },
    {
      id: 'keys',
      header: t('API Keys'),
      className: 'hidden w-24 lg:table-cell',
      cellClassName: 'hidden tabular-nums lg:table-cell',
      cell: (group) => counted(group, 'keys'),
    },
    {
      id: 'actions',
      header: <span className='sr-only'>{t('Actions')}</span>,
      className: 'w-12',
      cell: (group) => (
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                variant='ghost'
                size='icon-sm'
                disabled={rates !== undefined}
                aria-label={t('Actions for {{group}}', {
                  group: group.label || group.name,
                })}
              />
            }
          >
            <MoreHorizontal aria-hidden='true' />
          </DropdownMenuTrigger>
          <DropdownMenuContent align='end'>
            <DropdownMenuItem
              onClick={() => setEditor({ kind: 'edit', name: group.name })}
            >
              {t('Edit')}
            </DropdownMenuItem>
            {notices && !notices[group.name] && (
              <DropdownMenuItem
                onClick={() => setEditor({ kind: 'problem', name: group.name })}
              >
                {t('Report a problem')}
              </DropdownMenuItem>
            )}
            {notices?.[group.name] && (
              <>
                <DropdownMenuItem
                  onClick={() =>
                    setEditor({ kind: 'recovery', name: group.name })
                  }
                >
                  {t('Back to normal')}
                </DropdownMenuItem>
                <DropdownMenuItem
                  onClick={() =>
                    setEditor({ kind: 'problem', name: group.name })
                  }
                >
                  {t('Edit notice')}
                </DropdownMenuItem>
              </>
            )}
            {group.name !== 'default' && (
              <>
                <DropdownMenuItem
                  onClick={() =>
                    setEditor({ kind: 'rename', name: group.name })
                  }
                >
                  {t('Change group ID')}
                </DropdownMenuItem>
                <DropdownMenuItem
                  variant='destructive'
                  onClick={() =>
                    setEditor({ kind: 'delete', name: group.name })
                  }
                >
                  {t('Delete')}
                </DropdownMenuItem>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      ),
    },
  ]

  const granted =
    editor?.kind === 'edit'
      ? (accounts.data?.accounts ?? [])
          .filter((account) => account.grants.includes(editor.name))
          .map(({ user_id, username }) => ({ id: user_id, username }))
      : []

  return (
    <div className='space-y-4'>
      <GroupProblems
        data={props.data}
        onEdit={(name) => setEditor({ kind: 'problem', name })}
        onRecover={(name) => setEditor({ kind: 'recovery', name })}
      />
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <InputGroup className='w-full sm:max-w-xs'>
          <InputGroupAddon>
            <Search aria-hidden='true' />
          </InputGroupAddon>
          <InputGroupInput
            value={query}
            aria-label={t('Search groups')}
            placeholder={t('Search groups')}
            onChange={(event) => setQuery(event.target.value)}
          />
        </InputGroup>
        {rates ? (
          <div className='flex gap-2'>
            <Button
              variant='outline'
              disabled={saveRates.isPending}
              onClick={() => setBulk(undefined)}
            >
              {t('Cancel')}
            </Button>
            <Button
              disabled={
                changes.length === 0 || !validRates || saveRates.isPending
              }
              onClick={() => bulk && saveRates.mutate(bulk.base.revision)}
            >
              {t('Save {{count}} rates', { count: changes.length })}
            </Button>
          </div>
        ) : (
          <div className='flex flex-wrap gap-2'>
            <Button
              variant='outline'
              onClick={() => setBulk({ base: props.data, edits: {} })}
            >
              {t('Edit rates')}
            </Button>
            {notices && (
              <Button
                variant='outline'
                onClick={() => setEditor({ kind: 'report' })}
              >
                {t('Report a problem')}
              </Button>
            )}
            <Button onClick={() => setEditor({ kind: 'create' })}>
              <Plus aria-hidden='true' />
              {t('Add group')}
            </Button>
          </div>
        )}
      </div>
      <StaticDataTable
        tableClassName='w-full table-fixed'
        tableProps={{ 'aria-label': t('Groups') }}
        columns={columns}
        data={rows}
        getRowKey={(group) => group.name}
        emptyContent={
          <EmptyState className='min-h-40' title={t('No matching groups')} />
        }
      />
      {(editor?.kind === 'report' || editor?.kind === 'problem') && (
        <GroupIncidentDialog
          data={props.data}
          name={editor.kind === 'problem' ? editor.name : undefined}
          announcements={announcements}
          onClose={() => setEditor(undefined)}
        />
      )}
      {editor?.kind === 'recovery' &&
        groups
          .filter((group) => group.name === editor.name)
          .map((group) => (
            <GroupRecoveryDialog
              key={group.name}
              group={group}
              revision={
                props.data.notice_announcement ? props.data.revision : undefined
              }
              announcements={announcements}
              onClose={() => setEditor(undefined)}
            />
          ))}
      {conflict && (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) resolveConflict(false)
          }}
          title={t('Another administrator changed these rates')}
          desc={
            <ul className='space-y-1'>
              {conflict.changed.map((group) => (
                <li key={group.name}>
                  {t(
                    '{{group}} now costs {{current}}×. Your edit is {{draft}}×.',
                    {
                      group: group.label || group.name,
                      current: group.ratio,
                      draft: rates?.[group.name],
                    }
                  )}
                </li>
              ))}
            </ul>
          }
          cancelBtnText={t('Use latest rates')}
          confirmText={t('Keep my edits')}
          handleConfirm={() => resolveConflict(true)}
        />
      )}
      {editor?.kind === 'create' && (
        <GroupDrawer
          data={props.data}
          accounts={[]}
          reload={props.reload}
          onClose={() => setEditor(undefined)}
        />
      )}
      {editor?.kind === 'edit' && !accounts.isLoading && (
        <GroupDrawer
          key={editor.name}
          name={editor.name}
          data={props.data}
          accounts={granted}
          reload={props.reload}
          onClose={() => setEditor(undefined)}
        />
      )}
      {editor?.kind === 'rename' && (
        <GroupRenameDialog
          name={editor.name}
          takenIds={groups.map(({ name }) => name)}
          onClose={() => setEditor(undefined)}
        />
      )}
      {editor?.kind === 'delete' && (
        <GroupDeleteDialog
          name={editor.name}
          data={props.data}
          onClose={() => setEditor(undefined)}
        />
      )}
    </div>
  )
}
