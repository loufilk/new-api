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
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ChoiceChips } from '../../components/choice-chips'
import { ModelPicker } from '../../components/model-picker'
import { ParamField } from '../../components/param-field'
import {
  imageMaxCount,
  imageMaxReferences,
  imageRatiosFor,
  imageResolutionsFor,
} from '../../lib/capabilities'
import { estimateStudioCost, type StudioModel } from '../../lib/catalog'
import { pickStudioModel } from '../../lib/choices'
import { submitStudioTask } from '../../lib/task-runner'
import { releaseDraftFile, useStudioDraftStore } from '../../stores/draft-store'
import { useStudioPreferencesStore } from '../../stores/preferences-store'
import { useImageModelFilters } from '../hooks/use-image-model-filters'
import { snapImageSettings } from '../lib/modes'
import { PromptField } from './prompt-field'
import { ReferenceArea } from './reference-area'
import { SubmitBar } from './submit-bar'

type GenerateFormProps = {
  /** Models that can generate images. Never empty. */
  models: StudioModel[]
}

/** "生成图片": text to image, reference generation and blending in one form. */
export function GenerateForm(props: GenerateFormProps) {
  const { t } = useTranslation()
  const draft = useStudioDraftStore((state) => state.image)
  const setImage = useStudioDraftStore((state) => state.setImage)
  const favorites = useStudioPreferencesStore((state) => state.favoriteModels)
  const filters = useImageModelFilters(props.models)
  const model = pickStudioModel(props.models, draft.model, favorites)
  if (!model) return null

  const settings = snapImageSettings(model.name, draft)
  const maxReferences = imageMaxReferences(model.name)
  const references = draft.references.slice(0, maxReferences)
  const ratios = imageRatiosFor(model.name, settings.resolution)
  const resolutions = imageResolutionsFor(model.name)
  const maxCount = imageMaxCount(model.name)
  const cost = estimateStudioCost(model, settings.count)

  const changeModel = (name: string) => {
    const kept = draft.references.slice(0, imageMaxReferences(name))
    for (const dropped of draft.references.slice(kept.length)) {
      releaseDraftFile(dropped)
    }
    setImage({
      model: name,
      ...snapImageSettings(name, settings),
      references: kept,
    })
  }

  const submit = () => {
    const prompt = draft.prompt.trim()
    if (!prompt) {
      toast.error(t('Enter a prompt first.'))
      return
    }
    submitStudioTask({
      recipe: {
        kind: 'image',
        mode: 'generate',
        prompt,
        model: model.name,
        ratio: settings.ratio,
        resolution: settings.resolution,
        count: settings.count,
      },
      origin: { page: 'image' },
      model,
      files: references.map((item) => item.file),
      estimatedCost: cost,
    })
    toast.success(t('Task submitted. Follow it in Tasks.'))
  }

  return (
    <div className='bg-card flex flex-col gap-4 rounded-lg border p-4'>
      <div data-tour='composer' className='flex flex-col gap-4'>
        <PromptField
          value={draft.prompt}
          onChange={(prompt) => setImage({ prompt })}
          onSubmit={submit}
          references={references}
        />
        {maxReferences > 0 ? (
          <ReferenceArea
            model={model.name}
            max={maxReferences}
            references={references}
            onChange={(next) => setImage({ references: next })}
          />
        ) : null}
        <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-4'>
          <ParamField label={t('Model')}>
            <ModelPicker
              models={props.models}
              value={model.name}
              onChange={changeModel}
              filters={filters}
            />
            <p className='text-muted-foreground line-clamp-2 text-xs'>
              {model.description || model.vendor || t('General purpose')}
            </p>
          </ParamField>
          {ratios.length > 0 ? (
            <ParamField label={t('Aspect ratio')}>
              <ChoiceChips
                label={t('Aspect ratio')}
                value={settings.ratio}
                onChange={(ratio) => setImage({ ...settings, ratio })}
                options={ratios.map((ratio) => ({
                  value: ratio,
                  label: ratio === 'auto' ? t('Auto') : ratio,
                }))}
              />
            </ParamField>
          ) : null}
          {resolutions.length > 0 ? (
            <ParamField label={t('Output clarity')}>
              <ChoiceChips
                label={t('Output clarity')}
                value={settings.resolution}
                onChange={(resolution) =>
                  setImage(
                    snapImageSettings(model.name, { ...settings, resolution })
                  )
                }
                options={resolutions.map((resolution) => ({
                  value: resolution,
                  label: resolution.toUpperCase(),
                }))}
              />
            </ParamField>
          ) : null}
          {maxCount > 1 ? (
            <ParamField label={t('Number of images')}>
              <ChoiceChips
                label={t('Number of images')}
                value={String(settings.count)}
                onChange={(count) =>
                  setImage({ ...settings, count: Number(count) })
                }
                options={Array.from({ length: maxCount }, (_, index) => ({
                  value: String(index + 1),
                  label: String(index + 1),
                }))}
              />
            </ParamField>
          ) : null}
        </div>
      </div>
      <SubmitBar cost={cost} onSubmit={submit} />
    </div>
  )
}
