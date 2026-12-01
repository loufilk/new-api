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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ChoiceChips } from '../../components/choice-chips'
import { ModelPicker } from '../../components/model-picker'
import { ParamField } from '../../components/param-field'
import {
  imageRatiosFor,
  imageResolutionsFor,
  STUDIO_UPSCALE_FACTORS,
} from '../../lib/capabilities'
import { estimateStudioCost, type StudioModel } from '../../lib/catalog'
import { pickStudioModel, snapChoice } from '../../lib/choices'
import { submitStudioTask } from '../../lib/task-runner'
import { useStudioDraftStore } from '../../stores/draft-store'
import { useStudioPreferencesStore } from '../../stores/preferences-store'
import { loadImage } from '../lib/canvas-io'
import { upscalePromptFor } from '../lib/edit-prompts'
import { ratioForImage } from '../lib/modes'
import { SourcePicker } from './source-picker'
import { SubmitBar } from './submit-bar'

type UpscaleFormProps = {
  /** Models that can upscale. Never empty. */
  models: StudioModel[]
}

/** "变清晰": enlarge one image 2× or 4×. */
export function UpscaleForm(props: UpscaleFormProps) {
  const { t } = useTranslation()
  const draft = useStudioDraftStore((state) => state.image)
  const setImage = useStudioDraftStore((state) => state.setImage)
  const favorites = useStudioPreferencesStore((state) => state.favoriteModels)
  const [preparing, setPreparing] = useState(false)
  const model = pickStudioModel(props.models, draft.upscaleModel, favorites)
  if (!model) return null

  const source = draft.upscaleSource
  const factor = snapChoice(draft.upscaleFactor, STUDIO_UPSCALE_FACTORS)
  const cost = estimateStudioCost(model, 1)

  const submit = async () => {
    if (!source) {
      toast.error(t('Choose an image first.'))
      return
    }
    setPreparing(true)
    try {
      const image = await loadImage(source.previewUrl)
      // The largest tier the model offers gives the upscaler the most room.
      const resolution = imageResolutionsFor(model.name).at(-1) ?? '1k'
      submitStudioTask({
        recipe: {
          kind: 'image',
          mode: 'upscale',
          prompt: upscalePromptFor(factor),
          model: model.name,
          ratio: ratioForImage(
            imageRatiosFor(model.name, resolution),
            image.naturalWidth,
            image.naturalHeight
          ),
          resolution,
          count: 1,
          scale: factor,
        },
        origin: { page: 'image' },
        model,
        files: [source.file],
        estimatedCost: cost,
      })
      toast.success(t('Task submitted. Follow it in Tasks.'))
    } catch {
      toast.error(t('This image could not be read.'))
    } finally {
      setPreparing(false)
    }
  }

  return (
    <div className='bg-card flex flex-col gap-4 rounded-lg border p-4'>
      <div data-tour='composer' className='flex flex-col gap-4'>
        <SourcePicker
          label={t('Image to upscale')}
          value={source}
          onChange={(upscaleSource) => setImage({ upscaleSource })}
          preview
        />
        <div className='grid gap-4 sm:grid-cols-2'>
          <ParamField label={t('Upscale factor')}>
            <ChoiceChips
              label={t('Upscale factor')}
              value={String(factor)}
              onChange={(next) => setImage({ upscaleFactor: Number(next) })}
              options={STUDIO_UPSCALE_FACTORS.map((item) => ({
                value: String(item),
                label: `${item}×`,
              }))}
            />
          </ParamField>
          <ParamField label={t('Model')}>
            <ModelPicker
              models={props.models}
              value={model.name}
              onChange={(upscaleModel) => setImage({ upscaleModel })}
            />
            <p className='text-muted-foreground line-clamp-2 text-xs'>
              {model.description || model.vendor || t('General purpose')}
            </p>
          </ParamField>
        </div>
      </div>
      <SubmitBar
        cost={cost}
        preparing={preparing}
        onSubmit={() => void submit()}
      />
    </div>
  )
}
