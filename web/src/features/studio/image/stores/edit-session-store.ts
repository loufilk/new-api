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
import { create } from 'zustand'

import type { MaskStroke } from '../lib/mask'
import type { OutpaintExpansion } from '../lib/outpaint'

/**
 * Edit-tab state the shared draft store has no field for: the painted mask
 * and the expansion settings. Kept outside the components so it survives tab
 * and page switches like the rest of the draft.
 */
type EditSessionState = {
  /** Draft file the strokes were painted on. */
  sourceId: string | null
  strokes: MaskStroke[]
  /** Brush diameter in percent of the image width. */
  brush: number
  expansion: OutpaintExpansion
  setStrokes: (sourceId: string, strokes: MaskStroke[]) => void
  setBrush: (brush: number) => void
  setExpansion: (expansion: OutpaintExpansion) => void
}

export const useImageEditSessionStore = create<EditSessionState>((set) => ({
  sourceId: null,
  strokes: [],
  brush: 8,
  expansion: { mode: 'ratio', ratio: '16:9' },
  setStrokes: (sourceId, strokes) => set({ sourceId, strokes }),
  setBrush: (brush) => set({ brush }),
  setExpansion: (expansion) => set({ expansion }),
}))

const NO_STROKES: MaskStroke[] = []

/** Strokes painted on the given source; a new source starts clean. */
export function useMaskStrokes(sourceId: string | undefined): MaskStroke[] {
  return useImageEditSessionStore((state) =>
    sourceId && state.sourceId === sourceId ? state.strokes : NO_STROKES
  )
}
