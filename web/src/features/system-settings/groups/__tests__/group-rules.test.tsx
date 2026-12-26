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
import { cleanup, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { GroupRules } from '../group-rules'
import {
  hasInvalidRules,
  parseRules,
  serializeRules,
  type GroupRulesOptions,
} from '../group-rules-model'
import { conflict, groupsData, renderSettings } from './fixtures'

const visibilityKey = 'group_ratio_setting.group_special_usable_group'
const options: GroupRulesOptions = {
  GroupGroupRatio: '{"default": {"gpt-main": 0.30, "private": 0.8}}',
  [visibilityKey]: '{"default":{"+:private":"VIP text","-:gpt-main":"remove"}}',
  AutoGroups: '["default"]',
  MaxTokenAutoGroups: '5',
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('stored rules', () => {
  it('survive parsing and writing, the older description included', () => {
    const written = serializeRules(parseRules(options))
    expect(JSON.parse(written.GroupGroupRatio)).toEqual({
      default: { 'gpt-main': 0.3, private: 0.8 },
    })
    expect(JSON.parse(written[visibilityKey])).toEqual({
      default: { '+:private': 'VIP text', '-:gpt-main': 'remove' },
    })
  })

  it('reject two rules for the same pair of groups', () => {
    const draft = parseRules(options)
    expect(hasInvalidRules(draft)).toBe(false)
    expect(
      hasInvalidRules({
        ...draft,
        visibility: [
          ...draft.visibility,
          { ...draft.visibility[0], id: 'copy', visible: false },
        ],
      })
    ).toBe(true)
  })
})

it('sends only the changed setting with the exact value it was based on', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { applied_options: {} } },
  })
  const { user } = renderSettings(
    <GroupRules data={groupsData()} options={options} active />
  )
  expect(screen.getByRole('button', { name: 'Save rules' })).toBeDisabled()
  await user.click(screen.getAllByRole('button', { name: 'Delete rule 2' })[0])
  await user.click(screen.getByRole('button', { name: 'Save rules' }))
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith('/api/option/group-rename', {
      renames: [],
      options: { GroupGroupRatio: '{"default":{"gpt-main":0.3}}' },
      expected: { GroupGroupRatio: options.GroupGroupRatio },
    })
  )
})

it('a refused save keeps the draft and its original baseline', async () => {
  const post = vi.spyOn(api, 'post').mockRejectedValue(conflict)
  const { user, rerender } = renderSettings(
    <GroupRules data={groupsData()} options={options} active />
  )
  await user.click(screen.getAllByRole('button', { name: 'Delete rule 2' })[0])
  await user.click(screen.getByRole('button', { name: 'Save rules' }))
  await waitFor(() => expect(post).toHaveBeenCalledOnce())

  // The page reads the newer settings while the draft is still open.
  const newer = { ...options, GroupGroupRatio: '{"private":{"default":2}}' }
  rerender(<GroupRules data={groupsData()} options={newer} active />)
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Save rules' })).toBeEnabled()
  )
  await user.click(screen.getByRole('button', { name: 'Save rules' }))
  await waitFor(() => expect(post).toHaveBeenCalledTimes(2))
  expect(post.mock.calls[1]).toEqual(post.mock.calls[0])

  await user.click(screen.getByRole('button', { name: 'Discard' }))
  expect(
    screen.getAllByRole('textbox', { name: 'Rate multiplier' })
  ).toHaveLength(1)
  expect(screen.getByRole('textbox', { name: 'Rate multiplier' })).toHaveValue(
    '2'
  )
})
