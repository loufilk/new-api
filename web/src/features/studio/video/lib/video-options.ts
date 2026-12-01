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
import {
  getVideoCapability,
  type VideoCapability,
} from '../../lib/capabilities'
import type { StudioModel } from '../../lib/catalog'
import { pickStudioModel, snapChoice } from '../../lib/choices'
import type { DraftFile, VideoDraft } from '../../stores/draft-store'
import type { StudioVideoMode } from '../../types'

/** Tab order fixed by the product spec. */
export const VIDEO_TABS: StudioVideoMode[] = ['text', 'image', 'frames']

/** Tab labels. Values are i18n keys. */
export const VIDEO_TAB_LABELS: Record<StudioVideoMode, string> = {
  text: 'Text to video',
  image: 'Image to video',
  frames: 'First and last frame',
}

export function videoModelSupportsTab(
  model: string,
  tab: StudioVideoMode
): boolean {
  const capability = getVideoCapability(model)
  if (tab === 'image') return capability.maxReferenceImages > 0
  if (tab === 'frames') return capability.frames
  return true
}

export function modelsForVideoTab(
  models: StudioModel[],
  tab: StudioVideoMode
): StudioModel[] {
  return models.filter((model) => videoModelSupportsTab(model.name, tab))
}

/** Tabs that at least one of the account's video models can serve. */
export function availableVideoTabs(models: StudioModel[]): StudioVideoMode[] {
  return VIDEO_TABS.filter((tab) => modelsForVideoTab(models, tab).length > 0)
}

/** The draft's parameters, moved onto values the model can render. */
export function snapVideoParameters(
  draft: Pick<VideoDraft, 'duration' | 'ratio' | 'resolution' | 'audio'>,
  model: string
): Pick<VideoDraft, 'duration' | 'ratio' | 'resolution' | 'audio'> {
  const capability = getVideoCapability(model)
  return {
    duration: snapChoice(draft.duration, capability.durations),
    ratio: snapChoice(draft.ratio, capability.ratios),
    resolution: snapChoice(draft.resolution, capability.resolutions),
    audio: capability.audio && draft.audio,
  }
}

export type VideoSelection = {
  tab: StudioVideoMode
  tabs: StudioVideoMode[]
  /** Models offered in the current tab. */
  models: StudioModel[]
  model: StudioModel | undefined
  capability: VideoCapability | null
  duration: number
  ratio: string
  resolution: string
  audio: boolean
  references: DraftFile[]
}

/**
 * What the page shows and submits for a draft. Values the selected model
 * cannot render are snapped to its first supported option, so a draft written
 * for another model (a remake, a template, the home page) is always valid.
 * Without a usable stored model, a favourite one is preferred.
 */
export function resolveVideoSelection(
  videoModels: StudioModel[],
  draft: VideoDraft,
  favorites: string[]
): VideoSelection {
  const tabs = availableVideoTabs(videoModels)
  const tab = snapChoice(draft.tab, tabs)
  const models = modelsForVideoTab(videoModels, tab)
  const model = pickStudioModel(models, draft.model, favorites) ?? undefined
  if (!model) {
    return {
      tab,
      tabs,
      models,
      model: undefined,
      capability: null,
      duration: draft.duration,
      ratio: draft.ratio,
      resolution: draft.resolution,
      audio: false,
      references: [],
    }
  }
  const capability = getVideoCapability(model.name)
  return {
    tab,
    tabs,
    models,
    model,
    capability,
    ...snapVideoParameters(draft, model.name),
    references: draft.references.slice(0, capability.maxReferenceImages),
  }
}

/** Files sent with the request, in the order the gateway expects. */
export function videoRequestFiles(
  selection: VideoSelection,
  draft: VideoDraft
): File[] | null {
  if (selection.tab === 'text') return []
  if (selection.tab === 'image') {
    if (selection.references.length === 0) return null
    return selection.references.map((item) => item.file)
  }
  if (!draft.firstFrame || !draft.lastFrame) return null
  return [draft.firstFrame.file, draft.lastFrame.file]
}
