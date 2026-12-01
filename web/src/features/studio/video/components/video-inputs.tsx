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
import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'

import { PromptAssistButton } from '../../components/prompt-assist-button'
import { STUDIO_CAMERA_TERMS } from '../../constants'
import { useStudioDraftStore } from '../../stores/draft-store'
import type { StudioVideoMode } from '../../types'
import type { VideoSelection } from '../lib/video-options'
import { DraftImageField } from './draft-image-field'

/** Prompt placeholders per tab. Values are i18n keys. */
const PROMPT_PLACEHOLDERS: Record<StudioVideoMode, string> = {
  text: 'Describe the scene, the subject, the action and the camera work',
  image: 'Describe how the picture should move',
  frames: 'Describe what changes between the first and the last frame',
}

type VideoInputsProps = {
  selection: VideoSelection
}

/** "Input and materials": the tab's images, the prompt and camera terms. */
export function VideoInputs(props: VideoInputsProps) {
  const { t } = useTranslation()
  const promptId = useId()
  const draft = useStudioDraftStore((state) => state.video)
  const setVideo = useStudioDraftStore((state) => state.setVideo)
  const selection = props.selection
  const maxReferences = selection.capability?.maxReferenceImages ?? 0

  const appendTerm = (term: string) => {
    const current = draft.prompt.trimEnd()
    setVideo({ prompt: current ? `${current}, ${term}` : term })
  }

  return (
    <section
      aria-label={t('Input and materials')}
      className='flex min-w-0 flex-col gap-3'
    >
      {selection.tab === 'image' ? (
        <div className='flex flex-col gap-1.5'>
          <DraftImageField
            label={t('Add reference images')}
            description={t(
              'Drag images here, paste from the clipboard, or choose files.'
            )}
            items={selection.references}
            max={maxReferences}
            onChange={(references) => setVideo({ references })}
          />
          <p className='text-muted-foreground text-xs'>
            {t('Up to {{count}} reference images', { count: maxReferences })}
          </p>
        </div>
      ) : null}
      {selection.tab === 'frames' ? (
        <div className='grid gap-3 sm:grid-cols-2'>
          <div className='flex min-w-0 flex-col gap-1.5'>
            <span className='text-sm font-medium'>{t('First frame')}</span>
            <DraftImageField
              label={t('First frame')}
              description={t('The picture the video starts from.')}
              items={draft.firstFrame ? [draft.firstFrame] : []}
              max={1}
              onChange={(items) => setVideo({ firstFrame: items[0] ?? null })}
            />
          </div>
          <div className='flex min-w-0 flex-col gap-1.5'>
            <span className='text-sm font-medium'>{t('Last frame')}</span>
            <DraftImageField
              label={t('Last frame')}
              description={t('The picture the video ends on.')}
              items={draft.lastFrame ? [draft.lastFrame] : []}
              max={1}
              onChange={(items) => setVideo({ lastFrame: items[0] ?? null })}
            />
          </div>
        </div>
      ) : null}
      <div className='flex flex-col gap-1.5'>
        <div className='flex items-center justify-between gap-2'>
          <Label htmlFor={promptId}>{t('Prompt text')}</Label>
          <PromptAssistButton
            kind='video'
            prompt={draft.prompt}
            onResult={(prompt) => setVideo({ prompt })}
          />
        </div>
        <Textarea
          id={promptId}
          rows={4}
          value={draft.prompt}
          placeholder={t(PROMPT_PLACEHOLDERS[selection.tab])}
          onChange={(event) => setVideo({ prompt: event.target.value })}
        />
        <div
          role='group'
          aria-label={t('Camera terms')}
          className='flex flex-wrap gap-1.5'
        >
          {STUDIO_CAMERA_TERMS.map((term) => (
            <Button
              key={term}
              type='button'
              variant='outline'
              size='xs'
              onClick={() => appendTerm(t(term))}
            >
              {t(term)}
            </Button>
          ))}
        </div>
      </div>
    </section>
  )
}
