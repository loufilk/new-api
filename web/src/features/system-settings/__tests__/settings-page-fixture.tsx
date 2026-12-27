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
  createRouter,
  RouterContextProvider,
  useRouter,
} from '@tanstack/react-router'
import { screen } from '@testing-library/react'
import { useState, type ReactNode } from 'react'

import { PageFooterProvider } from '@/components/layout/components/page-footer'

import { SettingsPageProvider } from '../components/settings-page-context'
import { SettingsSaveProvider } from '../components/settings-save'

/**
 * What a settings page gives its sections: the header for their buttons and
 * the save bar at the bottom. Works inside a test's own router or without one.
 */
export function SettingsPageFixture(props: { children: ReactNode }) {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  const [footer, setFooter] = useState<HTMLDivElement | null>(null)
  const [ownRouter] = useState(() =>
    createRouter({
      routeTree: createRootRoute(),
      history: createMemoryHistory({ initialEntries: ['/'] }),
    })
  )
  const router = useRouter({ warn: false }) ?? ownRouter

  return (
    <RouterContextProvider router={router}>
      <div ref={setActions} />
      <PageFooterProvider container={footer}>
        <SettingsPageProvider actionsContainer={actions}>
          <SettingsSaveProvider>{props.children}</SettingsSaveProvider>
        </SettingsPageProvider>
      </PageFooterProvider>
      <div ref={setFooter} />
    </RouterContextProvider>
  )
}

/** The bar with Undo and Save. It only shows while there is something to save. */
// eslint-disable-next-line react-refresh/only-export-components
export function saveBar() {
  return screen.queryByRole('region', { name: 'Unsaved changes' })
}
