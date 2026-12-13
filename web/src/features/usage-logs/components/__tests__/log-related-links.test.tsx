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
import { defaultParseSearch } from '@tanstack/react-router'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { LogRelatedLinks } from '../dialogs/log-related-links'

afterEach(() => {
  cleanup()
  useAuthStore.getState().auth.setUser(null)
})

it('opens only the selected identifiers without sending log context', () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  render(<LogRelatedLinks userId={42} channelId={173} />)
  for (const [label, path, id] of [
    ['User', '/users', '42'],
    ['Channel', '/channels', '173'],
  ]) {
    const link = screen.getByRole('link', {
      name: new RegExp(`${label} #${id}`),
    })
    const destination = new URL(
      link.getAttribute('href') ?? '',
      'https://example.test'
    )
    expect(destination.pathname).toBe(path)
    expect(defaultParseSearch(destination.search)).toEqual({ filter: id })
    expect(link).toHaveAttribute('target', '_blank')
    expect(link.getAttribute('rel')).toContain('noreferrer')
  }
})

it('does not offer channel navigation to an administrator without read access', () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 2, username: 'admin', role: ROLE.ADMIN })
  render(<LogRelatedLinks userId={5} channelId={4} />)
  expect(screen.getAllByRole('link')).toHaveLength(1)
  expect(screen.getByRole('link', { name: /User #5/ })).toBeVisible()
})

it('offers no lookup for a missing viewer or invalid IDs', () => {
  render(<LogRelatedLinks userId={7} channelId={12} />)
  expect(screen.queryAllByRole('link')).toHaveLength(0)
  cleanup()
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
  render(<LogRelatedLinks userId={0} channelId={-1} />)
  expect(screen.queryAllByRole('link')).toHaveLength(0)
})
