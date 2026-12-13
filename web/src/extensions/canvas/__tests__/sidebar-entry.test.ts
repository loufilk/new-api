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
import { expect, test } from 'vitest'

import type { SidebarData } from '@/components/layout/types'
import type { AuthUser } from '@/stores/auth-store'

import { canvasSidebarNavigationExtension } from '..'

const sidebar: SidebarData = {
  navGroups: [{ id: 'chat', title: 'Chat', items: [] }],
}

function canvasEntry(
  user: AuthUser | null,
  siteUrl = 'https://canvas.example'
) {
  const result = canvasSidebarNavigationExtension.apply(sidebar, {
    isAuthenticated: Boolean(user),
    user,
    canvasSiteUrl: siteUrl,
  })
  const item = result.navGroups[0].items[0]
  return item && 'url' in item ? String(item.url) : undefined
}

test('canvas entry carries the signed-in account so the canvas can drop a session of another account', () => {
  const user = { id: 26120, username: 'member', role: 1 } as AuthUser

  expect(canvasEntry(user)).toBe(
    'https://canvas.example/api/auth/enter?user=26120'
  )
})

test('canvas entry is hidden when no account is signed in', () => {
  expect(canvasEntry(null)).toBeUndefined()
})
