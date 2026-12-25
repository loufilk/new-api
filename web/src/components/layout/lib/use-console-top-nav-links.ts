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
import { useSidebarConfig } from '@/hooks/use-sidebar-config'
import { useSidebarData } from '@/hooks/use-sidebar-data'

import type { TopNavLink } from '../types'

/** Header destinations that open a sidebar entry under another address. */
const SIDEBAR_ALIASES: Record<string, string> = {
  '/dashboard': '/dashboard/overview',
  '/partner': '/partner-applications',
  '/partner-apply': '/partner-applications',
}

/**
 * The console sidebar already lists most header destinations. Keep only the
 * links it does not show, so an entry hidden from the sidebar by the site's
 * module settings stays reachable from the header.
 */
export function useConsoleTopNavLinks(links: TopNavLink[]): TopNavLink[] {
  const groups = useSidebarConfig(useSidebarData().navGroups)
  const sidebarUrls = new Set(
    groups.flatMap((group) =>
      group.id === 'admin'
        ? []
        : group.items.flatMap((item) => ('url' in item ? [item.url] : []))
    )
  )
  return links.filter(
    (link) => !sidebarUrls.has(SIDEBAR_ALIASES[link.href] ?? link.href)
  )
}
