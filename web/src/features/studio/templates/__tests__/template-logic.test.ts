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
import { describe, expect, test } from 'vitest'

import type { StudioTemplate } from '../../types'
import { STUDIO_TEMPLATES } from '../data'
import {
  filterTemplates,
  instantiateTemplateDocument,
  recipeFromTemplate,
  sortTemplates,
  visibleTemplateCategories,
} from '../lib/template-logic'

function template(patch: Partial<StudioTemplate>): StudioTemplate {
  return {
    id: 'a',
    kind: 'image',
    category: 'ecommerce',
    title: 'Clean product shot',
    description: 'A plain background',
    prompt: '纯白背景',
    suitedModel: 'gpt-image',
    ratio: '1:1',
    resolution: '1k',
    count: 1,
    materials: [],
    cover: ['#fff', '#000'],
    recommended: 1,
    publishedAt: '2026-01-01',
    ...patch,
  }
}

function many(count: number, patch: Partial<StudioTemplate>): StudioTemplate[] {
  return Array.from({ length: count }, (_, index) =>
    template({ ...patch, id: `${patch.category}-${patch.kind}-${index}` })
  )
}

const identity = (key: string) => key

describe('visibleTemplateCategories', () => {
  test('hides a category that holds fewer templates than the minimum', () => {
    const templates = [
      ...many(4, { kind: 'image', category: 'marketing' }),
      ...many(3, { kind: 'image', category: 'logo' }),
    ]

    expect(visibleTemplateCategories(templates, 'image', 4)).toEqual([
      'marketing',
    ])
  })

  test('counts each tab separately', () => {
    const templates = [
      ...many(2, { kind: 'image', category: 'drama' }),
      ...many(2, { kind: 'video', category: 'drama' }),
    ]

    expect(visibleTemplateCategories(templates, 'video', 4)).toEqual([])
  })

  test('lists categories in the product order, not in data order', () => {
    const templates = [
      ...many(4, { kind: 'image', category: 'education' }),
      ...many(4, { kind: 'image', category: 'ecommerce' }),
    ]

    expect(visibleTemplateCategories(templates, 'image', 4)).toEqual([
      'ecommerce',
      'education',
    ])
  })

  test('shows every authored category of the official templates', () => {
    expect(visibleTemplateCategories(STUDIO_TEMPLATES, 'image')).toHaveLength(7)
    expect(visibleTemplateCategories(STUDIO_TEMPLATES, 'video')).toEqual([
      'ecommerce',
      'marketing',
      'drama',
    ])
    expect(visibleTemplateCategories(STUDIO_TEMPLATES, 'canvas')).toEqual([
      'ecommerce',
    ])
  })
})

describe('filterTemplates', () => {
  const templates = [
    template({ id: 'shot', title: 'Clean product shot', prompt: '纯白背景' }),
    template({
      id: 'poster',
      category: 'marketing',
      title: 'Launch poster',
      prompt: '蓝紫渐变',
    }),
    template({ id: 'clip', kind: 'video', title: 'Product clip' }),
  ]

  test('keeps only the templates of the current tab', () => {
    const result = filterTemplates(templates, {
      kind: 'video',
      category: 'all',
      query: '',
      translate: identity,
    })

    expect(result.map((item) => item.id)).toEqual(['clip'])
  })

  test('narrows to the chosen category', () => {
    const result = filterTemplates(templates, {
      kind: 'image',
      category: 'marketing',
      query: '',
      translate: identity,
    })

    expect(result.map((item) => item.id)).toEqual(['poster'])
  })

  test('matches the translated title, ignoring case and outer spaces', () => {
    const result = filterTemplates(templates, {
      kind: 'image',
      category: 'all',
      query: '  上市 ',
      translate: (key) => (key === 'Launch poster' ? '新品上市海报' : key),
    })

    expect(result.map((item) => item.id)).toEqual(['poster'])
  })

  test('matches the prompt text', () => {
    const result = filterTemplates(templates, {
      kind: 'image',
      category: 'all',
      query: '纯白',
      translate: identity,
    })

    expect(result.map((item) => item.id)).toEqual(['shot'])
  })
})

describe('sortTemplates', () => {
  const templates = [
    template({ id: 'old-top', recommended: 9, publishedAt: '2026-01-01' }),
    template({ id: 'new-low', recommended: 1, publishedAt: '2026-03-01' }),
    template({ id: 'mid', recommended: 5, publishedAt: '2026-02-01' }),
  ]

  test('puts the most recommended first', () => {
    expect(
      sortTemplates(templates, 'recommended').map((item) => item.id)
    ).toEqual(['old-top', 'mid', 'new-low'])
  })

  test('puts the most recently published first', () => {
    expect(sortTemplates(templates, 'newest').map((item) => item.id)).toEqual([
      'new-low',
      'mid',
      'old-top',
    ])
  })

  test('leaves the input array untouched', () => {
    sortTemplates(templates, 'newest')

    expect(templates[0].id).toBe('old-top')
  })
})

describe('recipeFromTemplate', () => {
  test('picks the first available model that matches the suited family', () => {
    const recipe = recipeFromTemplate(template({}), [
      { name: 'flux-pro' },
      { name: 'GPT-Image-1' },
      { name: 'gpt-image-2' },
    ])

    expect(recipe?.model).toBe('GPT-Image-1')
  })

  test('leaves the model empty when no available model matches', () => {
    expect(
      recipeFromTemplate(template({}), [{ name: 'flux-pro' }])?.model
    ).toBe('')
  })

  test('builds a text-to-video recipe with the template duration', () => {
    const recipe = recipeFromTemplate(
      template({
        kind: 'video',
        suitedModel: 'sora',
        ratio: '16:9',
        resolution: '720p',
        count: undefined,
        duration: 10,
      }),
      [{ name: 'sora-2' }]
    )

    expect(recipe).toEqual({
      kind: 'video',
      mode: 'text',
      prompt: '纯白背景',
      model: 'sora-2',
      ratio: '16:9',
      resolution: '720p',
      duration: 10,
      audio: false,
    })
  })

  test('returns nothing for a canvas template', () => {
    expect(recipeFromTemplate(template({ kind: 'canvas' }), [])).toBeNull()
  })
})

describe('instantiateTemplateDocument', () => {
  test('gives nodes fresh ids and keeps the edges connected to them', () => {
    const source = STUDIO_TEMPLATES.find((item) => item.kind === 'canvas')
    const document = source?.document ?? { nodes: [], edges: [] }
    let next = 0

    const copy = instantiateTemplateDocument(document, () => `fresh-${next++}`)

    const ids = copy.nodes.map((node) => node.id)
    expect(ids).toEqual(document.nodes.map((_, index) => `fresh-${index}`))
    expect(copy.edges.map((edge) => [edge.source, edge.target])).toEqual(
      document.edges.map((_, index) => [`fresh-${index}`, `fresh-${index + 1}`])
    )
    expect(copy.nodes[0].data).not.toBe(document.nodes[0].data)
  })
})

describe('official templates', () => {
  test('every template has a unique id', () => {
    const ids = STUDIO_TEMPLATES.map((item) => item.id)

    expect(new Set(ids).size).toBe(ids.length)
  })

  test('every canvas template carries a connected document of 2 to 4 nodes', () => {
    const canvases = STUDIO_TEMPLATES.filter((item) => item.kind === 'canvas')

    expect(canvases).toHaveLength(4)
    for (const canvas of canvases) {
      const nodes = canvas.document?.nodes ?? []
      expect(nodes.length).toBeGreaterThanOrEqual(2)
      expect(nodes.length).toBeLessThanOrEqual(4)
      expect(canvas.document?.edges).toHaveLength(nodes.length - 1)
    }
  })
})
