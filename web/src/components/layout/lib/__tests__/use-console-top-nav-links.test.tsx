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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, it } from 'vitest'

import { useAuthStore } from '@/stores/auth-store'

import type { TopNavLink } from '../../types'
import { useConsoleTopNavLinks } from '../use-console-top-nav-links'

const links: TopNavLink[] = [
  { title: 'Home', href: '/' },
  { title: 'Console', href: '/dashboard' },
  { title: 'Image', href: '/image' },
  { title: 'Pricing', href: '/pricing' },
]

let client: QueryClient

function visibleLinks(sidebarModules?: string) {
  client.setQueryData(['status'], { SidebarModulesAdmin: sidebarModules })
  const wrapper = (props: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{props.children}</QueryClientProvider>
  )
  return renderHook(() => useConsoleTopNavLinks(links), {
    wrapper,
  }).result.current.map((link) => link.href)
}

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
})

afterEach(() => {
  client.clear()
  useAuthStore.getState().auth.reset()
})

it('drops header links that the console sidebar already shows', () => {
  expect(visibleLinks()).toEqual(['/', '/pricing'])
})

it('keeps a header link whose sidebar entry the site has hidden', () => {
  expect(
    visibleLinks(JSON.stringify({ chat: { enabled: true, image: false } }))
  ).toEqual(['/', '/image', '/pricing'])
})
