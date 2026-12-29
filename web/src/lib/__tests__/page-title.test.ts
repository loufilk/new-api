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
import { afterEach, expect, test, vi } from 'vitest'

import { pageTitleKey } from '../page-title'

test.each([
  ['/dashboard/overview', 'Overview'],
  ['/dashboard/models', 'Dashboard'],
  ['/usage-logs/audit', 'Audit Logs'],
  ['/usage-logs/common', 'Usage Logs'],
  ['/usage', 'Check a key'],
  ['/channels', 'Channels'],
  ['/channel-status', 'Channel status'],
  ['/partner-applications', 'Partner application'],
  ['/partner-application-management', 'Partner applications'],
  ['/invoice', 'Invoice center'],
  ['/', undefined],
  ['/unknown', undefined],
])('%s is named %s', (path, title) => {
  expect(pageTitleKey(path)).toBe(title)
})

test('a private model name in the address never reaches the title', () => {
  expect(pageTitleKey('/pricing/secret-model')).toBe('Model Square')
})

afterEach(() => {
  document.head.innerHTML = ''
  window.history.replaceState(null, '', '/')
})

async function openedOn(path: string, title?: string) {
  window.history.replaceState(null, '', path)
  if (title) {
    document.head.innerHTML = `<meta property="og:title" content="${title}">`
  }
  vi.resetModules()
  return (await import('../page-title')).servedPageTitle
}

test('the title the server wrote stays with the address it was written for', async () => {
  const servedPageTitle = await openedOn(
    '/pricing/vendor%2Fmodel/',
    'vendor/model API'
  )
  expect(servedPageTitle('/pricing/vendor/model')).toBe('vendor/model API')
  expect(servedPageTitle('/pricing')).toBeUndefined()
})

test('a page the server did not describe has no title of its own', async () => {
  const servedPageTitle = await openedOn('/pricing/secret-model')
  expect(servedPageTitle('/pricing/secret-model')).toBeUndefined()
})
