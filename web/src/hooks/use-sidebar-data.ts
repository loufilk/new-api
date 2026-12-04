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
  Activity,
  Box,
  ClipboardList,
  CreditCard,
  FileText,
  FlaskConical,
  Image as ImageIcon,
  Key,
  LayoutDashboard,
  LifeBuoy,
  ListTodo,
  PlugZap,
  Radio,
  Receipt,
  ServerCog,
  Settings,
  ShieldCheck,
  Ticket,
  User,
  Users,
  Wallet,
  Workflow,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import type { SidebarBadges, SidebarData } from '@/components/layout/types'
import { applySidebarNavigationExtensions } from '@/extensions'
import { useCanvasSiteUrl } from '@/features/canvas-link/hooks/use-canvas-site-url'
import { useStatus } from '@/hooks/use-status'
import { isAgentWorkspaceUser } from '@/lib/agent-permissions'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

/**
 * Root navigation groups for the application sidebar.
 *
 * These are shown when the URL does not match any nested sidebar view
 * registered in `layout/lib/sidebar-view-registry.ts`.
 */
export function useSidebarData(badges: SidebarBadges = {}): SidebarData {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  // A different session may change navigation while this tab is in the background.
  const { status } = useStatus(Boolean(user))
  const canvasSiteUrl = useCanvasSiteUrl(Boolean(user))
  const invoiceVisibility = status?.customer_invoice_center_visible
  const showInvoiceCenter =
    invoiceVisibility === undefined
      ? status?.customer_invoice_enabled === true
      : invoiceVisibility === true
  const agentGroups: SidebarData['navGroups'] = isAgentWorkspaceUser(user)
    ? [
        {
          id: 'agent',
          title: t('Agent'),
          items: [
            {
              title: t('Agent Overview'),
              url: '/agent-platform',
              icon: Users,
            },
            {
              title: t('Redemption Code Center'),
              url: '/redemption-codes?view=center',
              icon: Ticket,
            },
            {
              title: t('Redemption Code Records'),
              url: '/redemption-codes?view=records',
              icon: ClipboardList,
            },
          ],
        },
      ]
    : []

  const sidebar: SidebarData = {
    navGroups: [
      ...agentGroups,
      {
        id: 'chat',
        title: t('Chat'),
        items: [
          {
            title: t('Text Generation'),
            url: '/playground',
            icon: FlaskConical,
          },
          {
            title: t('Image Generation'),
            url: '/image',
            icon: ImageIcon,
          },
          {
            title: t('Third-party'),
            icon: PlugZap,
            type: 'chat-presets',
          },
        ],
      },
      {
        id: 'general',
        title: t('General'),
        items: [
          {
            title: t('Overview'),
            url: '/dashboard/overview',
            icon: Activity,
          },
          {
            title: t('Dashboard'),
            url: '/dashboard/models',
            icon: LayoutDashboard,
          },
          {
            title: t('API Keys'),
            url: '/keys',
            icon: Key,
          },
          {
            title: t('Usage Logs'),
            url: '/usage-logs/common',
            icon: FileText,
          },
          {
            title: t('Audit Logs'),
            url: '/usage-logs/audit',
            icon: ClipboardList,
          },
          {
            title: t('Task Logs'),
            url: '/usage-logs/task',
            activeUrls: ['/usage-logs/drawing'],
            configUrls: ['/usage-logs/drawing', '/usage-logs/task'],
            icon: ListTodo,
          },
        ],
      },
      {
        id: 'personal',
        title: t('Personal'),
        items: [
          {
            title: t('Wallet'),
            url: '/wallet',
            icon: Wallet,
          },
          ...(status?.account_pool_enabled === true
            ? [
                {
                  title: t('pool.title'),
                  url: '/account-pool',
                  icon: ServerCog,
                },
              ]
            : []),
          ...(user
            ? [
                {
                  title: t('intelligence.title'),
                  url: '/intelligence',
                  icon: FlaskConical,
                },
              ]
            : []),
          {
            title: t('Invitation Rewards'),
            url: '/affiliate',
            icon: Users,
          },
          ...(user && showInvoiceCenter
            ? [
                {
                  title: t('Invoice center'),
                  url: '/invoice',
                  icon: Receipt,
                },
              ]
            : []),
          {
            title: t('Support Center'),
            url: '/support',
            icon: LifeBuoy,
          },
          {
            title: t('Profile'),
            url: '/profile',
            icon: User,
          },
          {
            title: t('Security & Access'),
            url: '/security',
            icon: ShieldCheck,
          },
        ],
      },
      {
        id: 'admin',
        title: t('Admin'),
        items: [
          {
            title: t('Channels'),
            url: '/channels',
            icon: Radio,
          },
          {
            title: t('Models'),
            url: '/model-management/metadata',
            icon: Box,
          },
          {
            title: t('Users'),
            url: '/users',
            icon: Users,
          },
          {
            title: t('Redemption Codes'),
            url: '/redemption-codes',
            icon: Ticket,
          },
          {
            title: t('Agent management'),
            url: '/agent-platform/finance',
            icon: Users,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('Invoice Management', { defaultValue: '开票管理' }),
            url: '/invoice-management',
            icon: Receipt,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('Subscriptions'),
            url: '/subscriptions',
            icon: CreditCard,
          },
          {
            title: t('System Info'),
            url: '/system-info',
            icon: ServerCog,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('Plugins'),
            url: '/task-plugins',
            icon: PlugZap,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('Request processing'),
            url: '/request-processing',
            icon: Workflow,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('System Settings'),
            url: '/system-settings/site',
            activeUrls: ['/system-settings'],
            icon: Settings,
            requiredRole: ROLE.SUPER_ADMIN,
            // Model pricing lives in System Settings.
            badge: badges.modelPricing,
          },
        ],
      },
    ],
  }

  return applySidebarNavigationExtensions(sidebar, {
    isAuthenticated: Boolean(user),
    role: user?.role,
    canvasSiteUrl,
  })
}
