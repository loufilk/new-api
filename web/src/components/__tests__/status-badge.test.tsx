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
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it } from 'vitest'

import { StatusBadge } from '../status-badge'

afterEach(cleanup)

it('identity labels share one neutral colour so colour only means state', () => {
  render(
    <>
      <StatusBadge label='default' autoColor='default' />
      <StatusBadge label='vip' autoColor='vip' />
      <StatusBadge label='Failed' variant='danger' />
    </>
  )
  const classOf = (label: string) =>
    screen.getByText(label).closest('[data-slot="status-badge"]')?.className ??
    screen.getByText(label).className
  expect(classOf('default')).toBe(classOf('vip'))
  expect(classOf('Failed')).not.toBe(classOf('vip'))
})
