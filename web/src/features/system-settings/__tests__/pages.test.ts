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
import { expect, it } from 'vitest'

import {
  findSettingsPage,
  movedSettingsUrl,
  SETTINGS_PAGES,
  settingsUrl,
} from '../pages'

const blocks = SETTINGS_PAGES.flatMap((page): string[] =>
  page.blocks.map((block) => block.address)
)

it('lists every block once', () => {
  expect(new Set(blocks).size).toBe(blocks.length)
})

it('keeps retired settings out of the list', () => {
  expect(blocks).toContain('content/announcements')
  expect(blocks).not.toContain('content/chat')
  expect(blocks).not.toContain('content/model-tests')
})

it.each([
  ['auth/bot-protection', 'auth/basic-auth'],
  ['auth/custom-oauth', 'auth/oauth'],
  ['content/account-pool', 'site/sidebar-modules'],
  ['content/dashboard', 'operations/statistics'],
  ['content/support-email', 'operations/email'],
  ['models/channel-affinity', 'request-policies/routing'],
  ['models/routing-reliability', 'request-policies/routing'],
  ['operations/alerts', 'operations/statistics'],
  ['operations/monitoring', 'request-policies/health'],
  ['operations/update-checker', 'operations/behavior'],
  ['security/sensitive-words', 'request-policies/filtering'],
  ['security/token-limits', 'security/rate-limit'],
  ['site/notice', 'content/announcements'],
])('the old address %s opens %s', (old, current) => {
  const [area, section] = old.split('/')
  expect(movedSettingsUrl(area, section)).toBe(settingsUrl(current))
  expect(findSettingsPage(current)).toBeDefined()
  expect(findSettingsPage(old)).toBeUndefined()
})

it.each([
  ['billing/group-pricing', '/groups'],
  ['billing/model-pricing', '/model-management/pricing'],
  ['billing/speed', '/system-info?tab=speed-billing'],
])('the old address %s leaves the settings for %s', (old, current) => {
  const [area, section] = old.split('/')
  expect(movedSettingsUrl(area, section)).toBe(current)
  expect(findSettingsPage(old)).toBeUndefined()
})

it('an address nobody knows opens a page that exists', () => {
  for (const area of ['auth', 'billing', 'request-policies', 'nowhere']) {
    for (const section of [undefined, 'nothing']) {
      const url = movedSettingsUrl(area, section)
      expect(findSettingsPage(url), url).toBeDefined()
    }
  }
  expect(movedSettingsUrl('billing')).toMatch('/system-settings/billing/')
})

it.each([
  ['auth', 'basic-auth'],
  ['billing', 'quota'],
  ['content', 'announcements'],
  ['models', 'global'],
  ['operations', 'behavior'],
  ['request-policies', 'routing'],
  ['security', 'rate-limit'],
  ['site', 'system-info'],
])('keeps the old default landing page for %s', (area, section) => {
  const path = settingsUrl([area, section].join('/'))
  expect(movedSettingsUrl(area)).toBe(path)
  expect(findSettingsPage(path)).toBeDefined()
})
