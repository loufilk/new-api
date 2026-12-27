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

import { contactTitle, platformTitle, partnerPlatforms } from '../catalog'

it('keeps old stored platform/contact labels distinct from new choices', () => {
  const t = (value: string) => value
  expect(platformTitle('other', t)).toBe('Other')
  expect(platformTitle('custom', t)).toBe('Custom')
  expect(platformTitle('zhipu', t)).toBe('Zhipu')
  expect(platformTitle('zhipu-glm', t)).toBe('Zhipu GLM')
  expect(contactTitle('phone', t)).toBe('Phone')
  expect(contactTitle('telegram', t)).toBe('Telegram')
  expect(partnerPlatforms).not.toContain('other')
})
