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
/** Settings pages that were merged into another page keep their old address. */
const MOVED_SECTIONS: Record<string, string> = {
  'auth/bot-protection': '/system-settings/auth/basic-auth',
  'auth/custom-oauth': '/system-settings/auth/oauth',
  'content/account-pool': '/system-settings/site/sidebar-modules',
  'content/dashboard': '/system-settings/operations/statistics',
  'content/support-email': '/system-settings/operations/email',
  'models/model-deployment': '/system-settings/models/global',
  'operations/alerts': '/system-settings/operations/statistics',
  'operations/update-checker': '/system-settings/operations/behavior',
  'security/token-limits': '/system-settings/security/rate-limit',
  'site/notice': '/system-settings/content/announcements',
}

export function movedSettingsSection(
  group: string,
  section: string
): string | undefined {
  return MOVED_SECTIONS[`${group}/${section}`]
}
