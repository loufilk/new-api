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
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import { handleServerError } from '@/lib/handle-server-error'

import {
  refreshGroups,
  saveGroupNotice,
  type GroupNotice,
  type GroupNoticeLevel,
  type GroupSettings,
} from './api'

function toLocalInput(seconds: number | undefined): string {
  if (!seconds) return ''
  const date = new Date(seconds * 1000)
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60_000)
  return local.toISOString().slice(0, 16)
}

type GroupNoticeDialogProps = {
  group: GroupSettings
  groups: GroupSettings[]
  notice: GroupNotice | undefined
  onClose: () => void
}

export function GroupNoticeDialog(props: GroupNoticeDialogProps) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const id = useId()
  const [level, setLevel] = useState<GroupNoticeLevel>(
    props.notice?.level ?? 'degraded'
  )
  const [message, setMessage] = useState(props.notice?.message ?? '')
  const [alternative, setAlternative] = useState(
    props.notice?.suggest_group ?? ''
  )
  const [endsAt, setEndsAt] = useState(toLocalInput(props.notice?.ends_at))
  const name = props.group.label || props.group.name

  const save = useMutation({
    mutationFn: (text: string) =>
      saveGroupNotice({
        group: props.group.name,
        level,
        message: text,
        ...(alternative && { suggest_group: alternative }),
        ...(endsAt && {
          ends_at: Math.floor(new Date(endsAt).getTime() / 1000),
        }),
      }),
    onSuccess: async (_, text) => {
      await refreshGroups(client)
      toast.success(text ? t('Notice saved.') : t('Notice removed.'))
      props.onClose()
    },
    onError: (error) =>
      handleServerError(error, t('Failed to save the group.')),
  })

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !save.isPending) props.onClose()
      }}
    >
      <DialogContent className='sm:max-w-lg'>
        <DialogHeader>
          <DialogTitle>
            {t('Notice for {{group}}', { group: name })}
          </DialogTitle>
          <DialogDescription>
            {t(
              'Customers see it when they choose a group. It does not switch the group off.'
            )}
          </DialogDescription>
        </DialogHeader>
        <form
          id={id}
          className='grid gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            save.mutate(message.trim())
          }}
        >
          <div className='grid gap-1.5'>
            <Label htmlFor={`${id}-message`}>{t('What customers read')}</Label>
            <Textarea
              id={`${id}-message`}
              rows={3}
              maxLength={240}
              value={message}
              placeholder={t(
                'Upstream maintenance. We will update this notice when it is back.'
              )}
              onChange={(event) => setMessage(event.target.value)}
            />
          </div>
          <div className='grid gap-4 sm:grid-cols-2'>
            <div className='grid gap-1.5'>
              <Label htmlFor={`${id}-level`}>{t('Status')}</Label>
              <NativeSelect
                id={`${id}-level`}
                className='w-full'
                value={level}
                onChange={(event) =>
                  setLevel(event.target.value as GroupNoticeLevel)
                }
              >
                <NativeSelectOption value='info'>
                  {t('For information')}
                </NativeSelectOption>
                <NativeSelectOption value='degraded'>
                  {t('Unstable')}
                </NativeSelectOption>
                <NativeSelectOption value='down'>
                  {t('Not working')}
                </NativeSelectOption>
              </NativeSelect>
            </div>
            <div className='grid gap-1.5'>
              <Label htmlFor={`${id}-alternative`}>
                {t('Suggest another group')}
              </Label>
              <NativeSelect
                id={`${id}-alternative`}
                className='w-full'
                value={alternative}
                onChange={(event) => setAlternative(event.target.value)}
              >
                <NativeSelectOption value=''>{t('None')}</NativeSelectOption>
                {props.groups
                  .filter((group) => group.name !== props.group.name)
                  .map((group) => (
                    <NativeSelectOption key={group.name} value={group.name}>
                      {group.label || group.name}
                    </NativeSelectOption>
                  ))}
              </NativeSelect>
            </div>
          </div>
          <div className='grid gap-1.5'>
            <Label htmlFor={`${id}-ends`}>
              {t('Remove automatically at (optional)')}
            </Label>
            <Input
              id={`${id}-ends`}
              type='datetime-local'
              value={endsAt}
              onChange={(event) => setEndsAt(event.target.value)}
            />
          </div>
        </form>
        <DialogFooter>
          {props.notice && (
            <Button
              type='button'
              variant='ghost'
              className='text-destructive sm:me-auto'
              disabled={save.isPending}
              onClick={() => save.mutate('')}
            >
              {t('Remove notice')}
            </Button>
          )}
          <Button
            type='submit'
            form={id}
            disabled={save.isPending || !message.trim()}
          >
            {t('Save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
