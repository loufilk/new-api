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
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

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
import {
  NativeSelect,
  NativeSelectOptGroup,
  NativeSelectOption,
} from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'

import { SettingsSwitchField } from '../components/settings-form-layout'
import type { Announcement } from '../content/announcements'
import type { GroupNoticeLevel, GroupsData } from './api'
import {
  announcementListFull,
  alternativeGroups,
  ANNOUNCEMENT_TYPE,
  defaultAlternative,
  groupName,
  incidentAnnouncement,
  incidentMessage,
  isPublicGroup,
  openAnnouncement,
} from './group-incident'
import { useGroupStatusChange } from './use-group-status-change'

const LEVELS: { value: GroupNoticeLevel; label: string }[] = [
  { value: 'degraded', label: 'Unstable' },
  { value: 'down', label: 'Not working' },
  { value: 'info', label: 'For information' },
]

function toLocalInput(seconds: number | undefined): string {
  if (!seconds) return ''
  const date = new Date(seconds * 1000)
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60_000)
  return local.toISOString().slice(0, 16)
}

// Check when the administrator submits, even if the dialog has been open
// since before the selected time. Missing and expired have different meanings.
function noticeEnd(value: string): number | null | undefined {
  if (!value) return undefined
  const end = Math.floor(Date.parse(value) / 1000)
  return end > Date.now() / 1000 ? end : null
}

/**
 * Everything to do when a group breaks, in one window: what customers read
 * when they choose the group, what to use instead, and the announcement.
 */
export function GroupIncidentDialog(props: {
  data: GroupsData
  /** Unset when the problem is reported from the toolbar. */
  name?: string
  announcements: Announcement[]
  onClose: () => void
}) {
  const { t } = useTranslation()
  const id = useId()
  const [name, setName] = useState(props.name ?? '')
  const group = props.data.groups.find((item) => item.name === name)
  const notice = props.data.notices?.[name]
  const announced = openAnnouncement(props.announcements, name)

  const [level, setLevel] = useState<GroupNoticeLevel>(notice?.level ?? 'down')
  // Texts and the suggested group follow the choices above them until edited.
  const [ownMessage, setOwnMessage] = useState(notice?.message)
  const [ownAlternative, setOwnAlternative] = useState(
    notice && (notice.suggest_group ?? '')
  )
  const [ownAnnouncement, setOwnAnnouncement] = useState<string>()
  const [announce, setAnnounce] = useState(!notice || announced !== undefined)
  const [endsAt, setEndsAt] = useState(toLocalInput(notice?.ends_at))
  const [expiredEnd, setExpiredEnd] = useState(false)

  const message = ownMessage ?? incidentMessage(t, level, group)
  const alternative = ownAlternative ?? defaultAlternative(props.data, group)
  const announcement =
    ownAnnouncement ??
    incidentAnnouncement(
      t,
      message,
      props.data.groups.find((item) => item.name === alternative)
    )
  const canAnnounce = group === undefined || isPublicGroup(group)
  const publishes = announce && canAnnounce
  const { usable, others } = alternativeGroups(props.data, group)

  const save = useGroupStatusChange(
    props.onClose,
    props.data.notice_announcement ? props.data.revision : undefined
  )
  const full = publishes && announcementListFull(props.announcements, name)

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
            {props.name && group
              ? t('Problem with {{group}}', { group: groupName(group) })
              : t('Report a problem')}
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
            if (!group || full || save.isPending || !message.trim()) return
            if (publishes && !announcement.trim()) return
            const end = noticeEnd(endsAt)
            if (end === null) {
              setExpiredEnd(true)
              return
            }
            save.mutate({
              notice: {
                group: group.name,
                level,
                message: message.trim(),
                ...(alternative && { suggest_group: alternative }),
                ...(end !== undefined && { ends_at: end }),
              },
              announcement: publishes
                ? {
                    group: group.name,
                    content: announcement.trim(),
                    type: ANNOUNCEMENT_TYPE[level],
                  }
                : undefined,
            })
          }}
        >
          {!props.name && (
            <div className='grid gap-1.5'>
              <Label htmlFor={`${id}-group`}>{t('Group')}</Label>
              <NativeSelect
                id={`${id}-group`}
                className='w-full'
                required
                value={name}
                disabled={save.isPending}
                onChange={(event) => {
                  // Never reuse a previous audience's draft or suggested route.
                  setName(event.target.value)
                  setOwnMessage(undefined)
                  setOwnAlternative(undefined)
                  setOwnAnnouncement(undefined)
                  setEndsAt('')
                  setExpiredEnd(false)
                  setAnnounce(true)
                }}
              >
                <NativeSelectOption value='' disabled>
                  {t('Choose a group')}
                </NativeSelectOption>
                {props.data.groups
                  .filter((item) => !props.data.notices?.[item.name])
                  .map((item) => (
                    <NativeSelectOption key={item.name} value={item.name}>
                      {groupName(item)}
                    </NativeSelectOption>
                  ))}
              </NativeSelect>
            </div>
          )}
          <div className='grid gap-1.5'>
            <Label id={`${id}-level`}>{t('Status')}</Label>
            <ToggleGroup
              aria-labelledby={`${id}-level`}
              variant='outline'
              value={[level]}
              onValueChange={(value: string[]) => {
                if (value[0]) setLevel(value[0] as GroupNoticeLevel)
              }}
            >
              {LEVELS.map((item) => (
                <ToggleGroupItem key={item.value} value={item.value}>
                  {t(item.label)}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          </div>
          <div className='grid gap-4 sm:grid-cols-2'>
            <div className='grid gap-1.5'>
              <Label htmlFor={`${id}-alternative`}>
                {t('Suggest another group')}
              </Label>
              <NativeSelect
                id={`${id}-alternative`}
                className='w-full'
                value={alternative}
                onChange={(event) => setOwnAlternative(event.target.value)}
              >
                <NativeSelectOption value=''>{t('None')}</NativeSelectOption>
                <NativeSelectOptGroup label={t('Working')}>
                  {usable.map((item) => (
                    <NativeSelectOption key={item.name} value={item.name}>
                      {groupName(item)}
                    </NativeSelectOption>
                  ))}
                </NativeSelectOptGroup>
                {others.length > 0 && (
                  <NativeSelectOptGroup
                    label={t('Not working or not open to everyone')}
                  >
                    {others.map((item) => (
                      <NativeSelectOption key={item.name} value={item.name}>
                        {groupName(item)}
                      </NativeSelectOption>
                    ))}
                  </NativeSelectOptGroup>
                )}
              </NativeSelect>
            </div>
            <div className='grid gap-1.5'>
              <Label htmlFor={`${id}-ends`}>
                {t('Remove automatically at (optional)')}
              </Label>
              <Input
                id={`${id}-ends`}
                type='datetime-local'
                value={endsAt}
                aria-invalid={expiredEnd}
                aria-describedby={expiredEnd ? `${id}-end-error` : undefined}
                onChange={(event) => {
                  setEndsAt(event.target.value)
                  setExpiredEnd(false)
                }}
              />
              {expiredEnd && (
                <p
                  id={`${id}-end-error`}
                  role='alert'
                  className='text-destructive text-sm'
                >
                  {t('Expiration time cannot be earlier than current time')}
                </p>
              )}
            </div>
          </div>
          <div className='grid gap-1.5'>
            <Label htmlFor={`${id}-message`}>{t('What customers read')}</Label>
            <Textarea
              id={`${id}-message`}
              rows={2}
              maxLength={240}
              required
              value={message}
              onChange={(event) => setOwnMessage(event.target.value)}
            />
          </div>
          <SettingsSwitchField
            controlId={`${id}-announce`}
            label={
              announced
                ? t('Also update the announcement')
                : t('Also publish an announcement')
            }
            description={
              canAnnounce
                ? undefined
                : t(
                    'Announcements reach everyone, and this group is not open to everyone.'
                  )
            }
            checked={publishes}
            disabled={!canAnnounce}
            onCheckedChange={setAnnounce}
          />
          {publishes && (
            <div className='grid gap-1.5'>
              <Label htmlFor={`${id}-announcement`}>
                {t('Announcement text')}
              </Label>
              <Textarea
                id={`${id}-announcement`}
                rows={3}
                maxLength={10000}
                required
                value={announcement}
                onChange={(event) => setOwnAnnouncement(event.target.value)}
              />
            </div>
          )}
          {full && (
            <p role='alert' className='text-destructive text-sm'>
              {t('Announcements cannot exceed 100 entries')}
            </p>
          )}
        </form>
        <DialogFooter>
          <Button
            type='button'
            variant='outline'
            disabled={save.isPending}
            onClick={props.onClose}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form={id}
            disabled={
              save.isPending ||
              full ||
              !group ||
              !message.trim() ||
              (publishes && !announcement.trim())
            }
          >
            {publishes ? t('Save and publish') : t('Save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
