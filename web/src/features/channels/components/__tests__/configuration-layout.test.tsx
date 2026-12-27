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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { expect, test } from 'vitest'

import { Input } from '@/components/ui/input'

import {
  ChannelAdvancedBlock,
  ChannelFormBlock,
} from '../drawers/channel-form-block'

function LayoutHarness(props: { configured?: string[]; hasError?: boolean }) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <ChannelFormBlock title='Basics'>
        <Input aria-label='Name' />
      </ChannelFormBlock>
      <ChannelAdvancedBlock
        open={open}
        onOpenChange={setOpen}
        configured={props.configured ?? []}
        hasError={props.hasError ?? false}
      >
        <Input aria-label='Proxy' defaultValue='saved-proxy' />
      </ChannelAdvancedBlock>
    </>
  )
}

test('a block is a region named after its heading', () => {
  render(<LayoutHarness />)
  expect(screen.getByRole('region', { name: 'Basics' })).toContainElement(
    screen.getByRole('textbox', { name: 'Name' })
  )
})

test('keyboard users open and close the advanced block without losing the draft', async () => {
  const user = userEvent.setup()
  render(<LayoutHarness />)
  expect(
    screen.queryByRole('textbox', { name: 'Proxy' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('textbox', { name: 'Name' }))
  await user.tab()
  const trigger = screen.getByRole('button', { name: 'Advanced' })
  expect(trigger).toHaveFocus()
  await user.keyboard('{Enter}')
  expect(trigger).toHaveAttribute('aria-expanded', 'true')

  const proxy = screen.getByRole('textbox', { name: 'Proxy' })
  await user.clear(proxy)
  await user.type(proxy, 'draft-proxy')
  await user.click(trigger)
  expect(proxy).not.toBeVisible()
  await user.click(trigger)
  expect(screen.getByRole('textbox', { name: 'Proxy' })).toHaveValue(
    'draft-proxy'
  )
})

test('the closed advanced block names what is set and marks an error', () => {
  const view = render(<LayoutHarness />)
  const trigger = screen.getByRole('button', { name: 'Advanced' })
  expect(trigger).toHaveAccessibleDescription(
    'Most channels need no changes here'
  )
  view.rerender(
    <LayoutHarness configured={['Pass-through', 'Override Rules']} hasError />
  )
  expect(trigger).toHaveAccessibleDescription(
    'Set: Pass-through · Override Rules'
  )
  expect(screen.getByRole('img', { name: 'Error' })).toBeVisible()
})
