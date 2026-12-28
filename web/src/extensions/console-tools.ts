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
import type { QueryClient, QueryKey } from '@tanstack/react-query'
import type { LinkProps } from '@tanstack/react-router'
import type { ComponentType, ReactNode } from 'react'

import type { AuthUser } from '@/stores/auth-store'

export type ModelTestAvailability = { enabled: boolean }

type ConsolePageLoader = () => Promise<{ default: () => ReactNode }>

export type OpenWorkEntry = { id: number; title: string; detail: string }

/** Applications of one kind that wait for the signed-in administrator. */
export type OpenWorkSource = {
  key: string
  countKey?: string
  /** Changes with the account, and starts like the queries of the page. */
  queryKey: QueryKey
  load: (
    signal: AbortSignal,
    locale: string | undefined
  ) => Promise<{ total: number; entries: OpenWorkEntry[] }>
  /** Translation key with {{count}}. */
  label: string
  /** The page with the complete list. */
  page: LinkProps['to']
  /** Reviews one entry without leaving the current page. */
  Review: ComponentType<{ id: number; onClose: () => void }>
}

export type ConsoleToolsExtension = {
  id: string
  accountPoolPage: () => ReactNode
  accountPoolDiagnostics: () => ReactNode
  verifyAccountPoolAccess: (client: QueryClient) => Promise<boolean>
  affiliatePage: () => ReactNode
  loadInvoicePage: ConsolePageLoader
  loadInvoiceManagementPage: ConsolePageLoader
  loadPartnerApplicationPage: ConsolePageLoader
  canOpenPartnerManagement: (user: AuthUser | null | undefined) => boolean
  loadPartnerApplicationManagementPage: ConsolePageLoader
  loadOpenWork: () => Promise<{
    default: (user: AuthUser) => OpenWorkSource[]
  }>
}

let consoleToolsExtension: ConsoleToolsExtension | null = null

export function setConsoleToolsExtension(extension: ConsoleToolsExtension) {
  if (consoleToolsExtension !== null) {
    throw new Error('frontend console tools extension is already configured')
  }
  consoleToolsExtension = Object.freeze({ ...extension })
}

export function extensionConsoleTools(): ConsoleToolsExtension {
  if (consoleToolsExtension === null) {
    throw new Error('frontend console tools extension is not configured')
  }
  return consoleToolsExtension
}
