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
import type { QueryClient } from '@tanstack/react-query'
import type { TFunction } from 'i18next'

import { requireServerSuccess } from '@/lib/server-error-message'

import { getSystemOptions, updateSystemOption } from '../api'
import {
  ANNOUNCEMENTS_OPTION_KEY,
  ANNOUNCEMENT_LIMIT,
  exceedsAnnouncementLimit,
  type Announcement,
} from '../content/announcements'
import type { SystemOption } from '../types'
import { parseOptionList, putOptionListItem } from '../utils/option-list'
import type { GroupNoticeLevel, GroupsData, GroupSettings } from './api'

export function groupName(group: GroupSettings): string {
  return group.label || group.name
}

/** Announcements reach every visitor, so they may only name open groups. */
export function isPublicGroup(group: GroupSettings): boolean {
  return group.access === 'everyone'
}

/**
 * Groups customers could use instead, best first: the same platform, open to
 * everyone, able to answer requests and without a problem of their own.
 */
export function alternativeGroups(
  data: GroupsData,
  group: GroupSettings | undefined
): { usable: GroupSettings[]; others: GroupSettings[] } {
  const candidates = data.groups.filter((item) => item.name !== group?.name)
  const isUsable = (item: GroupSettings) =>
    isPublicGroup(item) &&
    !data.notices?.[item.name] &&
    (data.usage === null || Boolean(data.usage[item.name]?.enabled_channels))
  const samePlatform = (item: GroupSettings) =>
    Number(item.platform !== '' && item.platform === group?.platform)
  return {
    usable: candidates
      .filter(isUsable)
      .sort((a, b) => samePlatform(b) - samePlatform(a)),
    others: candidates.filter((item) => !isUsable(item)),
  }
}

/** The group to suggest without being asked: same platform, or none. */
export function defaultAlternative(
  data: GroupsData,
  group: GroupSettings | undefined
): string {
  const best = alternativeGroups(data, group).usable[0]
  return best && group?.platform && best.platform === group.platform
    ? best.name
    : ''
}

export function incidentMessage(
  t: TFunction,
  level: GroupNoticeLevel,
  group: GroupSettings | undefined
): string {
  if (!group || level === 'info') return ''
  return level === 'down'
    ? t('{{group}} is not working right now. We are fixing it.', {
        group: groupName(group),
      })
    : t(
        '{{group}} is unstable right now. Some requests may fail or be slow. We are fixing it.',
        { group: groupName(group) }
      )
}

export function incidentAnnouncement(
  t: TFunction,
  message: string,
  alternative: GroupSettings | undefined
): string {
  if (!message || !alternative || !isPublicGroup(alternative)) return message
  // Chinese and Japanese sentences follow each other without a space.
  const gap = /[。！？]$/.test(message) ? '' : ' '
  return `${message}${gap}${t('Please use {{group}} in the meantime.', {
    group: groupName(alternative),
  })}`
}

export function announcementListFull(items: Announcement[], group: string) {
  return items.length >= ANNOUNCEMENT_LIMIT && !openAnnouncement(items, group)
}

export const ANNOUNCEMENT_TYPE: Record<GroupNoticeLevel, Announcement['type']> =
  { info: 'default', degraded: 'warning', down: 'error' }

export function savedAnnouncements(
  options: SystemOption[] | undefined
): Announcement[] {
  return readAnnouncements(options) ?? []
}

function readAnnouncements(options: SystemOption[] | undefined) {
  if (!Array.isArray(options)) return null
  const find = (key: string) => options?.find((item) => item.key === key)?.value
  return parseOptionList<Announcement>(
    // Sites that never saved the current option still use the old one.
    find(ANNOUNCEMENTS_OPTION_KEY) ?? find('Announcements')
  )
}

/** The announcement that reported the current problem with this group. */
export function openAnnouncement(
  announcements: Announcement[],
  group: string
): Announcement | undefined {
  return announcements
    .filter((item) => item.group === group && item.type !== 'success')
    .sort((a, b) => Date.parse(b.publishDate) - Date.parse(a.publishDate))[0]
}

/**
 * Publishes an announcement about a group, or updates the one that reported
 * the problem. The list is read again first, so an announcement someone else
 * published in the meantime is kept.
 *
 * Every visitor receives the stored announcement, so it only names the group
 * while the problem lasts: the group may be restricted later.
 */
export async function publishGroupAnnouncement(
  client: QueryClient,
  t: TFunction,
  announcement: { group: string; content: string; type: Announcement['type'] }
) {
  const options = requireServerSuccess(await getSystemOptions({ fresh: true }))
  const announcements = readAnnouncements(options.data)
  if (!announcements) throw new Error(t('Failed to load settings'))
  if (announcementListFull(announcements, announcement.group)) {
    throw new Error(t('Announcements cannot exceed 100 entries'))
  }
  const next = putOptionListItem(
    announcements,
    {
      ...announcement,
      group: announcement.type === 'success' ? undefined : announcement.group,
      publishDate: new Date().toISOString(),
    },
    openAnnouncement(announcements, announcement.group)?.id
  )
  if (exceedsAnnouncementLimit(next)) {
    throw new Error(t('Announcements cannot exceed 256 KiB in total'))
  }
  requireServerSuccess(
    await updateSystemOption({
      key: ANNOUNCEMENTS_OPTION_KEY,
      value: JSON.stringify(next),
    })
  )
  await Promise.all([
    client.invalidateQueries({ queryKey: ['system-options'] }),
    client.invalidateQueries({ queryKey: ['status'] }),
  ])
}
