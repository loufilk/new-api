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
/**
 * Every system settings page and the blocks it shows as tabs. A block keeps the
 * address it has always had, `/system-settings/<area>/<section>`, so existing
 * links and bookmarks open the right tab.
 *
 * The sidebar, the search and the routes read this list, so it must never
 * import what a block displays: that would put every settings form into the
 * first download of each visitor.
 */
export const SETTINGS_PAGES = [
  {
    id: 'site',
    group: 'Site',
    titleKey: 'Site details',
    blocks: [{ address: 'site/system-info', titleKey: 'Site details' }],
  },
  {
    id: 'menus',
    group: 'Site',
    titleKey: 'Menus',
    blocks: [
      { address: 'site/header-navigation', titleKey: 'Header navigation' },
      { address: 'site/sidebar-modules', titleKey: 'Sidebar modules' },
    ],
  },
  {
    id: 'announcements',
    group: 'Site',
    titleKey: 'Announcements',
    blocks: [{ address: 'content/announcements', titleKey: 'Announcements' }],
  },
  {
    id: 'api-and-faq',
    group: 'Site',
    titleKey: 'API addresses & FAQ',
    blocks: [
      { address: 'content/api-info', titleKey: 'API Addresses' },
      { address: 'content/faq', titleKey: 'FAQ' },
      { address: 'content/uptime-kuma', titleKey: 'Uptime Kuma' },
    ],
  },
  {
    id: 'email',
    group: 'Site',
    titleKey: 'Email & Notifications',
    blocks: [
      { address: 'operations/email', titleKey: 'Email & Notifications' },
    ],
  },
  {
    id: 'sign-in',
    group: 'Customers & billing',
    titleKey: 'Login & registration',
    blocks: [
      { address: 'auth/basic-auth', titleKey: 'Basic Authentication' },
      { address: 'auth/oauth', titleKey: 'OAuth Integrations' },
      { address: 'auth/passkey', titleKey: 'Passkey Authentication' },
    ],
  },
  {
    id: 'payments',
    group: 'Customers & billing',
    titleKey: 'Receiving payments',
    blocks: [
      { address: 'billing/payment', titleKey: 'Payment Gateway' },
      { address: 'billing/currency', titleKey: 'Currency & Display' },
    ],
  },
  {
    id: 'promotions',
    group: 'Customers & billing',
    titleKey: 'Promotions',
    blocks: [
      {
        address: 'billing/new-user-benefit',
        titleKey: 'New user recharge benefit',
      },
      { address: 'billing/checkin', titleKey: 'Check-in Rewards' },
      { address: 'billing/invitation', titleKey: 'Invitation Rewards' },
    ],
  },
  {
    id: 'billing-rules',
    group: 'Customers & billing',
    titleKey: 'Billing rules',
    blocks: [{ address: 'billing/quota', titleKey: 'Billing rules' }],
  },
  {
    id: 'reliability',
    group: 'Stability & safety',
    titleKey: 'Retries & auto-disable',
    blocks: [
      { address: 'request-policies/routing', titleKey: 'Sessions and retries' },
      { address: 'request-policies/health', titleKey: 'Channel health' },
    ],
  },
  {
    id: 'limits',
    group: 'Stability & safety',
    titleKey: 'Access limits',
    blocks: [{ address: 'security/rate-limit', titleKey: 'Access limits' }],
  },
  {
    id: 'filtering',
    group: 'Stability & safety',
    titleKey: 'Content filtering',
    blocks: [
      { address: 'request-policies/filtering', titleKey: 'Content filtering' },
    ],
  },
  {
    id: 'model-compatibility',
    group: 'Advanced',
    titleKey: 'Model compatibility',
    blocks: [
      { address: 'models/global', titleKey: 'General' },
      { address: 'models/claude', titleKey: 'Claude' },
      { address: 'models/gemini', titleKey: 'Gemini' },
      { address: 'models/grok', titleKey: 'Grok' },
    ],
  },
  {
    id: 'logs',
    group: 'Advanced',
    titleKey: 'Logs & statistics',
    blocks: [
      { address: 'operations/logs', titleKey: 'Logs' },
      { address: 'operations/statistics', titleKey: 'Statistics' },
    ],
  },
  {
    id: 'canvas-and-drawing',
    group: 'Advanced',
    titleKey: 'Canvas & drawing',
    blocks: [
      { address: 'auth/canvas', titleKey: 'Canvas subsite' },
      { address: 'content/drawing', titleKey: 'Drawing' },
    ],
  },
  {
    id: 'server',
    group: 'Advanced',
    titleKey: 'Server',
    blocks: [
      { address: 'operations/performance', titleKey: 'Performance' },
      { address: 'operations/worker', titleKey: 'Worker Proxy' },
      { address: 'security/ssrf', titleKey: 'SSRF Protection' },
      { address: 'models/model-deployment', titleKey: 'Model Deployment' },
      { address: 'operations/behavior', titleKey: 'System maintenance' },
    ],
  },
] as const satisfies readonly SettingsPage[]

export type SettingsPage = {
  id: string
  group: string
  titleKey: string
  blocks: readonly { address: string; titleKey: string }[]
}

export type SettingsBlockAddress =
  (typeof SETTINGS_PAGES)[number]['blocks'][number]['address']

/** The blocks of one settings area, for example `'basic-auth' | 'oauth'`. */
export type SettingsSectionId<
  Area extends string,
  Address = SettingsBlockAddress,
> = Address extends `${Area}/${infer Section}` ? Section : never

/** Settings that were merged or moved keep their old address. */
const MOVED: Record<string, string> = {
  'auth/bot-protection': '/system-settings/auth/basic-auth',
  'auth/custom-oauth': '/system-settings/auth/oauth',
  'billing/group-pricing': '/groups',
  'billing/model-pricing': '/model-management/pricing',
  'billing/speed': '/system-info?tab=speed-billing',
  'content/account-pool': '/system-settings/site/sidebar-modules',
  'content/dashboard': '/system-settings/operations/statistics',
  'content/support-email': '/system-settings/operations/email',
  'models/channel-affinity': '/system-settings/request-policies/routing',
  'models/routing-reliability': '/system-settings/request-policies/routing',
  'operations/alerts': '/system-settings/operations/statistics',
  'operations/monitoring': '/system-settings/request-policies/health',
  'operations/update-checker': '/system-settings/operations/behavior',
  'security/sensitive-words': '/system-settings/request-policies/filtering',
  'security/token-limits': '/system-settings/security/rate-limit',
  'site/notice': '/system-settings/content/announcements',
}

export function settingsUrl(address: string): string {
  return `/system-settings/${address}`
}

/** Finds the page that shows a block, by address or by the whole URL path. */
export function findSettingsPage(
  addressOrPath: string
): SettingsPage | undefined {
  const address = addressOrPath
    .replace(/^\/system-settings\//, '')
    .replace(/\/$/, '')
  return SETTINGS_PAGES.find((page) =>
    page.blocks.some((block) => block.address === address)
  )
}

/** Where an address that is not a block of its own leads now. */
export function movedSettingsUrl(area: string, section?: string): string {
  // The old category landing pages should not follow the order of
  // tabs in the new navigation.
  if (!section && area === 'billing') return settingsUrl('billing/quota')
  if (!section && area === 'operations') {
    return settingsUrl('operations/behavior')
  }
  const moved = section && MOVED[`${area}/${section}`]
  if (moved) return moved
  const pages: readonly SettingsPage[] = SETTINGS_PAGES
  const blocks = pages.flatMap((page) => page.blocks)
  const sameArea = blocks.find((block) => block.address.startsWith(`${area}/`))
  return settingsUrl((sameArea ?? blocks[0]).address)
}
