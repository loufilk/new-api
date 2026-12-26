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
import { createInstance } from 'i18next'
import { expect, test } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'

import { renderAuditContent } from '../format'

test.each([
  [
    'option.group_settings.update',
    { group: 'vip', ratio: 0.8 },
    '修改分组 vip（倍率 0.8）',
  ],
  ['option.group_settings.delete', { group: 'vip' }, '删除分组 vip'],
  ['option.group_rename', {}, '修改分组标识'],
])(
  'names the group action %s in the audit log',
  async (action, params, text) => {
    const i18n = createInstance()
    await i18n.init({ lng: 'zh', resources: { en, zh } })

    expect(renderAuditContent({ op: { action, params } }, i18n.t)).toBe(text)
  }
)
