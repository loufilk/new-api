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
import { fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { assert, expect, test } from 'vitest'

import { GroupRatioVisualEditor } from '../group-ratio-visual-editor'

function PricingFixture() {
  const [settings, setSettings] = useState<Record<string, string>>({
    GroupRatio: '{"default":1}',
    TopupGroupRatio: '{}',
    UserUsableGroups: '{}',
  })
  return (
    <>
      <GroupRatioVisualEditor
        section='pricing'
        onSectionChange={() => {}}
        defaultUseAutoGroupField={null}
        groupRatio={settings.GroupRatio}
        topupGroupRatio={settings.TopupGroupRatio}
        userUsableGroups={settings.UserUsableGroups}
        groupGroupRatio='{}'
        autoGroups='[]'
        maxTokenAutoGroupsField={null}
        groupSpecialUsableGroup='{}'
        onChange={(field, value) =>
          setSettings((current) => ({ ...current, [field]: value }))
        }
      />
      <output aria-label='Saved ratios'>{JSON.stringify(settings)}</output>
    </>
  )
}

test.each([
  ['GroupRatio', 0],
  ['TopupGroupRatio', 1],
] as const)(
  '%s preserves typed decimals and accepts them as valid numeric ratios',
  async (key, index) => {
    const user = userEvent.setup()
    render(<PricingFixture />)
    const row = screen.getByDisplayValue('default').closest('tr')
    assert(row)
    const input = within(row).getAllByRole('spinbutton')[
      index
    ] as HTMLInputElement
    fireEvent.change(input, { target: { value: '0.0' } })
    expect(input.value).toBe('0.0')
    await user.clear(input)
    await user.type(input, '0.04')
    expect(input).toHaveValue(0.04)
    await user.tab()
    expect(input.checkValidity()).toBe(true)
    const saved = JSON.parse(
      screen.getByRole('status', { name: 'Saved ratios' }).textContent ?? '{}'
    )
    expect(JSON.parse(saved[key])).toEqual({ default: 0.04 })
    await user.clear(input)
    await user.type(input, '0.0001')
    expect(input).toHaveValue(0.0001)
    expect(input.checkValidity()).toBe(true)
    await user.clear(input)
    await user.type(input, '0.00001')
    expect(input.validity.stepMismatch).toBe(true)
    await user.clear(input)
    await user.type(input, '-0.04')
    expect(input.validity.rangeUnderflow).toBe(true)
  }
)

test('base-rate editing changes only configured group rates, not ACL-only or top-up-only entries', () => {
  const writes: Array<[string, string]> = []
  render(
    <GroupRatioVisualEditor
      section='pricing'
      workspacePanel='pricing'
      onSectionChange={() => {}}
      defaultUseAutoGroupField={null}
      groupRatio='{"default":2}'
      userUsableGroups='{"private-availability":"Private"}'
      topupGroupRatio='{"prepaid":0.5}'
      groupGroupRatio='{}'
      autoGroups='[]'
      groupSpecialUsableGroup='{}'
      maxTokenAutoGroupsField={null}
      onChange={(field, value) => writes.push([field, value])}
    />
  )
  const table = within(screen.getByRole('table', { name: 'Pricing groups' }))
  expect(table.queryByText('private-availability')).toBeNull()
  expect(table.queryByText('prepaid')).toBeNull()
  fireEvent.change(table.getByRole('spinbutton', { name: 'Ratio' }), {
    target: { value: '0' },
  })
  expect(writes.map(([key]) => key)).toEqual(['GroupRatio'])
  expect(JSON.parse(writes[0][1])).toEqual({ default: 0 })
})

test('advanced edits leave reference-only rows unpriced until a base rate is entered', () => {
  const writes = new Map<string, string>()
  render(
    <GroupRatioVisualEditor
      section='pricing'
      workspacePanel='advanced'
      onSectionChange={() => {}}
      defaultUseAutoGroupField={null}
      groupRatio='{"default":2}'
      userUsableGroups='{"invite":"Invite"}'
      topupGroupRatio='{"prepaid":0.5}'
      groupGroupRatio='{}'
      autoGroups='[]'
      groupSpecialUsableGroup='{}'
      maxTokenAutoGroupsField={null}
      onPricingValidityChange={() => {}}
      onChange={(field, value) => writes.set(field, value)}
    />
  )
  const row = screen.getByDisplayValue('prepaid').closest('tr')
  assert(row)
  const price = within(row).getByRole('spinbutton', { name: 'Ratio' })
  expect(price).toHaveValue(null)
  fireEvent.change(within(row).getByRole('spinbutton', { name: 'Top-up ratio' }), {
    target: { value: '0.25' },
  })
  expect(JSON.parse(writes.get('GroupRatio') ?? 'null')).toEqual({ default: 2 })
  expect(JSON.parse(writes.get('UserUsableGroups') ?? 'null')).toEqual({
    invite: 'Invite',
  })
  expect(JSON.parse(writes.get('TopupGroupRatio') ?? 'null')).toEqual({
    prepaid: 0.25,
  })
  fireEvent.change(price, { target: { value: '0' } })
  expect(JSON.parse(writes.get('GroupRatio') ?? 'null')).toEqual({
    default: 2,
    prepaid: 0,
  })
})
