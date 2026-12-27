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
export type Announcement = {
  id: number
  content: string
  publishDate: string
  type: 'default' | 'ongoing' | 'success' | 'warning' | 'error'
  extra?: string
  /** Set when the announcement reports a problem with this public group. */
  group?: string
}

export const ANNOUNCEMENT_LIMIT = 100
export const ANNOUNCEMENTS_OPTION_KEY = 'console_setting.announcements'

/** The server refuses more than 256 KiB for all announcements together. */
export function exceedsAnnouncementLimit(announcements: Announcement[]) {
  const value = JSON.stringify(announcements)
  return new TextEncoder().encode(value).byteLength > 256 * 1024
}
