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
import type { TFunction } from 'i18next'

import type { NavGroup, NavItem } from '../types'

const SUPPORT_URLS = new Set(['/support'])

const CUSTOMER_URLS = new Set([
  '/users',
  '/redemption-codes',
  '/subscriptions',
  '/agent-platform/finance',
  '/invoice-management',
  '/partner-application-management',
])

const SYSTEM_URLS = new Set([
  '/system-info',
  '/task-plugins',
  '/request-processing',
  '/system-settings/site',
])

/** Where each root group goes for an administrator; others keep their order. */
const ADMIN_GROUP_ORDER = [
  'general',
  'admin',
  'admin-customers',
  'admin-system',
  'agent',
  'personal',
  'chat',
]

function hasUrl(item: NavItem, urls: ReadonlySet<string>): boolean {
  return 'url' in item && typeof item.url === 'string' && urls.has(item.url)
}

/**
 * Administrators run the site from this sidebar, so management comes before
 * their own wallet and playground. The single `admin` group is split by task;
 * entries without a known home (new or extension items) stay in the first one.
 * Support tickets are customer work for them, so they join the customer entries.
 *
 * This only arranges already authorized entries. Visibility and role checks
 * have been applied by the caller.
 */
export function arrangeAdminNavigation(
  groups: NavGroup[],
  t: TFunction
): NavGroup[] {
  const hasAdminGroup = groups.some((group) => group.id === 'admin')
  const support = groups
    .filter((group) => hasAdminGroup && group.id === 'personal')
    .flatMap((group) =>
      group.items.filter((item) => hasUrl(item, SUPPORT_URLS))
    )
  const arranged = groups.flatMap((group) => {
    if (group.id === 'personal' && support.length > 0) {
      const items = group.items.filter((item) => !support.includes(item))
      return items.length > 0 ? [{ ...group, items }] : []
    }
    if (group.id !== 'admin') return [group]
    const customers = [
      ...group.items.filter((item) => hasUrl(item, CUSTOMER_URLS)),
      ...support,
    ]
    const system = group.items.filter((item) => hasUrl(item, SYSTEM_URLS))
    const upstream = group.items.filter(
      (item) => !customers.includes(item) && !system.includes(item)
    )
    return [
      { id: 'admin', title: t('Upstream & models'), items: upstream },
      {
        id: 'admin-customers',
        title: t('Customers & revenue'),
        items: customers,
      },
      { id: 'admin-system', title: t('System'), items: system },
    ].filter((section) => section.items.length > 0)
  })
  const position = (group: NavGroup) => {
    const index = ADMIN_GROUP_ORDER.indexOf(group.id ?? '')
    return index < 0 ? ADMIN_GROUP_ORDER.length : index
  }
  return [...arranged].sort((a, b) => position(a) - position(b))
}
