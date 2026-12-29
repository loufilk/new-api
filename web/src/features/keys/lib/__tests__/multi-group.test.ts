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

import {
  chooseLowestRates,
  draftFromGroupRoutes,
  EMPTY_MULTI_GROUP,
  sharedModels,
  toggleGroup,
  toGroupRoutes,
  updateGroupRoute,
  type MultiGroupDraft,
} from '../multi-group'

const catalogue = new Map([
  ['a', ['only-a', 'shared']],
  ['b', ['only-b', 'shared']],
])
const save = (draft: MultiGroupDraft, offered = catalogue) =>
  toGroupRoutes(draft, sharedModels(draft, offered))
const both = toggleGroup(toggleGroup(EMPTY_MULTI_GROUP, 'a'), 'b')

describe('one group answers each model of a key', () => {
  test('two whole groups write the shared model down for the first added group', () => {
    expect(sharedModels(both, catalogue)).toEqual([
      { model: 'shared', owner: 'a', groups: ['a', 'b'] },
    ])
    expect(save(both)).toEqual([
      { group: 'a', all: true, models: ['shared'] },
      { group: 'b', all: true, models: [] },
    ])
  })

  test('a group picked for this very model wins over a whole group until the customer chooses', () => {
    const draft = updateGroupRoute(both, {
      group: 'b',
      all: false,
      models: ['shared'],
    })
    expect(save(draft)).toEqual([
      { group: 'a', all: true, models: [] },
      { group: 'b', all: false, models: ['shared'] },
    ])
    const chosen = { ...draft, owners: new Map([['shared', 'a']]) }
    expect(save(chosen)).toEqual([
      { group: 'a', all: true, models: ['shared'] },
      { group: 'b', all: false, models: [] },
    ])
  })

  test('the lowest rate takes every shared model and an equal rate keeps the current group', () => {
    const shared = sharedModels(both, catalogue)
    const cheaper = chooseLowestRates(
      both,
      shared,
      new Map([
        ['a', 1],
        ['b', 0.5],
      ])
    )
    expect(save(cheaper)[1].models).toEqual(['shared'])
    const equal = chooseLowestRates(
      both,
      shared,
      new Map([
        ['a', 1],
        ['b', 1],
      ])
    )
    expect(save(equal)[0].models).toEqual(['shared'])
  })

  test('a saved choice survives while its group does not list the model', () => {
    const draft = draftFromGroupRoutes([
      { group: 'a', all: true, models: ['shared'] },
      { group: 'b', all: true, models: [] },
    ])
    const outage = new Map([
      ['a', ['only-a']],
      ['b', ['only-b', 'shared']],
    ])
    expect(sharedModels(draft, outage)[0]).toMatchObject({ owner: 'a' })
    expect(save(draft, outage)).toEqual([
      { group: 'a', all: true, models: ['shared'] },
      { group: 'b', all: true, models: [] },
    ])
  })

  test('removing a group forgets its choices and hands the model to the remaining one', () => {
    const draft = { ...both, owners: new Map([['shared', 'b']]) }
    const left = toggleGroup(draft, 'b')
    expect(left.owners.size).toBe(0)
    expect(save(left)).toEqual([{ group: 'a', all: true, models: [] }])
  })

  test('restricted groups never save the same model twice', () => {
    const draft = draftFromGroupRoutes([
      { group: 'a', all: false, models: ['shared', 'only-a'] },
      { group: 'b', all: false, models: ['only-b'] },
    ])
    const next = updateGroupRoute(draft, {
      group: 'b',
      all: false,
      models: ['shared', 'only-b'],
    })
    expect(save(next)).toEqual([
      { group: 'a', all: false, models: ['only-a', 'shared'] },
      { group: 'b', all: false, models: ['only-b'] },
    ])
  })
})
