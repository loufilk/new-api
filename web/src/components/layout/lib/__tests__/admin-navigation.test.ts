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
import { expect, it } from 'vitest'

import type { NavGroup } from '../../types'
import { arrangeAdminNavigation } from '../admin-navigation'

const t = ((key: string) => key) as TFunction

function group(id: string, urls: string[]): NavGroup {
  return { id, title: id, items: urls.map((url) => ({ title: url, url })) }
}

function layout(groups: NavGroup[]) {
  return groups.map((entry) => [
    entry.id,
    entry.items.map((item) => ('url' in item ? item.url : '')),
  ])
}

it('puts management before personal entries and splits it by task', () => {
  const arranged = arrangeAdminNavigation(
    [
      group('chat', ['/playground']),
      group('general', ['/dashboard/overview']),
      group('personal', ['/wallet', '/support']),
      group('admin', ['/system-info', '/users', '/channels']),
    ],
    t
  )
  expect(layout(arranged)).toEqual([
    ['general', ['/dashboard/overview']],
    ['admin', ['/channels']],
    ['admin-customers', ['/users', '/support']],
    ['admin-system', ['/system-info']],
    ['personal', ['/wallet']],
    ['chat', ['/playground']],
  ])
})

it('keeps an unknown management entry visible and omits empty sections', () => {
  const arranged = arrangeAdminNavigation(
    [group('admin', ['/new-extension-page'])],
    t
  )
  expect(layout(arranged)).toEqual([['admin', ['/new-extension-page']]])
})

it('leaves support with personal entries when there is no management group', () => {
  const groups = [group('personal', ['/wallet', '/support'])]
  expect(layout(arrangeAdminNavigation(groups, t))).toEqual([
    ['personal', ['/wallet', '/support']],
  ])
})
