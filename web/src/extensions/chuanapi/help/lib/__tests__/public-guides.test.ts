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
import { Marked } from 'marked'
import { expect, it } from 'vitest'

import { orderedGuides } from '../../content/nav'

// The server puts this copy of the guides into the pages it sends, so search
// engines that do not run scripts can read them. After editing a guide, run
// this test with `vitest run -u` to refresh the file.
it('keeps the guides the server sends equal to the ones shown here', async () => {
  const markdown = new Marked()
  const guides = orderedGuides.map(({ slug, title, description, body }) => ({
    slug,
    title,
    description,
    html: markdown.parse(body, { async: false }).trim(),
  }))
  await expect(`${JSON.stringify(guides, null, 2)}\n`).toMatchFileSnapshot(
    '../../../../../../../modules/chuanapi/console/public_guides.json'
  )
})
