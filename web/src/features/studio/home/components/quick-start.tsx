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
import { useNavigate } from '@tanstack/react-router'
import { LayoutDashboard, Sparkles } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'

import { ChoiceChips } from '../../components/choice-chips'
import { useStudioCanvasStore } from '../../stores/canvas-store'
import {
  releaseDraftFile,
  useStudioDraftStore,
  type DraftFile,
} from '../../stores/draft-store'
import { DraftImageField } from '../../video/components/draft-image-field'

type QuickStartKind = 'image' | 'video'

type QuickStartProps = {
  text: string
  onTextChange: (text: string) => void
  /** Id of the textarea, so the page can move focus to it. */
  inputId: string
}

/**
 * "快速开始". It only carries the input to the image or video page; the model
 * and the cost are confirmed there, so nothing is generated from here.
 */
export function QuickStart(props: QuickStartProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const inputId = props.inputId
  const [kind, setKind] = useState<QuickStartKind>('image')
  const [references, setReferences] = useState<DraftFile[]>([])

  const start = () => {
    const prompt = props.text.trim()
    const drafts = useStudioDraftStore.getState()
    if (kind === 'image') {
      for (const item of drafts.image.references) releaseDraftFile(item)
      drafts.setImage({ tab: 'generate', prompt, references })
      void navigate({ to: '/studio/image' })
      return
    }
    for (const item of drafts.video.references) releaseDraftFile(item)
    drafts.setVideo({
      tab: references.length > 0 ? 'image' : 'text',
      prompt,
      references,
    })
    void navigate({ to: '/studio/video' })
  }

  const newCanvas = () => {
    const canvas = useStudioCanvasStore
      .getState()
      .createCanvas({ name: t('Untitled canvas') })
    void navigate({
      to: '/studio/canvas/$canvasId',
      params: { canvasId: canvas.id },
    })
  }

  return (
    <section
      aria-labelledby={`${inputId}-title`}
      className='bg-card flex min-w-0 flex-col gap-3 rounded-lg border p-3 sm:p-4'
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h2 id={`${inputId}-title`} className='text-base font-semibold'>
          {t('Quick start')}
        </h2>
        <ChoiceChips<QuickStartKind>
          label={t('What to create')}
          value={kind}
          onChange={setKind}
          options={[
            { value: 'image', label: t('Image') },
            { value: 'video', label: t('Video') },
          ]}
        />
      </div>
      <Label htmlFor={inputId} className='sr-only'>
        {t('Describe what you want to create')}
      </Label>
      <Textarea
        id={inputId}
        rows={4}
        className='text-base'
        value={props.text}
        placeholder={t('Describe what you want to create')}
        onChange={(event) => props.onTextChange(event.target.value)}
      />
      <DraftImageField
        label={t('Add a reference image')}
        description={t('Optional: add a reference image.')}
        items={references}
        max={1}
        onChange={setReferences}
      />
      <div className='flex flex-wrap items-center gap-2'>
        <Button
          type='button'
          size='lg'
          disabled={!props.text.trim() && references.length === 0}
          onClick={start}
        >
          <Sparkles aria-hidden='true' />
          {t('Start generating')}
        </Button>
        <Button type='button' size='lg' variant='outline' onClick={newCanvas}>
          <LayoutDashboard aria-hidden='true' />
          {t('New canvas')}
        </Button>
        <span className='text-muted-foreground text-xs'>
          {t('You choose the model and confirm the cost on the next page.')}
        </span>
      </div>
    </section>
  )
}
