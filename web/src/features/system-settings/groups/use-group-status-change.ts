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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'

import { refreshGroups, saveGroupNotice, type GroupNotice } from './api'
import { publishGroupAnnouncement } from './group-incident'

type GroupStatusChange = {
  /** An empty message removes the notice. */
  notice: GroupNotice & { group: string }
  announcement?: Parameters<typeof publishGroupAnnouncement>[2]
}

/** Saves what customers read about a group, then the announcement about it. */
export function useGroupStatusChange(onDone: () => void, revision?: number) {
  // Pin the audience revision that the administrator actually reviewed.
  const [openedRevision] = useState(revision)
  const { t } = useTranslation()
  const client = useQueryClient()
  // A second attempt after a failed announcement only repeats that part.
  const [savedNotice, setSavedNotice] = useState('')

  return useMutation({
    mutationFn: async (change: GroupStatusChange) => {
      if (change.announcement && openedRevision !== undefined) {
        await saveGroupNotice({
          ...change.notice,
          revision: openedRevision,
          announcement: change.announcement.content,
        })
        await Promise.all([
          refreshGroups(client),
          client.invalidateQueries({ queryKey: ['status'] }),
        ])
        return
      }
      const notice = JSON.stringify(change.notice)
      if (notice !== savedNotice) {
        await saveGroupNotice(change.notice)
        setSavedNotice(notice)
        await refreshGroups(client)
      }
      if (!change.announcement) return
      try {
        await publishGroupAnnouncement(client, t, change.announcement)
      } catch (error) {
        toast.warning(
          t('The group was updated, but the announcement was not published.')
        )
        throw error
      }
    },
    onSuccess: (_, change) => {
      toast.success(
        change.notice.message
          ? t('Customers now see this notice.')
          : t('The group is shown as working again.')
      )
      onDone()
    },
    onError: (error) =>
      handleServerError(error, t('Failed to save the group.')),
  })
}
