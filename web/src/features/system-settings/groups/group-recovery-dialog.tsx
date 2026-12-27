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
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'

import { SettingsSwitchField } from '../components/settings-form-layout'
import type { Announcement } from '../content/announcements'
import type { GroupSettings } from './api'
import {
  announcementListFull,
  groupName,
  isPublicGroup,
  openAnnouncement,
} from './group-incident'
import { useGroupStatusChange } from './use-group-status-change'

/** Ends a problem: removes the notice and tells everyone who read about it. */
export function GroupRecoveryDialog(props: {
  group: GroupSettings
  revision?: number
  announcements: Announcement[]
  onClose: () => void
}) {
  const { t } = useTranslation()
  const id = useId()
  const announced = openAnnouncement(props.announcements, props.group.name)
  const canAnnounce = isPublicGroup(props.group)
  const [announce, setAnnounce] = useState(announced !== undefined)
  const [content, setContent] = useState(() => {
    const recovered = t('{{group}} is working normally again.', {
      group: groupName(props.group),
    })
    return announced
      ? `${recovered}\n\n${t('Earlier announcement: {{content}}', { content: announced.content })}`
      : recovered
  })
  const publishes = announce && canAnnounce
  const save = useGroupStatusChange(props.onClose, props.revision)
  const full =
    publishes && announcementListFull(props.announcements, props.group.name)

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
            {t('{{group}} is back to normal?', {
              group: groupName(props.group),
            })}
          </DialogTitle>
          <DialogDescription>
            {t('Customers no longer see the notice about this group.')}
          </DialogDescription>
        </DialogHeader>
        <form
          id={id}
          className='grid gap-4'
          onSubmit={(event) => {
            event.preventDefault()
            if (full) return
            save.mutate({
              notice: { group: props.group.name, level: 'info', message: '' },
              announcement: publishes
                ? {
                    group: props.group.name,
                    content: content.trim(),
                    type: 'success',
                  }
                : undefined,
            })
          }}
        >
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
                rows={5}
                maxLength={10000}
                required
                value={content}
                onChange={(event) => setContent(event.target.value)}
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
            disabled={save.isPending || full || (publishes && !content.trim())}
          >
            {t('Back to normal')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
