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
/** Longest prefix first within a section; the first match wins. */
const PAGE_TITLES: readonly (readonly [string, string])[] = [
  ['/dashboard/overview', 'Overview'],
  ['/dashboard', 'Dashboard'],
  ['/keys', 'API Keys'],
  ['/usage-logs/audit', 'Audit Logs'],
  ['/usage-logs/task', 'Task Logs'],
  ['/usage-logs/drawing', 'Drawing Logs'],
  ['/usage-logs', 'Usage Logs'],
  ['/usage', 'Check a key'],
  ['/channel-status', 'Channel status'],
  ['/channels', 'Channels'],
  ['/health', 'Channel status'],
  ['/status', 'Channel status'],
  ['/playground', 'Text Generation'],
  ['/image', 'Image Generation'],
  ['/wallet', 'Wallet'],
  ['/account-pool', 'pool.title'],
  ['/affiliate', 'Invitation Rewards'],
  ['/invoice-management', 'Invoice Management'],
  ['/invoice', 'Invoice center'],
  ['/support', 'Support Center'],
  ['/profile', 'Profile'],
  ['/security', 'Security & Access'],
  ['/model-management', 'Models'],
  ['/users', 'Users'],
  ['/redemption-codes', 'Redemption Codes'],
  ['/agent-platform/finance', 'Agent management'],
  ['/agent-platform', 'Agent Overview'],
  ['/subscriptions', 'Subscriptions'],
  ['/system-info', 'System Info'],
  ['/task-plugins', 'Plugins'],
  ['/request-processing', 'Request processing'],
  ['/system-settings', 'System Settings'],
  ['/partner-application-management', 'Partner applications'],
  ['/partner', 'Partner application'],
  ['/pricing', 'Model Square'],
  ['/rankings', 'Rankings'],
  ['/help', 'Docs'],
  ['/changelog', 'Changelog'],
  ['/about', 'About'],
  ['/privacy-policy', 'Privacy Policy'],
  ['/privacy', 'Privacy Policy'],
  ['/user-agreement', 'User Agreement'],
  ['/terms', 'User Agreement'],
  ['/sign-in', 'Sign in'],
  ['/sign-up', 'Sign up'],
  ['/register', 'Sign up'],
  ['/forgot-password', 'Forgot password'],
  ['/reset', 'Reset password'],
]

/**
 * The translation key of a page's name. Never derived from the address itself:
 * titles stay in the browser history, and some addresses carry private names.
 */
export function pageTitleKey(pathname: string): string | undefined {
  return PAGE_TITLES.find(
    ([prefix]) =>
      pathname === prefix ||
      pathname.startsWith(`${prefix}/`) ||
      (prefix === '/partner' && pathname.startsWith('/partner-'))
  )?.[1]
}

function pagePath(pathname: string): string {
  const path = pathname.replace(/\/+$/, '')
  try {
    return decodeURIComponent(path)
  } catch {
    return path
  }
}

const servedPath = pagePath(window.location.pathname)
const servedTitle = document.querySelector<HTMLMetaElement>(
  'meta[property="og:title"]'
)?.content

/**
 * The title the server wrote for the address this visit started on. Only public
 * pages have one, so it can name a guide or a model.
 */
export function servedPageTitle(pathname: string): string | undefined {
  return pagePath(pathname) === servedPath ? servedTitle : undefined
}
