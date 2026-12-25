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
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} from '@tanstack/react-router'
import { expect, it } from 'vitest'

import { Route as EnterpriseRoute } from './enterprise'
import { Route as PrivacyRoute } from './privacy'
import { Route as RefundRoute } from './refund'
import { Route as StatusRoute } from './status'
import { Route as TermsRoute } from './terms'

// The public home page and older versions of the site link to these addresses.
it.each([
  ['/terms', TermsRoute, '/user-agreement'],
  ['/refund', RefundRoute, '/user-agreement'],
  ['/privacy', PrivacyRoute, '/privacy-policy'],
  ['/status', StatusRoute, '/health'],
  ['/enterprise', EnterpriseRoute, '/support'],
])('%s opens an existing page', async (from, route, to) => {
  const root = createRootRoute()
  const router = createRouter({
    routeTree: root.addChildren([
      createRoute({
        getParentRoute: () => root,
        path: from,
        beforeLoad: () => {
          void route.options.beforeLoad?.({} as never)
        },
      }),
      createRoute({ getParentRoute: () => root, path: to }),
    ]),
    history: createMemoryHistory({ initialEntries: [from] }),
  })
  await router.load()
  expect(router.state.location.pathname).toBe(to)
})
