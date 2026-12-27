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
import { t } from 'i18next'
import { Activity, ClipboardCheck, Handshake } from 'lucide-react'

import type { NavGroup } from '@/components/layout/types'
import { ROLE } from '@/lib/roles'

import type { NavigationExtension } from '../navigation'
import type { SidebarNavigationExtension } from '../sidebar-navigation'
import { partnerManagementAccess } from './partners/permissions'

export const CHUANAPI_PUBLIC_HOME = 'https://chuanapi.com/'

/** Web-home quickstart URL that used to be the Docs destination. */
export const CHUANAPI_LEGACY_QUICKSTART_DOCS =
  'https://chuanapi.com/docs/quickstart/'

const LEGACY_QUICKSTART_URLS = new Set([
  CHUANAPI_LEGACY_QUICKSTART_DOCS,
  'https://chuanapi.com/docs/quickstart',
  'https://chuanapi.com/#quickstart',
  'https://chuanapi.com#quickstart',
])

export const chuanapiToolsNavigationExtension: NavigationExtension = {
  id: 'chuanapi/tools-navigation',
  apply(links, context) {
    const enabled = context.status?.account_pool_enabled === true
    const result = links.filter(
      (link) =>
        link.href !== '/model-monitor' &&
        (enabled || link.href !== '/account-pool') &&
        link.href !== '/intelligence'
    )
    const additions = [
      { title: t('pool.title'), href: '/account-pool' },
      // Signed-in visitors already have both entries in the console sidebar.
      ...(!context.isAuthenticated &&
      result.some((link) => link.href === '/dashboard') &&
      !result.some((link) =>
        ['/partner', '/partner-apply', '/partner-applications'].includes(
          link.href
        )
      )
        ? [{ title: t('Partner application'), href: '/partner' }]
        : []),
    ].filter(
      (link) =>
        (enabled || link.href !== '/account-pool') &&
        !result.some((existing) => existing.href === link.href)
    )
    const docsIndex = result.findIndex((link) => link.href === '/help')
    result.splice(docsIndex < 0 ? result.length : docsIndex, 0, ...additions)
    return result
  },
}

export const chuanapiSidebarNavigationExtension: SidebarNavigationExtension = {
  id: 'chuanapi/sidebar-navigation',
  apply(sidebar, context) {
    if (!context.isAuthenticated) return sidebar

    const status = {
      title: t('Channel status'),
      url: '/channel-status',
      icon: Activity,
    }
    const hasUrl = (group: NavGroup, url: string) =>
      group.items.some((item) => 'url' in item && item.url === url)
    const general = sidebar.navGroups.find((group) => group.id === 'general')
    // Group status belongs next to the keys it helps to choose.
    const nextToKeys = Boolean(general && hasUrl(general, '/keys'))

    return {
      ...sidebar,
      navGroups: sidebar.navGroups.map((group) => {
        if (
          nextToKeys &&
          group.id === 'general' &&
          !hasUrl(group, status.url)
        ) {
          return {
            ...group,
            items: group.items.flatMap((item) =>
              'url' in item && item.url === '/keys' ? [item, status] : [item]
            ),
          }
        }
        if (group.id === 'personal') {
          const additions = [
            ...(nextToKeys ? [] : [status]),
            {
              title: t('Partner application'),
              url: '/partner-applications',
              icon: Handshake,
            },
          ].filter((link) => !hasUrl(group, link.url))
          return additions.length
            ? { ...group, items: [...group.items, ...additions] }
            : group
        }

        if (
          group.id === 'admin' &&
          partnerManagementAccess(context.user).open
        ) {
          const hasPartnerManagement = group.items.some(
            (item) =>
              'url' in item && item.url === '/partner-application-management'
          )
          return hasPartnerManagement
            ? group
            : {
                ...group,
                items: [
                  ...group.items,
                  {
                    title: t('Partner applications'),
                    url: '/partner-application-management',
                    icon: ClipboardCheck,
                    requiredRole: ROLE.ADMIN,
                  },
                ],
              }
        }

        return group
      }),
    }
  },
}

export const chuanapiNavigationExtension: NavigationExtension = {
  id: 'chuanapi/navigation',
  publicHomeUrl: CHUANAPI_PUBLIC_HOME,
  apply(links) {
    return links.map((link) => {
      if (link.href === '/') {
        return {
          ...link,
          href: CHUANAPI_PUBLIC_HOME,
          documentNavigation: true,
        }
      }

      // The New API documentation lives inside the SPA: keep /help internal
      // and treat every legacy marketing quickstart entry as the same page.
      if (link.href === '/help' || LEGACY_QUICKSTART_URLS.has(link.href)) {
        return {
          ...link,
          href: '/help',
          documentNavigation: false,
          external: false,
        }
      }

      return { ...link }
    })
  },
}
