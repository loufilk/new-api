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
import { toast } from 'sonner'

import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'

import { ChoiceChips } from '../../components/choice-chips'
import { ModelPicker } from '../../components/model-picker'
import { ParamField } from '../../components/param-field'
import { imageRatiosFor } from '../../lib/capabilities'
import { estimateStudioCost, type StudioModel } from '../../lib/catalog'
import { pickStudioModel, snapChoice } from '../../lib/choices'
import { submitStudioTask } from '../../lib/task-runner'
import { useStudioDraftStore } from '../../stores/draft-store'
import { useStudioPreferencesStore } from '../../stores/preferences-store'
import { loadImage, renderOutpaint, renderStrokeMask } from '../lib/canvas-io'
import { EDIT_TOOL_LABELS, editPromptFor } from '../lib/edit-prompts'
import {
  modelsSupporting,
  ratioForImage,
  snapImageSettings,
  visibleEditTools,
} from '../lib/modes'
import { outpaintAddsArea, outpaintLayout } from '../lib/outpaint'
import {
  useImageEditSessionStore,
  useMaskStrokes,
} from '../stores/edit-session-store'
import { MaskPainter } from './mask-painter'
import { OutpaintControls } from './outpaint-controls'
import { SourcePicker } from './source-picker'
import { SubmitBar } from './submit-bar'

type EditFormProps = {
  /** All image models; the form narrows them to the chosen tool. */
  models: StudioModel[]
}

/** "编辑图片": inpaint, expand, remove background and erase. */
export function EditForm(props: EditFormProps) {
  const { t } = useTranslation()
  const promptId = useId()
  const draft = useStudioDraftStore((state) => state.image)
  const setImage = useStudioDraftStore((state) => state.setImage)
  const favorites = useStudioPreferencesStore((state) => state.favoriteModels)
  const strokes = useMaskStrokes(draft.editSource?.id)
  const expansion = useImageEditSessionStore((state) => state.expansion)
  const [preparing, setPreparing] = useState(false)

  const tools = visibleEditTools(props.models)
  const tool = tools.length > 0 ? snapChoice(draft.editTool, tools) : null
  const candidates = tool ? modelsSupporting(props.models, tool) : []
  const model = pickStudioModel(candidates, draft.editModel, favorites)
  if (!tool || !model) return null

  const source = draft.editSource
  const paints = tool === 'inpaint' || tool === 'erase'
  const cost = estimateStudioCost(model, 1)

  const submit = async () => {
    if (!source) {
      toast.error(t('Choose an image first.'))
      return
    }
    const prompt = editPromptFor(tool, draft.editPrompt)
    if (!prompt) {
      toast.error(t('Describe the change first.'))
      return
    }
    setPreparing(true)
    try {
      const image = await loadImage(source.previewUrl)
      let file = source.file
      let mask: Blob | undefined
      let width = image.naturalWidth
      let height = image.naturalHeight
      if (paints) {
        const painted = await renderStrokeMask(strokes, width, height)
        if (!painted) {
          toast.error(t('Paint over the area to change first.'))
          return
        }
        mask = painted
      }
      if (tool === 'outpaint') {
        const layout = outpaintLayout(width, height, expansion)
        if (!outpaintAddsArea(layout)) {
          toast.error(
            t('The image already fills this size. Choose a larger one.')
          )
          return
        }
        const expanded = await renderOutpaint(image, layout, source.file.name)
        file = expanded.file
        mask = expanded.mask
        width = layout.width
        height = layout.height
      }
      const settings = snapImageSettings(model.name, {
        ratio: 'auto',
        resolution: draft.resolution,
        count: 1,
      })
      submitStudioTask({
        recipe: {
          kind: 'image',
          mode: tool,
          prompt,
          model: model.name,
          ratio: ratioForImage(
            imageRatiosFor(model.name, settings.resolution),
            width,
            height
          ),
          resolution: settings.resolution,
          count: 1,
        },
        origin: { page: 'image' },
        model,
        files: [file],
        mask,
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
        <ParamField label={t('Tool')}>
          <ChoiceChips
            label={t('Tool')}
            value={tool}
            onChange={(editTool) => setImage({ editTool })}
            options={tools.map((item) => ({
              value: item,
              label: t(EDIT_TOOL_LABELS[item]),
            }))}
          />
        </ParamField>
        <SourcePicker
          label={t('Original image')}
          value={source}
          onChange={(editSource) => setImage({ editSource })}
          preview={tool === 'remove-background'}
        />
        {source && paints ? <MaskPainter source={source} /> : null}
        {source && tool === 'outpaint' ? (
          <OutpaintControls source={source} />
        ) : null}
        {tool === 'remove-background' ? null : (
          <div className='flex flex-col gap-1.5'>
            <Label htmlFor={promptId}>{t('What to change')}</Label>
            <Textarea
              id={promptId}
              value={draft.editPrompt}
              rows={2}
              placeholder={
                tool === 'inpaint'
                  ? t('Describe what should appear in the painted area')
                  : t('Optional. Leave empty to use the default instruction.')
              }
              onChange={(event) => setImage({ editPrompt: event.target.value })}
              onKeyDown={(event) => {
                if (event.key !== 'Enter') return
                if (!event.ctrlKey && !event.metaKey) return
                event.preventDefault()
                if (!preparing) void submit()
              }}
            />
          </div>
        )}
        <div className='sm:max-w-sm'>
          <ParamField label={t('Model')}>
            <ModelPicker
              models={candidates}
              value={model.name}
              onChange={(editModel) => setImage({ editModel })}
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
