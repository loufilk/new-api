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
import type { AnnouncementItem } from '@/features/dashboard/types'

export type ChangelogMonth = {
  /** `2026-12`, or `undated` for entries without a usable date. */
  key: string
  /** First day of the month, for display. */
  date?: Date
  items: AnnouncementItem[]
}

function publishedAt(item: AnnouncementItem): number {
  return item.publishDate ? new Date(item.publishDate).getTime() : Number.NaN
}

/** Newest month first, newest entry first; undated entries go last. */
export function groupByMonth(
  items: readonly AnnouncementItem[]
): ChangelogMonth[] {
  const months = new Map<string, ChangelogMonth>()
  const undated: AnnouncementItem[] = []
  const dated = items.filter((item) => {
    if (!Number.isNaN(publishedAt(item))) return true
    undated.push(item)
    return false
  })
  for (const item of dated.sort((a, b) => publishedAt(b) - publishedAt(a))) {
    const day = new Date(publishedAt(item))
    const key = `${day.getFullYear()}-${String(day.getMonth() + 1).padStart(2, '0')}`
    const month = months.get(key)
    if (month) month.items.push(item)
    else {
      months.set(key, {
        key,
        date: new Date(day.getFullYear(), day.getMonth(), 1),
        items: [item],
      })
    }
  }
  const result = [...months.values()]
  if (undated.length > 0) result.push({ key: 'undated', items: undated })
  return result
}
