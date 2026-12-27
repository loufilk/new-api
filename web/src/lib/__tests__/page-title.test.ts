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
import { expect, test } from 'vitest'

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
