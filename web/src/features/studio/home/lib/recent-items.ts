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
import type { StudioAsset, StudioCanvas } from '../../types'

export type RecentStudioItem =
  | { type: 'asset'; id: string; updatedAt: number; asset: StudioAsset }
  | { type: 'canvas'; id: string; updatedAt: number; canvas: StudioCanvas }

/** Works and canvases the user touched last, newest first. */
export function recentStudioItems(
  assets: StudioAsset[],
  canvases: StudioCanvas[],
  limit: number
): RecentStudioItem[] {
  const items: RecentStudioItem[] = []
  for (const asset of assets) {
    if (asset.kind !== 'work' || asset.deletedAt) continue
    items.push({
      type: 'asset',
      id: asset.id,
      updatedAt: asset.updatedAt,
      asset,
    })
  }
  for (const canvas of canvases) {
    if (canvas.deletedAt) continue
    items.push({
      type: 'canvas',
      id: canvas.id,
      updatedAt: canvas.updatedAt,
      canvas,
    })
  }
  return items.sort((a, b) => b.updatedAt - a.updatedAt).slice(0, limit)
}
