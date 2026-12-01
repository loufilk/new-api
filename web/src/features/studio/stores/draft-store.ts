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
import { nanoid } from 'nanoid'
import { create } from 'zustand'

import type { StudioImageMode, StudioRecipe, StudioVideoMode } from '../types'

/** A file the user attached to a draft, with a preview the page can render. */
export type DraftFile = {
  id: string
  file: File
  previewUrl: string
  /** Set when the file came from the asset library. */
  assetId?: string
}

export type ImageEditTool = Exclude<StudioImageMode, 'generate' | 'upscale'>
export type ImageTab = 'generate' | 'edit' | 'upscale'

export type ImageDraft = {
  tab: ImageTab
  prompt: string
  model: string
  ratio: string
  resolution: string
  count: number
  references: DraftFile[]
  editTool: ImageEditTool
  editModel: string
  editPrompt: string
  editSource: DraftFile | null
  upscaleModel: string
  upscaleSource: DraftFile | null
  upscaleFactor: number
}

export type VideoDraft = {
  tab: StudioVideoMode
  prompt: string
  model: string
  ratio: string
  resolution: string
  duration: number
  audio: boolean
  references: DraftFile[]
  firstFrame: DraftFile | null
  lastFrame: DraftFile | null
}

type DraftState = {
  image: ImageDraft
  video: VideoDraft
  setImage: (change: Partial<ImageDraft>) => void
  setVideo: (change: Partial<VideoDraft>) => void
  /** Load a recipe into the matching editor; nothing is submitted. */
  applyRecipe: (recipe: StudioRecipe) => void
  reset: () => void
}

const IMAGE_DEFAULTS: ImageDraft = {
  tab: 'generate',
  prompt: '',
  model: '',
  ratio: 'auto',
  resolution: '1k',
  count: 1,
  references: [],
  editTool: 'inpaint',
  editModel: '',
  editPrompt: '',
  editSource: null,
  upscaleModel: '',
  upscaleSource: null,
  upscaleFactor: 2,
}

const VIDEO_DEFAULTS: VideoDraft = {
  tab: 'text',
  prompt: '',
  model: '',
  ratio: '16:9',
  resolution: '720p',
  duration: 5,
  audio: false,
  references: [],
  firstFrame: null,
  lastFrame: null,
}

export function createDraftFile(file: File, assetId?: string): DraftFile {
  return {
    id: nanoid(),
    file,
    previewUrl: URL.createObjectURL(file),
    assetId,
  }
}

export function releaseDraftFile(item: DraftFile | null | undefined): void {
  if (item) URL.revokeObjectURL(item.previewUrl)
}

export const useStudioDraftStore = create<DraftState>((set, get) => ({
  image: IMAGE_DEFAULTS,
  video: VIDEO_DEFAULTS,

  setImage: (change) => set({ image: { ...get().image, ...change } }),
  setVideo: (change) => set({ video: { ...get().video, ...change } }),

  applyRecipe: (recipe) => {
    if (recipe.kind === 'video') {
      set({
        video: {
          ...get().video,
          tab: recipe.mode,
          prompt: recipe.prompt,
          model: recipe.model,
          ratio: recipe.ratio,
          resolution: recipe.resolution,
          duration: recipe.duration,
          audio: recipe.audio,
        },
      })
      return
    }
    const image = get().image
    if (recipe.mode === 'generate') {
      set({
        image: {
          ...image,
          tab: 'generate',
          prompt: recipe.prompt,
          model: recipe.model,
          ratio: recipe.ratio,
          resolution: recipe.resolution,
          count: recipe.count,
        },
      })
      return
    }
    if (recipe.mode === 'upscale') {
      set({
        image: {
          ...image,
          tab: 'upscale',
          upscaleModel: recipe.model,
          upscaleFactor: recipe.scale ?? 2,
        },
      })
      return
    }
    set({
      image: {
        ...image,
        tab: 'edit',
        editTool: recipe.mode,
        editModel: recipe.model,
        editPrompt: recipe.prompt,
      },
    })
  },

  reset: () => {
    const { image, video } = get()
    for (const item of [...image.references, ...video.references]) {
      releaseDraftFile(item)
    }
    releaseDraftFile(image.editSource)
    releaseDraftFile(image.upscaleSource)
    releaseDraftFile(video.firstFrame)
    releaseDraftFile(video.lastFrame)
    set({ image: IMAGE_DEFAULTS, video: VIDEO_DEFAULTS })
  },
}))
