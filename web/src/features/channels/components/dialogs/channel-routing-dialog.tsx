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
import { useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

import { FIELD_DESCRIPTIONS } from '../../constants'
import { handleUpdateRouting, isTagAggregateRow } from '../../lib'
import type { Channel } from '../../types'
import { useChannels } from '../channels-provider'

type ChannelRoutingDialogProps = {
  channel: Channel
  onClose: () => void
}

export function ChannelRoutingDialog(props: ChannelRoutingDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { sensitiveVisible } = useChannels()
  const isTag = isTagAggregateRow(props.channel)
  // Channels of one tag may differ, which leaves the shared value empty.
  const fallback = isTag ? '' : 0
  const [priority, setPriority] = useState(
    String(props.channel.priority ?? fallback)
  )
  const [weight, setWeight] = useState(String(props.channel.weight ?? fallback))
  const [saving, setSaving] = useState(false)

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault()
    const changes: { priority?: number; weight?: number } = {}
    if (priority !== '' && Number(priority) !== props.channel.priority) {
      changes.priority = Number(priority)
    }
    if (weight !== '' && Number(weight) !== props.channel.weight) {
      changes.weight = Number(weight)
    }
    if (Object.keys(changes).length === 0) {
      props.onClose()
      return
    }
    setSaving(true)
    const saved = await handleUpdateRouting(props.channel, changes, queryClient)
    setSaving(false)
    if (saved) props.onClose()
  }

  const name = sensitiveVisible ? props.channel.name : '••••'

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Priority and weight')}
      description={
        isTag ? (
          <>
            {t('Edit all channels with tag:')}
            <strong>{name}</strong>
          </>
        ) : (
          name
        )
      }
      contentClassName='sm:max-w-md'
      contentHeight='auto'
      footer={
        <>
          <Button variant='outline' disabled={saving} onClick={props.onClose}>
            {t('Cancel')}
          </Button>
          <Button type='submit' form='channel-routing-form' disabled={saving}>
            {saving && <Loader2 className='animate-spin' aria-hidden />}
            {t('Save')}
          </Button>
        </>
      }
    >
      <form
        id='channel-routing-form'
        className='grid gap-4 py-2 sm:grid-cols-2'
        onSubmit={(event) => void handleSubmit(event)}
      >
        <div className='grid content-start gap-2'>
          <Label htmlFor='channel-routing-priority'>{t('Priority')}</Label>
          <Input
            id='channel-routing-priority'
            type='number'
            step={1}
            autoFocus
            required={!isTag}
            placeholder={isTag ? t('Leave empty to keep unchanged') : undefined}
            value={priority}
            onChange={(event) => setPriority(event.target.value)}
          />
          <p className='text-muted-foreground text-xs'>
            {t(FIELD_DESCRIPTIONS.PRIORITY)}
          </p>
        </div>
        <div className='grid content-start gap-2'>
          <Label htmlFor='channel-routing-weight'>{t('Weight')}</Label>
          <Input
            id='channel-routing-weight'
            type='number'
            step={1}
            min={0}
            required={!isTag}
            placeholder={isTag ? t('Leave empty to keep unchanged') : undefined}
            value={weight}
            onChange={(event) => setWeight(event.target.value)}
          />
          <p className='text-muted-foreground text-xs'>
            {t(FIELD_DESCRIPTIONS.WEIGHT)}
          </p>
        </div>
      </form>
    </Dialog>
  )
}
