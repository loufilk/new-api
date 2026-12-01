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

import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

import { ChoiceChips } from '../../components/choice-chips'
import { ModelPicker } from '../../components/model-picker'
import { useStudioDraftStore } from '../../stores/draft-store'
import { snapVideoParameters, type VideoSelection } from '../lib/video-options'

type VideoParametersProps = {
  selection: VideoSelection
}

/** "Model and parameters". Only options the selected model supports are shown. */
export function VideoParameters(props: VideoParametersProps) {
  const { t } = useTranslation()
  const soundId = useId()
  const setVideo = useStudioDraftStore((state) => state.setVideo)
  const selection = props.selection
  const capability = selection.capability
  if (!capability) return null

  return (
    <section
      aria-label={t('Model and parameters')}
      className='grid min-w-0 gap-3 sm:grid-cols-2'
    >
      <div className='flex min-w-0 flex-col gap-1.5 sm:col-span-2'>
        <span className='text-sm font-medium'>{t('Model')}</span>
        <ModelPicker
          models={selection.models}
          value={selection.model?.name ?? ''}
          onChange={(model) =>
            setVideo({ model, ...snapVideoParameters(selection, model) })
          }
        />
      </div>
      <div className='flex min-w-0 flex-col gap-1.5'>
        <span className='text-sm font-medium'>{t('Video length')}</span>
        <ChoiceChips
          label={t('Video length')}
          value={String(selection.duration)}
          options={capability.durations.map((seconds) => ({
            value: String(seconds),
            label: t('{{count}}s', { count: seconds }),
          }))}
          onChange={(value) => setVideo({ duration: Number(value) })}
        />
      </div>
      <div className='flex min-w-0 flex-col gap-1.5'>
        <span className='text-sm font-medium'>{t('Aspect ratio')}</span>
        <ChoiceChips
          label={t('Aspect ratio')}
          value={selection.ratio}
          options={capability.ratios.map((ratio) => ({
            value: ratio,
            label: ratio,
          }))}
          onChange={(ratio) => setVideo({ ratio })}
        />
      </div>
      <div className='flex min-w-0 flex-col gap-1.5'>
        <span className='text-sm font-medium'>{t('Output clarity')}</span>
        <ChoiceChips
          label={t('Output clarity')}
          value={selection.resolution}
          options={capability.resolutions.map((resolution) => ({
            value: resolution,
            label: resolution,
          }))}
          onChange={(resolution) => setVideo({ resolution })}
        />
      </div>
      {capability.audio ? (
        <div className='flex items-center gap-2'>
          <Switch
            id={soundId}
            checked={selection.audio}
            onCheckedChange={(audio) => setVideo({ audio })}
          />
          <Label htmlFor={soundId}>{t('Sound')}</Label>
        </div>
      ) : null}
    </section>
  )
}
