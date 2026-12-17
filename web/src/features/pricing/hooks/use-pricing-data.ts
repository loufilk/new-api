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
import {
  type QueryClient,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { useCallback, useEffect, useMemo } from 'react'

import { useStatus } from '@/hooks/use-status'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { getPricing, getPublicPricing, getPublishedModelLines } from '../api'
import {
  isPublicLinesSnapshot,
  mergePublishedModelLines,
  parsePublicTierStamp,
} from '../lib/published-model-lines'
import { projectMarketActivity } from '../lib/group-market-activity'
import { publicTierCatalog, publicModelBrand } from '../lib/market-facets'
import type { PricingData, PublishedModelLinesResponse } from '../types'

const publicPricingKey = ['pricing', 'public'] as const
const publicLinesKey = ['public-model-lines'] as const
const tierCheckKey = ['public-tier-check'] as const
const publicLinesInterval = 15_000
const publicPricingChanged = new Error('Public pricing changed')
const publicLinesUnavailable = new Error(
  'Public model lines are temporarily unavailable'
)

type TierCheck = { verifiedStamp: string | null; lastRetryAt: number }
const unknownTier: TierCheck = { verifiedStamp: null, lastRetryAt: 0 }

function rejectPublicTier(client: QueryClient) {
  client.setQueryData<TierCheck>(tierCheckKey, (old) =>
    old?.verifiedStamp === null
      ? old
      : { ...unknownTier, ...old, verifiedStamp: null }
  )
}

function publicBaseMayRefreshNormally(client: QueryClient) {
  const evidence = client.getQueryData<TierCheck>(tierCheckKey)
  const base = client.getQueryData<PricingData>(publicPricingKey)
  return !evidence ||
    evidence.verifiedStamp === parsePublicTierStamp(base?.public_tier_stamp)
}

function freshPublicLines(client: QueryClient) {
  const lines = client.getQueryState<PublishedModelLinesResponse>(publicLinesKey)
  return lines?.status === 'success' &&
    Date.now() - lines.dataUpdatedAt <= publicLinesInterval
    ? lines
    : undefined
}

// Project private per-group details onto this model's already authorized groups.
// Absence is meaningful (public response or no configured value), not zero.
function modelGroupDetails<T>(
  values: Record<string, T> | undefined,
  groups: readonly string[],
  allowed: Record<string, unknown> | undefined
): Record<string, T> | undefined {
  if (!values || !allowed) return undefined
  return Object.fromEntries(
    groups
      .filter(
        (group) => Object.hasOwn(allowed, group) && Object.hasOwn(values, group)
      )
      .map((group) => [group, values[group]])
  )
}

export function usePricingData(enabled = true) {
  const client = useQueryClient()
  const { status } = useStatus()
  const bootstrapState = useAuthStore((state) => state.auth.bootstrapState)
  const userID = useAuthStore((state) => state.auth.user?.id ?? null)
  const sessionSID = useAuthStore((state) => state.auth.session?.sid ?? null)

  // The endpoint follows the resolved identity instead of a 401 downgrade:
  // anonymous visitors use the public catalogue, authenticated users keep the
  // dashboard endpoint (and its group pricing). `checking` means the identity
  // probe is still in flight, so wait for it rather than guessing.
  const identityResolved = bootstrapState !== 'checking'
  const isAuthenticated = identityResolved && userID !== null
  const anonymous = enabled && identityResolved && !isAuthenticated

  // Local evidence, not a server request. Keep one record for the lifetime
  // of this QueryClient, independent of either price/line observer's GC.
  // It never stores a line, account, route name, or a price.
  const { data: tierCheck } = useQuery<TierCheck>({
    queryKey: tierCheckKey,
    enabled: false,
    gcTime: Infinity,
  })

  const {
    data: pricing,
    isLoading,
    isFetching,
    error,
    refetch: refetchPricing,
  } = useQuery({
    queryKey: isAuthenticated
      ? ['pricing', `user:${userID}:${sessionSID ?? ''}`]
      : publicPricingKey,
    queryFn: async ({ signal }) => {
      if (isAuthenticated) {
        return requireServerSuccess(await getPricing(signal))
      }
      const witness = freshPublicLines(client)
      const base = requireServerSuccess(await getPublicPricing(signal))
      signal.throwIfAborted()
      const latest = freshPublicLines(client)
      const stamp = parsePublicTierStamp(base?.public_tier_stamp)
      if (
        base?.public_tier_stamp !== undefined &&
        (!stamp || base.success !== true || !Array.isArray(base.data))
      ) {
        throw publicPricingChanged
      }
      const linesStamp = parsePublicTierStamp(latest?.data?.public_tier_stamp)
      if (stamp && linesStamp) {
        if (stamp !== linesStamp) rejectPublicTier(client)
        // A request launched without the confirming overlay cannot release
        // a rejected price, including a pre-conflict in-flight read.
        else if (witness === latest) {
          client.setQueryData<TierCheck>(tierCheckKey, (old) =>
            old && old.verifiedStamp !== stamp
              ? { ...old, verifiedStamp: stamp }
              : old
          )
        }
      }
      return base
    },
    staleTime: 5 * 60 * 1000,
    // A return to the signed-in marketplace picks up another admin's
    // committed change without polling, even during the normal fresh interval.
    ...(isAuthenticated
      ? { refetchOnWindowFocus: 'always' as const }
      : {
          retry: false,
          // Reconnect/remount must sample the overlay before refreshing a
          // known-rejected base, and share the same automatic retry budget.
          refetchOnMount: () => publicBaseMayRefreshNormally(client),
          refetchOnReconnect: () => publicBaseMayRefreshNormally(client),
          meta: { errorToast: false, redirectOnInternalServerError: false },
        }),
    enabled: enabled && identityResolved,
  })

  // Revocable names never ride in the edge-cached base catalogue. Hide them on
  // an overlay failure rather than using React Query's previously loaded data.
  const linesQuery = useQuery({
    queryKey: publicLinesKey,
    enabled: anonymous,
    queryFn: async ({ signal }) => {
      const lines = requireServerSuccess(await getPublishedModelLines(signal))
      signal.throwIfAborted()
      if (!isPublicLinesSnapshot(lines)) throw publicLinesUnavailable
      const cachedBase = client.getQueryData<PricingData>(publicPricingKey)
      const baseStamp = parsePublicTierStamp(cachedBase?.public_tier_stamp)
      const linesStamp = parsePublicTierStamp(lines.public_tier_stamp)
      if (baseStamp && linesStamp && baseStamp !== linesStamp) {
        rejectPublicTier(client)
      }
      return lines
    },
    staleTime: 0,
    refetchOnMount: 'always',
    refetchOnWindowFocus: 'always',
    refetchInterval: publicLinesInterval,
    meta: { errorToast: false, redirectOnInternalServerError: false },
    gcTime: 0,
    retry: false,
  })
  const publicLines =
    anonymous && !linesQuery.isError ? linesQuery.data : undefined
  const stamp = parsePublicTierStamp(pricing?.public_tier_stamp)
  const overlayStamp = parsePublicTierStamp(publicLines?.public_tier_stamp)
  const mismatch = !!stamp && !!overlayStamp && stamp !== overlayStamp
  const blocked =
    !isAuthenticated &&
    !!pricing &&
    (mismatch || (tierCheck !== undefined && tierCheck.verifiedStamp !== stamp))
  const canRetry =
    anonymous &&
    blocked &&
    !!overlayStamp &&
    !isFetching &&
    Date.now() - (tierCheck?.lastRetryAt ?? 0) >= publicLinesInterval
  useEffect(() => {
    if (!canRetry) return
    const now = Date.now()
    const evidence = client.getQueryData<TierCheck>(tierCheckKey)
    if (now - (evidence?.lastRetryAt ?? 0) < publicLinesInterval) return
    client.setQueryData(tierCheckKey, {
      ...unknownTier,
      ...evidence,
      lastRetryAt: now,
    })
    void refetchPricing({ cancelRefetch: false })
  }, [canRetry, client, linesQuery.dataUpdatedAt, refetchPricing])
  const refetchLines = linesQuery.refetch
  const refetch = useCallback(async () => {
    if (anonymous && blocked) await refetchLines({ cancelRefetch: false })
    return refetchPricing({ cancelRefetch: false })
  }, [anonymous, blocked, refetchLines, refetchPricing])

  // A failed or unmounted overlay hides its names, but must not revive an
  // already rejected price. Reuse the existing loading and retry screens.
  const syncing = blocked && (isFetching || linesQuery.isLoading || canRetry)
  const data = blocked ? undefined : pricing

  // Ensure rates never reach zero to prevent division errors
  const priceRate = useMemo(
    () => Math.max((status?.price as number) ?? 1, 0.001),
    [status?.price]
  )
  const usdExchangeRate = useMemo(
    () => Math.max((status?.usd_exchange_rate as number) ?? priceRate, 0.001),
    [status?.usd_exchange_rate, priceRate]
  )

  const groupMarketActivity = useMemo(
    () =>
      isAuthenticated && !data?.group_keys_are_display_only
        ? projectMarketActivity(data)
        : undefined,
    [data, isAuthenticated]
  )

  const displayTiers =
    !isAuthenticated || data?.group_keys_are_display_only === true
  const catalog = useMemo(() => {
    if (!data?.data) return { models: [], groupCatalog: undefined, groupRatio: {}, usableGroup: {} }

    const displayData = displayTiers ? mergePublishedModelLines(data, publicLines) : data

    const vendorMap = new Map((data.vendors ?? []).map((v) => [v.id, v]))

    const rows = displayData.data.map((model) => {
      const vendor = model.vendor_id
        ? vendorMap.get(model.vendor_id)
        : undefined
      return {
        ...model,
        key: model.model_name,
        vendor_name: vendor?.name,
        vendor_icon: vendor?.icon,
        vendor_description: vendor?.description,
        group_ratio: displayData.group_ratio,
        group_market_activity: modelGroupDetails(
          groupMarketActivity,
          model.enable_groups ?? [],
          data.usable_group
        ),
        group_rate_source: isAuthenticated
          ? modelGroupDetails(
              data.group_rate_source,
              model.enable_groups ?? [],
              data.usable_group
            )
          : undefined,
        group_rate_limits: isAuthenticated
          ? modelGroupDetails(
              data.group_rate_limits,
              model.enable_groups ?? [],
              data.usable_group
            )
          : undefined,
        group_keys_are_display_only:
          !isAuthenticated || data.group_keys_are_display_only,
      }
    })
    const groupCatalog = displayTiers
      ? {
          ...publicTierCatalog(rows, data.group_ratio ?? {}),
          ...(displayData !== data ? displayData.group_catalog : undefined),
        }
      : data.group_catalog
    const models = rows.map((row) => ({
      ...row,
      group_catalog: groupCatalog,
      vendor_icon:
        row.vendor_icon ||
        (displayTiers ? publicModelBrand(row).icon || undefined : undefined),
    }))
    return { models, groupCatalog, groupRatio: displayData.group_ratio, usableGroup: displayData.usable_group }
  }, [data, isAuthenticated, groupMarketActivity, displayTiers, publicLines])

  return {
    models: catalog.models,
    displayTiers,
    vendors: data?.vendors ?? [],
    groupRatio: catalog.groupRatio ?? {},
    usableGroup: catalog.usableGroup ?? {},
    endpointMap: data?.supported_endpoint ?? {},
    autoGroups: data?.auto_groups ?? [],
    modelOrder: data?.model_order,
    isLoading: isLoading || !identityResolved || syncing,
    groupCatalog: catalog.groupCatalog,
    groupMarketActivity,
    scope: isAuthenticated ? `user:${userID}:${sessionSID ?? ''}` : 'public',
    error: error ?? (blocked && !syncing ? publicPricingChanged : null),
    refetch,
    priceRate,
    usdExchangeRate,
  }
}
