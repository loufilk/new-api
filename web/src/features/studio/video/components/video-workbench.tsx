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
import { Clapperboard } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { StudioCostLabel } from '../../components/cost-label'
import { estimateStudioCost, type StudioModel } from '../../lib/catalog'
import { submitStudioTask } from '../../lib/task-runner'
import { useStudioDraftStore } from '../../stores/draft-store'
import { useStudioPreferencesStore } from '../../stores/preferences-store'
import type { StudioVideoMode } from '../../types'
import {
  resolveVideoSelection,
  VIDEO_TAB_LABELS,
  videoRequestFiles,
} from '../lib/video-options'
import { VideoInputs } from './video-inputs'
import { VideoParameters } from './video-parameters'

/** What is still missing per tab. Values are i18n keys. */
const MISSING_INPUT: Record<StudioVideoMode, string> = {
  text: 'Enter a prompt to generate.',
  image: 'Add a reference image to generate.',
  frames: 'Add both the first and the last frame to generate.',
}

type VideoWorkbenchProps = {
  models: StudioModel[]
}

/** Tabs, input, parameters and the Generate button of the video page. */
export function VideoWorkbench(props: VideoWorkbenchProps) {
  const { t } = useTranslation()
  const draft = useStudioDraftStore((state) => state.video)
  const setVideo = useStudioDraftStore((state) => state.setVideo)
  const favorites = useStudioPreferencesStore((state) => state.favoriteModels)
  const selection = resolveVideoSelection(props.models, draft, favorites)
  const model = selection.model

  if (!model) {
    return (
      <EmptyState
        icon={Clapperboard}
        bordered
        title={t('No video models available')}
        description={t(
          'Your account has no video model yet. The studio uses the same models and balance as the main site.'
        )}
      />
    )
  }

  const prompt = draft.prompt.trim()
  const files = videoRequestFiles(selection, draft)
  const ready = files !== null && (selection.tab !== 'text' || prompt !== '')
  const cost = estimateStudioCost(model, 1)

  const generate = () => {
    if (!files) return
    submitStudioTask({
      recipe: {
        kind: 'video',
        mode: selection.tab,
        prompt,
        model: model.name,
        ratio: selection.ratio,
        resolution: selection.resolution,
        duration: selection.duration,
        audio: selection.audio,
      },
      origin: { page: 'video' },
      model,
      files,
      estimatedCost: cost,
    })
    toast.success(t('Task submitted. Follow it in Tasks.'))
  }

  return (
    <div className='bg-card flex min-w-0 flex-col gap-4 rounded-lg border p-3 sm:p-4'>
      <Tabs
        value={selection.tab}
        onValueChange={(value) => setVideo({ tab: value as StudioVideoMode })}
      >
        <TabsList className='max-w-full'>
          {selection.tabs.map((tab) => (
            <TabsTrigger key={tab} value={tab}>
              {t(VIDEO_TAB_LABELS[tab])}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>
      <VideoInputs selection={selection} />
      <VideoParameters selection={selection} />
      <div className='flex flex-wrap items-center gap-x-3 gap-y-2'>
        <Button type='button' size='lg' disabled={!ready} onClick={generate}>
          {t('Generate')}
        </Button>
        <StudioCostLabel cost={cost} className='text-sm' />
        {ready ? null : (
          <span className='text-muted-foreground text-xs'>
            {t(MISSING_INPUT[selection.tab])}
          </span>
        )}
      </div>
    </div>
  )
}
