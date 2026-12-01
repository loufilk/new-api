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

type ShellState = {
  /** The "玩法说明" popover of the current page. */
  guideOpen: boolean
  setGuideOpen: (open: boolean) => void
  taskPanelOpen: boolean
  setTaskPanelOpen: (open: boolean) => void
  /** Index of the guided-tour step on screen, or null when the tour is closed. */
  tourStep: number | null
  setTourStep: (step: number | null) => void
}

/** Transient UI state shared by the studio shell and its pages. */
export const useStudioShellStore = create<ShellState>((set) => ({
  guideOpen: false,
  setGuideOpen: (guideOpen) => set({ guideOpen }),
  taskPanelOpen: false,
  setTaskPanelOpen: (taskPanelOpen) => set({ taskPanelOpen }),
  tourStep: null,
  setTourStep: (tourStep) => set({ tourStep }),
}))
