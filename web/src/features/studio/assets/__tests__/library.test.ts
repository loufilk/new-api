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

import type { StudioAsset, StudioCanvas, StudioTemplate } from '../../types'
import {
  collectFavorites,
  collectMaterials,
  collectTrash,
  collectWorks,
  filterLibraryItems,
  isMaterialFile,
  libraryModels,
  selectionTargets,
  sortLibraryItems,
  type LibraryFilters,
} from '../lib/library'

const NOW = new Date(2026, 10, 30, 15, 0, 0).getTime()
const HOUR = 60 * 60 * 1000
const DAY = 24 * HOUR

function asset(patch: Partial<StudioAsset>): StudioAsset {
  return {
    id: 'a',
    kind: 'work',
    mediaType: 'image',
    name: 'Asset',
    source: { type: 'url', url: 'https://example.com/a.png' },
    favorite: false,
    createdAt: NOW,
    updatedAt: NOW,
    ...patch,
  }
}

function canvas(patch: Partial<StudioCanvas>): StudioCanvas {
  return {
    id: 'c',
    name: 'Canvas',
    document: { nodes: [], edges: [] },
    favorite: false,
    createdAt: NOW,
    updatedAt: NOW,
    ...patch,
  }
}

function imageRecipe(model: string, prompt: string): StudioAsset['recipe'] {
  return {
    kind: 'image',
    mode: 'generate',
    prompt,
    model,
    ratio: '1:1',
    resolution: '1k',
    count: 1,
  }
}

const template: StudioTemplate = {
  id: 't1',
  kind: 'image',
  category: 'logo',
  title: 'Minimal symbol logo',
  description: '',
  prompt: '极简标志',
  suitedModel: 'gpt-image',
  ratio: '1:1',
  resolution: '1k',
  materials: [],
  cover: ['#fff', '#000'],
  recommended: 1,
  publishedAt: '2026-11-01',
}

const identity = (key: string) => key
const everything: Omit<LibraryFilters, 'sort'> = {
  type: 'all',
  model: '',
  time: 'all',
  query: '',
}
const keys = (items: { key: string }[]) => items.map((item) => item.key)

describe('collecting the tabs', () => {
  const assets = [
    asset({ id: 'work' }),
    asset({ id: 'material', kind: 'material', favorite: true }),
    asset({ id: 'binned', deletedAt: NOW - HOUR, favorite: true }),
  ]
  const canvases = [
    canvas({ id: 'live', favorite: true }),
    canvas({ id: 'gone', deletedAt: NOW }),
  ]

  test('works are generated assets and canvases that are not in the bin', () => {
    expect(keys(collectWorks(assets, canvases))).toEqual([
      'asset:work',
      'canvas:live',
    ])
  })

  test('materials are uploaded assets that are not in the bin', () => {
    expect(keys(collectMaterials(assets))).toEqual(['asset:material'])
  })

  test('favorites resolve template ids and skip unknown ones and binned items', () => {
    const result = collectFavorites(
      assets,
      canvases,
      [template],
      ['t1', 'removed-template']
    )

    expect(keys(result)).toEqual([
      'asset:material',
      'canvas:live',
      'template:t1',
    ])
  })

  test('the bin lists deleted assets and canvases, latest deletion first', () => {
    expect(keys(collectTrash(assets, canvases))).toEqual([
      'canvas:gone',
      'asset:binned',
    ])
  })
})

describe('filterLibraryItems', () => {
  const items = collectWorks(
    [
      asset({
        id: 'cat',
        name: 'Cat poster',
        recipe: imageRecipe('gpt-image-1', '一只橘猫'),
        createdAt: NOW - HOUR,
      }),
      asset({
        id: 'clip',
        mediaType: 'video',
        name: 'Clip',
        createdAt: NOW - 3 * DAY,
      }),
      asset({
        id: 'old',
        name: 'Old',
        recipe: imageRecipe('flux-pro', 'dog'),
        createdAt: NOW - 20 * DAY,
      }),
    ],
    [canvas({ id: 'board', name: 'Storyboard', createdAt: NOW - 40 * DAY })]
  )

  test('filters by type, treating canvases as their own type', () => {
    const canvasOnly = filterLibraryItems(
      items,
      { ...everything, type: 'canvas' },
      NOW,
      identity
    )
    const videoOnly = filterLibraryItems(
      items,
      { ...everything, type: 'video' },
      NOW,
      identity
    )

    expect(keys(canvasOnly)).toEqual(['canvas:board'])
    expect(keys(videoOnly)).toEqual(['asset:clip'])
  })

  test('filters by the model that produced the work', () => {
    const result = filterLibraryItems(
      items,
      { ...everything, model: 'flux-pro' },
      NOW,
      identity
    )

    expect(keys(result)).toEqual(['asset:old'])
  })

  test.each([
    ['today', ['asset:cat']],
    ['7d', ['asset:cat', 'asset:clip']],
    ['30d', ['asset:cat', 'asset:clip', 'asset:old']],
    ['all', ['asset:cat', 'asset:clip', 'asset:old', 'canvas:board']],
  ] as const)('time range %s keeps %j', (time, expected) => {
    const result = filterLibraryItems(
      items,
      { ...everything, time },
      NOW,
      identity
    )

    expect(keys(result)).toEqual(expected)
  })

  test('today starts at local midnight, not 24 hours ago', () => {
    const lastNight = collectWorks(
      [asset({ id: 'night', createdAt: NOW - 16 * HOUR })],
      []
    )

    expect(
      filterLibraryItems(
        lastNight,
        { ...everything, time: 'today' },
        NOW,
        identity
      )
    ).toEqual([])
  })

  test('searches names without regard to case', () => {
    const result = filterLibraryItems(
      items,
      { ...everything, query: ' STORY ' },
      NOW,
      identity
    )

    expect(keys(result)).toEqual(['canvas:board'])
  })

  test('searches the prompt of a work', () => {
    const result = filterLibraryItems(
      items,
      { ...everything, query: '橘猫' },
      NOW,
      identity
    )

    expect(keys(result)).toEqual(['asset:cat'])
  })

  test('searches a template by its translated title', () => {
    const favorites = collectFavorites([], [], [template], ['t1'])

    const result = filterLibraryItems(
      favorites,
      { ...everything, query: '极简图形' },
      NOW,
      (key) => (key === 'Minimal symbol logo' ? '极简图形标志' : key)
    )

    expect(keys(result)).toEqual(['template:t1'])
  })
})

describe('sortLibraryItems', () => {
  const items = collectWorks(
    [
      asset({ id: 'b', name: 'Beta', createdAt: NOW - 2 * DAY }),
      asset({ id: 'a', name: 'alpha', createdAt: NOW - DAY }),
    ],
    [canvas({ id: 'c', name: 'Gamma', createdAt: NOW - 3 * DAY })]
  )

  test('newest puts the latest creation first', () => {
    expect(keys(sortLibraryItems(items, 'newest', identity))).toEqual([
      'asset:a',
      'asset:b',
      'canvas:c',
    ])
  })

  test('oldest puts the earliest creation first', () => {
    expect(keys(sortLibraryItems(items, 'oldest', identity))).toEqual([
      'canvas:c',
      'asset:b',
      'asset:a',
    ])
  })

  test('name sorts alphabetically across assets and canvases', () => {
    expect(keys(sortLibraryItems(items, 'name', identity))).toEqual([
      'asset:a',
      'asset:b',
      'canvas:c',
    ])
  })
})

describe('library helpers', () => {
  test('libraryModels lists each producing model once, sorted', () => {
    const items = collectWorks(
      [
        asset({ id: '1', recipe: imageRecipe('gpt-image-1', '') }),
        asset({ id: '2', recipe: imageRecipe('flux-pro', '') }),
        asset({ id: '3', recipe: imageRecipe('gpt-image-1', '') }),
        asset({ id: '4' }),
      ],
      [canvas({})]
    )

    expect(libraryModels(items)).toEqual(['flux-pro', 'gpt-image-1'])
  })

  test('selectionTargets splits selected keys into assets and canvas ids', () => {
    const items = collectWorks(
      [asset({ id: '1' }), asset({ id: '2' })],
      [canvas({})]
    )

    const targets = selectionTargets(items, [
      'asset:2',
      'canvas:c',
      'asset:gone',
    ])

    expect(targets.assets.map((item) => item.id)).toEqual(['2'])
    expect(targets.canvasIds).toEqual(['c'])
  })

  test.each([
    ['image/png', true],
    ['video/mp4', true],
    ['audio/mpeg', true],
    ['application/pdf', false],
    ['', false],
  ])('isMaterialFile(%j) is %s', (type, expected) => {
    expect(isMaterialFile({ type })).toBe(expected)
  })
})
