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
import { useQuery } from '@tanstack/react-query'
import { useMemo } from 'react'

import { requireServerSuccess } from '@/lib/server-error-message'

import {
  getAllModels,
  getChannel,
  getChannelDefaultBaseURLs,
  getGroups,
  getPrefillGroups,
  getTaskPluginOptions,
} from '../api'
import { channelsQueryKeys } from '../lib'

type ChannelEditorQueriesParams = {
  open: boolean
  channelId: number | null
  /** The provider list needs none of the choices the form offers. */
  formVisible: boolean
  canBindTaskPlugin: boolean
}

export function useChannelEditorQueries(props: ChannelEditorQueriesParams) {
  const formNeeded = props.open && props.formVisible

  const { data: defaultBaseURLs } = useQuery({
    queryKey: channelsQueryKeys.defaultBaseURLs(),
    // Optional hints must not trigger the global error-page redirect.
    queryFn: () => getChannelDefaultBaseURLs().catch(() => null),
    enabled: props.open,
    staleTime: 5 * 60 * 1000,
  })
  const channelQuery = useQuery({
    queryKey: channelsQueryKeys.detail(props.channelId || 0),
    queryFn: async () =>
      requireServerSuccess(await getChannel(props.channelId || 0)),
    enabled: props.open && Boolean(props.channelId),
    meta: { errorToast: false },
  })
  const { data: groupsData, isLoading: isLoadingGroups } = useQuery({
    queryKey: ['groups'],
    queryFn: async () => requireServerSuccess(await getGroups()),
    enabled: formNeeded,
  })
  const { data: allModelsData } = useQuery({
    queryKey: ['channel_models'],
    queryFn: async () => requireServerSuccess(await getAllModels()),
    enabled: formNeeded,
  })
  const { data: prefillGroupsData } = useQuery({
    queryKey: ['prefill_groups', 'model'],
    queryFn: async () => requireServerSuccess(await getPrefillGroups('model')),
    enabled: formNeeded,
  })
  const pluginOptionsQuery = useQuery({
    queryKey: ['task-plugin-options'],
    queryFn: async () => requireServerSuccess(await getTaskPluginOptions()),
    enabled: props.open && props.canBindTaskPlugin,
    meta: { errorToast: false },
  })

  const allModels = useMemo(
    () => allModelsData?.data?.map((model) => model.id).filter(Boolean) ?? [],
    [allModelsData]
  )
  const prefillGroups = useMemo(
    () => prefillGroupsData?.data ?? [],
    [prefillGroupsData]
  )

  return {
    defaultBaseURLs,
    channelQuery,
    groupsData,
    isLoadingGroups,
    allModels,
    prefillGroups,
    pluginOptionsQuery,
  }
}
