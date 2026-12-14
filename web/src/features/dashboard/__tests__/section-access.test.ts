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
import { afterEach, expect, test } from 'vitest'

import { ROLE } from '@/lib/roles'
import { Route } from '@/routes/_authenticated/dashboard/$section'
import { useAuthStore } from '@/stores/auth-store'

afterEach(() => useAuthStore.getState().auth.reset())

function enter(section: string, role: number) {
  useAuthStore.getState().auth.setUser({ id: 7, username: 'fixture', role })
  const guard = Route.options.beforeLoad as (args: {
    params: { section: string }
  }) => unknown
  return guard({ params: { section } })
}

test.each([ROLE.USER, 5])(
  'role %i is redirected before the user analytics page mounts',
  (role) => {
    expect(() => enter('users', role)).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({ to: '/403' }),
      })
    )
  }
)

test.each([ROLE.ADMIN, ROLE.SUPER_ADMIN])(
  'role %i can still enter user analytics',
  (role) => expect(() => enter('users', role)).not.toThrow()
)

test.each(['overview', 'models', 'flow'])(
  'ordinary users keep the %s dashboard',
  (section) => expect(() => enter(section, ROLE.USER)).not.toThrow()
)

test('an unknown section still falls back to the overview', () => {
  expect(() => enter('missing', ROLE.USER)).toThrow(
    expect.objectContaining({
      options: expect.objectContaining({
        to: '/dashboard/$section',
        params: { section: 'overview' },
      }),
    })
  )
})
