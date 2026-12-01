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
import type { StudioCanvasDocument } from '../../types'
import { sameCanvasDocument } from './document'

/** Undo steps kept per editing session. */
export const CANVAS_HISTORY_LIMIT = 50

export type CanvasHistory = {
  past: StudioCanvasDocument[]
  present: StudioCanvasDocument
  future: StudioCanvasDocument[]
}

export function createCanvasHistory(
  present: StudioCanvasDocument
): CanvasHistory {
  return { past: [], present, future: [] }
}

/** Records a new state. A change after an undo discards the redo steps. */
export function pushCanvasHistory(
  history: CanvasHistory,
  next: StudioCanvasDocument
): CanvasHistory {
  if (sameCanvasDocument(history.present, next)) return history
  return {
    past: [...history.past, history.present].slice(-CANVAS_HISTORY_LIMIT),
    present: next,
    future: [],
  }
}

export function undoCanvasHistory(history: CanvasHistory): CanvasHistory {
  const previous = history.past.at(-1)
  if (!previous) return history
  return {
    past: history.past.slice(0, -1),
    present: previous,
    future: [history.present, ...history.future],
  }
}

export function redoCanvasHistory(history: CanvasHistory): CanvasHistory {
  const next = history.future[0]
  if (!next) return history
  return {
    past: [...history.past, history.present],
    present: next,
    future: history.future.slice(1),
  }
}

/**
 * Applies a change to every snapshot, e.g. a generation result that must not
 * be lost by undoing or redoing around it. Returns the same history when no
 * snapshot changes.
 */
export function mapCanvasHistory(
  history: CanvasHistory,
  change: (document: StudioCanvasDocument) => StudioCanvasDocument
): CanvasHistory {
  const past = history.past.map(change)
  const present = change(history.present)
  const future = history.future.map(change)
  const untouched =
    present === history.present &&
    past.every((document, index) => document === history.past[index]) &&
    future.every((document, index) => document === history.future[index])
  return untouched ? history : { past, present, future }
}
