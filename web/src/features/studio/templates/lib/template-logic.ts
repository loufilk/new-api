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
import { STUDIO_TEMPLATE_CATEGORY_MIN } from '../../constants'
import type {
  StudioCanvasDocument,
  StudioRecipe,
  StudioTemplate,
  StudioTemplateCategory,
  StudioTemplateKind,
} from '../../types'
import { STUDIO_TEMPLATE_CATEGORIES } from '../categories'

export type TemplateSort = 'recommended' | 'newest'
export type TemplateCategoryFilter = StudioTemplateCategory | 'all'

/**
 * Categories worth a chip in one tab: a category is listed only once it holds
 * `min` templates of that kind, so users never open a nearly empty category.
 */
export function visibleTemplateCategories(
  templates: StudioTemplate[],
  kind: StudioTemplateKind,
  min: number = STUDIO_TEMPLATE_CATEGORY_MIN
): StudioTemplateCategory[] {
  const counts = new Map<StudioTemplateCategory, number>()
  for (const template of templates) {
    if (template.kind !== kind) continue
    counts.set(template.category, (counts.get(template.category) ?? 0) + 1)
  }
  return STUDIO_TEMPLATE_CATEGORIES.map((category) => category.value).filter(
    (category) => (counts.get(category) ?? 0) >= min
  )
}

export function filterTemplates(
  templates: StudioTemplate[],
  criteria: {
    kind: StudioTemplateKind
    category: TemplateCategoryFilter
    query: string
    /** Titles and descriptions are i18n keys; search what the user reads. */
    translate: (key: string) => string
  }
): StudioTemplate[] {
  const query = criteria.query.trim().toLowerCase()
  return templates.filter((template) => {
    if (template.kind !== criteria.kind) return false
    if (
      criteria.category !== 'all' &&
      template.category !== criteria.category
    ) {
      return false
    }
    if (!query) return true
    return [
      criteria.translate(template.title),
      criteria.translate(template.description),
      template.prompt,
    ].some((text) => text.toLowerCase().includes(query))
  })
}

export function sortTemplates(
  templates: StudioTemplate[],
  sort: TemplateSort
): StudioTemplate[] {
  return [...templates].sort((a, b) => {
    if (sort === 'newest') {
      // ISO dates compare correctly as strings.
      return (
        b.publishedAt.localeCompare(a.publishedAt) ||
        b.recommended - a.recommended
      )
    }
    return (
      b.recommended - a.recommended ||
      b.publishedAt.localeCompare(a.publishedAt)
    )
  })
}

/**
 * The request a template stands for. `models` are the available models of the
 * template's kind; with no match the model stays empty and the editor keeps
 * its own default.
 */
export function recipeFromTemplate(
  template: StudioTemplate,
  models: { name: string }[]
): StudioRecipe | null {
  if (template.kind === 'canvas') return null
  const hint = template.suitedModel.toLowerCase()
  const model =
    models.find((item) => item.name.toLowerCase().includes(hint))?.name ?? ''
  if (template.kind === 'video') {
    return {
      kind: 'video',
      mode: 'text',
      prompt: template.prompt,
      model,
      ratio: template.ratio,
      resolution: template.resolution,
      duration: template.duration ?? 5,
      audio: false,
    }
  }
  return {
    kind: 'image',
    mode: 'generate',
    prompt: template.prompt,
    model,
    ratio: template.ratio,
    resolution: template.resolution,
    count: template.count ?? 1,
  }
}

/** A copy of a template document whose nodes and edges carry fresh ids. */
export function instantiateTemplateDocument(
  document: StudioCanvasDocument,
  createId: () => string
): StudioCanvasDocument {
  const ids = new Map(document.nodes.map((node) => [node.id, createId()]))
  return {
    nodes: document.nodes.map((node) => ({
      ...node,
      id: ids.get(node.id) ?? node.id,
      position: { ...node.position },
      data: { ...node.data },
    })),
    edges: document.edges.map((edge) => ({
      id: createId(),
      source: ids.get(edge.source) ?? edge.source,
      target: ids.get(edge.target) ?? edge.target,
    })),
  }
}
