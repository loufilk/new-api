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
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Field, FieldError, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import { renameSystemGroups } from '../api'
import { deleteGroup, refreshGroups, type GroupsData } from './api'
import { groupIdProblem } from './group-form'

export function GroupRenameDialog(props: {
  name: string
  takenIds: string[]
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const client = useQueryClient()
  const [target, setTarget] = useState(props.name)
  // A lost response may hide a finished rename. Repeating the same request ID
  // returns the stored receipt instead of renaming a second time.
  const requestIds = useRef(new Map<string, string>())
  const problem =
    target === props.name ? null : groupIdProblem(target, props.takenIds, t)
  const rename = useMutation({
    mutationFn: async () => {
      const requestId =
        requestIds.current.get(target) ?? globalThis.crypto.randomUUID()
      requestIds.current.set(target, requestId)
      const response = await renameSystemGroups({
        renames: [{ from: props.name, to: target }],
        options: {},
        expected: {},
        request_id: requestId,
      })
      if (!response.success || !response.data) throw createServerError(response)
      return response.data
    },
    onSuccess: async (result) => {
      const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
      toast.success(
        t(
          'Groups renamed: {{tokens}} API keys, {{users}} users and {{channels}} channels updated.',
          {
            tokens: formatNumber(result.tokens, locale),
            users: formatNumber(result.users, locale),
            channels: formatNumber(result.channels, locale),
          }
        )
      )
      await refreshGroups(client)
      props.onClose()
    },
    onError: (error) =>
      handleServerError(error, t('Failed to change the group ID.')),
  })
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => !open && !rename.isPending && props.onClose()}
      title={t('Change group ID')}
      desc={t(
        'API keys, accounts, channels and plans using this group are updated together. Key strings, balances and past logs do not change.'
      )}
      confirmText={rename.isPending ? t('Saving...') : t('Change group ID')}
      disabled={target === props.name || problem !== null}
      isLoading={rename.isPending}
      handleConfirm={() => rename.mutate()}
    >
      <Field data-invalid={problem !== null}>
        <FieldLabel htmlFor='group-new-id'>{t('Group ID')}</FieldLabel>
        <Input
          id='group-new-id'
          value={target}
          maxLength={64}
          autoComplete='off'
          aria-invalid={problem !== null}
          onChange={(event) => setTarget(event.target.value)}
        />
        {problem && <FieldError>{problem}</FieldError>}
      </Field>
    </ConfirmDialog>
  )
}

export function GroupDeleteDialog(props: {
  name: string
  data: GroupsData
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const client = useQueryClient()
  const group = props.data.groups.find(({ name }) => name === props.name)
  const usage = props.data.usage?.[props.name]
  const blockers = [
    [t('Users'), usage?.users],
    [t('API Keys'), usage?.keys],
    [t('Channels'), usage?.channels],
    [t('Personal rates'), usage?.personal_rates],
  ].filter((entry): entry is [string, number] => Boolean(entry[1]))
  const remove = useMutation({
    mutationFn: () => deleteGroup(props.name, props.data.revision),
    onSuccess: async () => {
      toast.success(t('Group deleted.'))
      await refreshGroups(client)
      props.onClose()
    },
    onError: async (error) => {
      handleServerError(error, t('Failed to delete the group.'))
      await refreshGroups(client)
    },
  })
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => !open && !remove.isPending && props.onClose()}
      title={t('Delete {{group}}?', { group: group?.label || props.name })}
      desc={
        blockers.length > 0
          ? t('This group is still in use. Move these to another group first.')
          : t(
              'Its rate, display and access settings are deleted, and special rules that name it are removed.'
            )
      }
      confirmText={t('Delete')}
      destructive
      disabled={blockers.length > 0}
      isLoading={remove.isPending}
      handleConfirm={() => remove.mutate()}
    >
      {blockers.length > 0 && (
        <ul className='divide-y rounded-lg border text-sm'>
          {blockers.map(([label, count]) => (
            <li key={label} className='flex justify-between px-3 py-2'>
              <span>{label}</span>
              <span className='tabular-nums'>
                {formatNumber(count, locale)}
              </span>
            </li>
          ))}
        </ul>
      )}
    </ConfirmDialog>
  )
}
