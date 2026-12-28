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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import {
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
  SideDrawerSection,
  SideDrawerSectionHeader,
} from '@/components/drawer-layout'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { AccountPicker, type AccountChoice } from './account-picker'
import {
  groupAccessDenied,
  isGroupConflict,
  refreshGroups,
  saveAccountChanges,
  saveAccountGrants,
  saveAccountRate,
  useAccountGroups,
  useGroupAccounts,
  type GroupAccount,
  type GroupsData,
} from './api'
import { normalizePersonalRatio } from './personal-ratio'

/**
 * One tag per group. The table keeps plain text on a single line, so a user
 * with many groups would push the Edit buttons out of view.
 */
function GroupTags(props: { tags: { group: string; text: string }[] }) {
  return (
    <span className='flex flex-wrap gap-1 empty:hidden'>
      {props.tags.map(({ group, text }) => (
        <span
          key={group}
          className='bg-muted rounded-md px-2 py-0.5 [overflow-wrap:anywhere]'
        >
          {text}
        </span>
      ))}
    </span>
  )
}

export function GroupAccounts(props: { data: GroupsData }) {
  const { t } = useTranslation()
  const query = useGroupAccounts()
  const [adding, setAdding] = useState(false)
  const [account, setAccount] = useState<AccountChoice>()
  const names = new Map(
    props.data.groups.map((group) => [group.name, group.label || group.name])
  )

  if (query.isPending) return <LoadingState />
  // Retain the mounted editor on a transient background refresh failure.
  // A revoked session must not continue to display an account's details.
  if (!query.data || groupAccessDenied(query.error)) {
    return (
      <ErrorState
        description={getServerErrorMessage(query.error)}
        onRetry={() => void query.refetch()}
      />
    )
  }
  const { accounts, truncated, personal_rates_enabled } = query.data

  const grantTags = (row: GroupAccount) =>
    row.grants.map((group) => ({ group, text: names.get(group) ?? group }))
  const rateTags = (row: GroupAccount) =>
    Object.entries(row.rates).map(([group, rate]) => ({
      group,
      text: `${names.get(group) ?? group} ${rate}×`,
    }))
  const columns: StaticDataTableColumn<GroupAccount>[] = [
    {
      id: 'account',
      header: t('User'),
      className: 'sm:w-48',
      cellClassName: 'whitespace-normal',
      cell: (row) => (
        <span className='block min-w-0'>
          <span className='block font-medium break-all'>{row.username}</span>
          <span className='text-muted-foreground text-xs'>#{row.user_id}</span>
          {/* Phones have no room for the two columns, so they go here. */}
          <span className='text-muted-foreground mt-1 block space-y-1 text-xs sm:hidden'>
            <GroupTags tags={grantTags(row)} />
            <GroupTags tags={rateTags(row)} />
          </span>
        </span>
      ),
    },
    {
      id: 'grants',
      header: t('Authorized groups'),
      className: 'hidden sm:table-cell',
      cellClassName: 'hidden whitespace-normal sm:table-cell',
      cell: (row) =>
        row.grants.length > 0 ? <GroupTags tags={grantTags(row)} /> : '-',
    },
    {
      id: 'rates',
      header: t('Personal rates'),
      className: 'hidden sm:table-cell',
      cellClassName: 'hidden whitespace-normal tabular-nums sm:table-cell',
      cell: (row) => {
        const tags = rateTags(row)
        return tags.length > 0 ? <GroupTags tags={tags} /> : '-'
      },
    },
    {
      id: 'actions',
      header: <span className='sr-only'>{t('Actions')}</span>,
      className: 'w-20',
      cell: (row) => (
        <Button
          variant='outline'
          size='sm'
          aria-label={t('Edit {{name}}', { name: row.username })}
          onClick={() =>
            setAccount({ id: row.user_id, username: row.username })
          }
        >
          {t('Edit')}
        </Button>
      ),
    },
  ]

  return (
    <div className='space-y-4'>
      {query.isError && (
        <ErrorState
          description={getServerErrorMessage(query.error)}
          onRetry={() => void query.refetch()}
        />
      )}
      {!personal_rates_enabled && (
        <Alert>
          <AlertDescription>
            {t(
              'Personal rates are switched off on this server. They are saved but not charged until USER_GROUP_PRICING_ENABLED=true is set.'
            )}
          </AlertDescription>
        </Alert>
      )}
      <div className='flex flex-wrap items-start justify-between gap-2'>
        <p className='text-muted-foreground max-w-prose text-sm'>
          {t(
            'Accounts with their own rate, or allowed into a group that others cannot see.'
          )}
        </p>
        <Button variant='outline' onClick={() => setAdding(!adding)}>
          {t('Add User')}
        </Button>
      </div>
      {adding && (
        <div className='max-w-sm'>
          <AccountPicker
            excluded={[]}
            onPick={(choice) => {
              setAdding(false)
              setAccount(choice)
            }}
          />
        </div>
      )}
      <StaticDataTable
        tableProps={{ 'aria-label': t('Account exceptions') }}
        columns={columns}
        data={accounts}
        getRowKey={(row) => row.user_id}
        emptyContent={
          <EmptyState
            className='min-h-40'
            title={t('No account has special group settings.')}
          />
        }
      />
      {truncated && (
        <p className='text-muted-foreground text-xs'>
          {t(
            'Only the first 1,000 accounts are listed. Search to open others.'
          )}
        </p>
      )}
      {account && (
        <AccountDrawer
          key={account.id}
          atomic={query.data.atomic_account_updates === true}
          account={account}
          data={props.data}
          onClose={() => setAccount(undefined)}
        />
      )}
    </div>
  )
}

function AccountDrawer(props: {
  atomic: boolean
  account: AccountChoice
  data: GroupsData
  onClose: () => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const query = useAccountGroups(props.account.id)
  const [grantEdits, setGrantEdits] = useState(new Map<string, boolean>())
  const [draftRates, setDraftRates] = useState<Record<string, string>>({})
  const [notice, setNotice] = useState('')
  const [discarding, setDiscarding] = useState(false)

  const saved = groupAccessDenied(query.error) ? undefined : query.data
  // The API replaces the entire list. Reapply only the checkboxes this
  // administrator changed to the grants belonging to the latest revision.
  const grants = new Set(saved?.grants.groups)
  let grantsChanged = false
  for (const [name, checked] of grantEdits) {
    if (grants.has(name) === checked) continue
    grantsChanged = true
    if (checked) grants.add(name)
    else grants.delete(name)
  }
  const rules = new Map(
    saved?.rates.rules.map(({ group, ratio }) => [group, String(ratio)])
  )
  const inherited = new Map(
    saved?.rates.available_groups.map((item) => [
      item.group,
      item.inherited_ratio,
    ])
  )
  const restricted = props.data.groups.filter(
    ({ access }) => access === 'granted'
  )
  // Rules of groups this account cannot use stay listed, so they can be removed.
  const priced = props.data.groups.filter(
    ({ name, access }) =>
      rules.has(name) ||
      (access === 'granted' ? grants.has(name) : inherited.has(name))
  )
  const rateChanges = Object.entries(draftRates).filter(
    ([group, value]) =>
      priced.some((item) => item.name === group) &&
      value.trim() !== (rules.get(group) ?? '')
  )
  const valid = rateChanges.every(
    ([, value]) => value.trim() === '' || normalizePersonalRatio(value) !== null
  )
  const edited = grantsChanged || rateChanges.length > 0

  const save = useMutation({
    mutationFn: async () => {
      if (!saved) throw new Error(t('Failed to save the account.'))
      if (props.atomic) {
        await saveAccountChanges(props.account.id, {
          revision: saved.grants.revision,
          ...(grantsChanged ? { groups: [...grants] } : {}),
          pricing_revision: saved.rates.revision,
          rates: rateChanges.map(([group, value]) => ({
            group,
            ratio: normalizePersonalRatio(value),
          })),
        })
        return
      }
      // Older gateways do not advertise the batch endpoint. Never fall back
      // after a failed batch: its commit status may be unknown.
      if (grantsChanged) {
        await saveAccountGrants(props.account.id, {
          revision: saved.grants.revision,
          groups: [...grants],
        })
        // A subsequent rate write may fail. Do not replay accepted grants
        // against a newer revision when retrying that rate.
        setGrantEdits(new Map())
      }
      let revision = saved.rates.revision
      for (const [group, value] of rateChanges) {
        // Each rate is audited on its own and carries the previous revision.
        // oxlint-disable-next-line no-await-in-loop
        revision = await saveAccountRate({
          user_id: props.account.id,
          group,
          ratio: normalizePersonalRatio(value),
          expected_revision: revision,
        })
      }
    },
    onSuccess: async () => {
      await refreshGroups(client)
      toast.success(t('Account saved.'))
      props.onClose()
    },
    onError: async (error) => {
      // Edits that did reach the server disappear from the draft comparison
      // after this read, so saving again sends only the remaining ones.
      await refreshGroups(client)
      if (isGroupConflict(error)) {
        setNotice(
          t(
            'This account changed while you were editing. The latest values are loaded and your own edits are kept. Check them and save again.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to save the account.'))
    },
  })

  const close = () => {
    if (save.isPending) return
    if (edited) setDiscarding(true)
    else props.onClose()
  }

  return (
    <Sheet open onOpenChange={(open) => !open && close()}>
      <SheetContent className={sideDrawerContentClassName('sm:max-w-[560px]')}>
        <SheetHeader className={sideDrawerHeaderClassName('pe-12 sm:pe-12')}>
          <SheetTitle>{props.account.username}</SheetTitle>
          <SheetDescription>#{props.account.id}</SheetDescription>
        </SheetHeader>
        <div className={sideDrawerFormClassName()}>
          {query.isPending && <LoadingState />}
          {query.isError && (
            <ErrorState
              description={getServerErrorMessage(query.error)}
              onRetry={() => void query.refetch()}
            />
          )}
          {notice && (
            <Alert>
              <AlertDescription>{notice}</AlertDescription>
            </Alert>
          )}
          {saved && restricted.length > 0 && (
            <SideDrawerSection>
              <SideDrawerSectionHeader
                title={t('Authorized groups')}
                description={t(
                  'Removing one makes this account’s API keys in that group fail with error 403.'
                )}
              />
              <div className='space-y-2'>
                {restricted.map((group) => (
                  <label
                    key={group.name}
                    className='flex cursor-pointer items-center gap-2 text-sm'
                  >
                    <Checkbox
                      checked={grants.has(group.name)}
                      disabled={save.isPending || query.isFetching}
                      onCheckedChange={(checked) => {
                        const next = new Map(grantEdits)
                        if (
                          checked === saved.grants.groups.includes(group.name)
                        ) {
                          next.delete(group.name)
                        } else {
                          next.set(group.name, checked)
                        }
                        setGrantEdits(next)
                        if (!checked && !rules.has(group.name)) {
                          // A newly drafted rate disappears with the grant.
                          // Persisted inactive rules stay visible and editable.
                          const remaining = { ...draftRates }
                          delete remaining[group.name]
                          setDraftRates(remaining)
                        }
                      }}
                    />
                    {group.label || group.name}
                  </label>
                ))}
              </div>
            </SideDrawerSection>
          )}
          {saved && (
            <SideDrawerSection>
              <SideDrawerSectionHeader
                title={t('Personal rates')}
                description={t(
                  'Replaces the group’s rate for this account only. Leave empty to use the normal rate.'
                )}
              />
              <ul className='divide-y'>
                {priced.map((group) => {
                  const value =
                    draftRates[group.name] ?? rules.get(group.name) ?? ''
                  const invalid =
                    value.trim() !== '' &&
                    normalizePersonalRatio(value) === null
                  const label = group.label || group.name
                  return (
                    <li
                      key={group.name}
                      className='flex items-center justify-between gap-4 py-2'
                    >
                      <span className='min-w-0 truncate text-sm'>{label}</span>
                      <Input
                        className='w-32 shrink-0'
                        inputMode='decimal'
                        disabled={save.isPending}
                        value={value}
                        placeholder={`${inherited.get(group.name) ?? group.ratio}×`}
                        aria-label={t('Personal rate for {{group}}', {
                          group: label,
                        })}
                        aria-invalid={invalid}
                        onChange={(event) =>
                          setDraftRates({
                            ...draftRates,
                            [group.name]: event.target.value,
                          })
                        }
                      />
                    </li>
                  )
                })}
              </ul>
              {!valid && (
                <p role='alert' className='text-destructive text-sm'>
                  {t(
                    'Enter a number from 0 to 10000 with up to eight decimal places.'
                  )}
                </p>
              )}
            </SideDrawerSection>
          )}
        </div>
        <SheetFooter className={sideDrawerFooterClassName()}>
          <Button variant='outline' disabled={save.isPending} onClick={close}>
            {t('Cancel')}
          </Button>
          <Button
            disabled={
              !saved ||
              !edited ||
              !valid ||
              query.isError ||
              query.isFetching ||
              save.isPending
            }
            onClick={() => {
              setNotice('')
              save.mutate()
            }}
          >
            {save.isPending ? t('Saving...') : t('Save')}
          </Button>
        </SheetFooter>
      </SheetContent>
      <ConfirmDialog
        open={discarding}
        onOpenChange={setDiscarding}
        title={t('Discard your changes?')}
        desc={t('You have unsaved changes')}
        confirmText={t('Discard')}
        destructive
        handleConfirm={props.onClose}
      />
    </Sheet>
  )
}
