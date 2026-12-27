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
import {
  BookOpen,
  Bot,
  Calculator,
  CreditCard,
  Gauge,
  Gift,
  Info,
  LogIn,
  Mail,
  Megaphone,
  Menu,
  Palette,
  RotateCw,
  ScrollText,
  Server,
  ShieldCheck,
} from 'lucide-react'

import { SETTINGS_PAGES, settingsUrl } from '@/features/system-settings/pages'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import type { NavGroup, SidebarView } from '../types'

const PAGE_ICONS: Record<
  (typeof SETTINGS_PAGES)[number]['id'],
  React.ElementType
> = {
  site: Info,
  menus: Menu,
  announcements: Megaphone,
  'api-and-faq': BookOpen,
  email: Mail,
  'sign-in': LogIn,
  payments: CreditCard,
  promotions: Gift,
  'billing-rules': Calculator,
  reliability: RotateCw,
  limits: Gauge,
  filtering: ShieldCheck,
  'model-compatibility': Bot,
  logs: ScrollText,
  'canvas-and-drawing': Palette,
  server: Server,
}

/** One heading per kind of setting, with every page visible underneath. */
function getSystemSettingsNavGroups(t: TFunction): NavGroup[] {
  const role = useAuthStore.getState().auth.user?.role ?? 0
  if (role !== ROLE.SUPER_ADMIN) return []
  const headings = [...new Set(SETTINGS_PAGES.map((page) => page.group))]
  return headings.map((heading) => ({
    id: `settings-${heading}`,
    title: t(heading),
    items: SETTINGS_PAGES.filter((page) => page.group === heading).map(
      (page) => ({
        title: t(page.titleKey),
        url: settingsUrl(page.blocks[0].address),
        activeUrls: page.blocks.map((block) => settingsUrl(block.address)),
        icon: PAGE_ICONS[page.id],
      })
    ),
  }))
}

/**
 * Nested sidebar view for `/system-settings/*`.
 *
 * Activates the Vercel / Cloudflare-style drill-in sidebar:
 * the root navigation is replaced by the system administration
 * groups, with a "Back to Dashboard" affordance in the header.
 */
export const SYSTEM_SETTINGS_VIEW: SidebarView = {
  id: 'system-settings',
  pathPattern: /^\/system-settings(\/|$)/,
  parent: {
    to: '/dashboard/overview',
    label: 'Back to Dashboard',
  },
  getNavGroups: getSystemSettingsNavGroups,
}
