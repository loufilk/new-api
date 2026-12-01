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
import type { StudioAsset, StudioCanvas, StudioTemplate } from '../../types'

/** One entry of the asset library, whatever it is backed by. */
export type LibraryItem =
  | { key: string; type: 'asset'; asset: StudioAsset }
  | { key: string; type: 'canvas'; canvas: StudioCanvas }
  | { key: string; type: 'template'; template: StudioTemplate }

export type LibraryItemKind =
  | 'image'
  | 'video'
  | 'audio'
  | 'canvas'
  | 'template'
export type LibraryTimeRange = 'all' | 'today' | '7d' | '30d'
export type LibrarySort = 'newest' | 'oldest' | 'name'

export type LibraryFilters = {
  type: LibraryItemKind | 'all'
  /** Empty: every model. */
  model: string
  time: LibraryTimeRange
  query: string
  sort: LibrarySort
}

export const DEFAULT_LIBRARY_FILTERS: LibraryFilters = {
  type: 'all',
  model: '',
  time: 'all',
  query: '',
  sort: 'newest',
}

/** Template titles are i18n keys; names are compared as the user reads them. */
type Translate = (key: string) => string

const DAY = 24 * 60 * 60 * 1000

function assetItem(asset: StudioAsset): LibraryItem {
  return { key: `asset:${asset.id}`, type: 'asset', asset }
}

function canvasItem(canvas: StudioCanvas): LibraryItem {
  return { key: `canvas:${canvas.id}`, type: 'canvas', canvas }
}

/** "作品": generated images and videos plus canvas projects. */
export function collectWorks(
  assets: StudioAsset[],
  canvases: StudioCanvas[]
): LibraryItem[] {
  return [
    ...assets
      .filter((asset) => asset.kind === 'work' && !asset.deletedAt)
      .map(assetItem),
    ...canvases.filter((canvas) => !canvas.deletedAt).map(canvasItem),
  ]
}

/** "素材": files the user uploaded. */
export function collectMaterials(assets: StudioAsset[]): LibraryItem[] {
  return assets
    .filter((asset) => asset.kind === 'material' && !asset.deletedAt)
    .map(assetItem)
}

/** "收藏": favourite works, materials, canvases and templates. */
export function collectFavorites(
  assets: StudioAsset[],
  canvases: StudioCanvas[],
  templates: StudioTemplate[],
  favoriteTemplateIds: string[]
): LibraryItem[] {
  const favoriteTemplates = new Set(favoriteTemplateIds)
  return [
    ...assets
      .filter((asset) => asset.favorite && !asset.deletedAt)
      .map(assetItem),
    ...canvases
      .filter((canvas) => canvas.favorite && !canvas.deletedAt)
      .map(canvasItem),
    ...templates
      .filter((template) => favoriteTemplates.has(template.id))
      .map((template): LibraryItem => ({
        key: `template:${template.id}`,
        type: 'template',
        template,
      })),
  ]
}

/** "回收站": deleted assets and canvases, most recently deleted first. */
export function collectTrash(
  assets: StudioAsset[],
  canvases: StudioCanvas[]
): LibraryItem[] {
  const deleted: { item: LibraryItem; deletedAt: number }[] = []
  for (const asset of assets) {
    if (asset.deletedAt) {
      deleted.push({ item: assetItem(asset), deletedAt: asset.deletedAt })
    }
  }
  for (const canvas of canvases) {
    if (canvas.deletedAt) {
      deleted.push({ item: canvasItem(canvas), deletedAt: canvas.deletedAt })
    }
  }
  return deleted
    .sort((a, b) => b.deletedAt - a.deletedAt)
    .map((entry) => entry.item)
}

export function libraryItemKind(item: LibraryItem): LibraryItemKind {
  return item.type === 'asset' ? item.asset.mediaType : item.type
}

export function libraryItemName(
  item: LibraryItem,
  translate: Translate
): string {
  if (item.type === 'asset') return item.asset.name
  if (item.type === 'canvas') return item.canvas.name
  return translate(item.template.title)
}

/** Creation time in milliseconds; a template's publication date. */
export function libraryItemTime(item: LibraryItem): number {
  if (item.type === 'asset') return item.asset.createdAt
  if (item.type === 'canvas') return item.canvas.createdAt
  return Date.parse(item.template.publishedAt) || 0
}

/** Models that produced the listed works, for the model filter. */
export function libraryModels(items: LibraryItem[]): string[] {
  const models = new Set<string>()
  for (const item of items) {
    const model = item.type === 'asset' ? item.asset.recipe?.model : undefined
    if (model) models.add(model)
  }
  return [...models].sort((a, b) => a.localeCompare(b))
}

function rangeStart(range: LibraryTimeRange, now: number): number {
  if (range === 'today') return new Date(now).setHours(0, 0, 0, 0)
  if (range === '7d') return now - 7 * DAY
  if (range === '30d') return now - 30 * DAY
  return Number.NEGATIVE_INFINITY
}

function searchableText(item: LibraryItem, translate: Translate): string {
  const name = libraryItemName(item, translate)
  if (item.type === 'asset') {
    return `${name}\n${item.asset.recipe?.prompt ?? ''}`
  }
  if (item.type === 'template') return `${name}\n${item.template.prompt}`
  return name
}

export function filterLibraryItems(
  items: LibraryItem[],
  filters: Omit<LibraryFilters, 'sort'>,
  now: number,
  translate: Translate
): LibraryItem[] {
  const query = filters.query.trim().toLowerCase()
  const start = rangeStart(filters.time, now)
  return items.filter((item) => {
    if (filters.type !== 'all' && libraryItemKind(item) !== filters.type) {
      return false
    }
    if (filters.model) {
      if (item.type !== 'asset' || item.asset.recipe?.model !== filters.model) {
        return false
      }
    }
    if (libraryItemTime(item) < start) return false
    if (!query) return true
    return searchableText(item, translate).toLowerCase().includes(query)
  })
}

export function sortLibraryItems(
  items: LibraryItem[],
  sort: LibrarySort,
  translate: Translate
): LibraryItem[] {
  return [...items].sort((a, b) => {
    if (sort === 'name') {
      return libraryItemName(a, translate).localeCompare(
        libraryItemName(b, translate)
      )
    }
    const order = libraryItemTime(a) - libraryItemTime(b)
    return sort === 'oldest' ? order : -order
  })
}

/** Split selected keys into the records the stores operate on. */
export function selectionTargets(
  items: LibraryItem[],
  selected: string[]
): { assets: StudioAsset[]; canvasIds: string[] } {
  const keys = new Set(selected)
  const assets: StudioAsset[] = []
  const canvasIds: string[] = []
  for (const item of items) {
    if (!keys.has(item.key)) continue
    if (item.type === 'asset') assets.push(item.asset)
    if (item.type === 'canvas') canvasIds.push(item.canvas.id)
  }
  return { assets, canvasIds }
}

export function isMaterialFile(file: { type: string }): boolean {
  return /^(image|video|audio)\//.test(file.type)
}
