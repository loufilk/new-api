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
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { PublicLayout } from '@/components/layout'
import { PageTransition } from '@/components/page-transition'
import { useMediaQuery } from '@/hooks/use-media-query'
import { cn } from '@/lib/utils'

import {
  LoadingSkeleton,
  EmptyState,
  PricingTable,
  PricingSidebar,
  SearchBar,
  PricingToolbar,
  ModelCardGrid,
  ModelDetailsDrawer,
} from './components'
import { BillingExplainer } from './components/billing-explainer'
import { GroupSpotlight } from './components/group-spotlight'
import { MarketHeader } from './components/market-header'
import { PricingFilterSheet } from './components/pricing-filter-sheet'
import type { PricingSidebarProps } from './components/pricing-sidebar'
import { EXCLUDED_GROUPS, FILTER_ALL, VIEW_MODES } from './constants'
import { useFilters } from './hooks/use-filters'
import { usePricingData } from './hooks/use-pricing-data'

const PAGE_CLASS =
  'mx-auto w-full max-w-[1600px] min-w-0 px-3 pt-18 pb-8 sm:px-6 sm:pt-20 sm:pb-10 xl:px-8'

export function Pricing() {
  const { t } = useTranslation()
  const isPhone = useMediaQuery('(max-width: 639px)')
  const hasSidebar = useMediaQuery('(min-width: 1280px)')
  const [selectedModelName, setSelectedModelName] = useState<string | null>(
    null
  )

  const {
    models,
    groupCatalog,
    groupMarketActivity,
    displayTiers,
    scope,
    error,
    refetch,
    groupRatio,
    usableGroup,
    endpointMap,
    autoGroups,
    modelOrder,
    isLoading,
    priceRate,
    usdExchangeRate,
  } = usePricingData()

  const availableGroups = useMemo(
    () =>
      Object.keys(usableGroup || {}).filter(
        (g) => !EXCLUDED_GROUPS.includes(g)
      ),
    [usableGroup]
  )

  const {
    facets,
    platform,
    platformPriceGroups,
    setPlatform,
    searchInput,
    sortBy,
    groupFilter,
    quotaTypeFilter,
    endpointTypeFilter,
    tokenUnit,
    viewMode,
    showRechargePrice,
    setSearchInput,
    setSortBy,
    setGroupFilter,
    setQuotaTypeFilter,
    setEndpointTypeFilter,
    setTokenUnit,
    setViewMode,
    setShowRechargePrice,
    filteredModels,
    activeFilterCount,
    hasActiveFilters,
    clearFilters,
    clearSearch,
  } = useFilters(
    models,
    groupCatalog,
    scope,
    availableGroups,
    modelOrder,
    displayTiers
  )

  const handleModelClick = useCallback((modelName: string) => {
    setSelectedModelName(modelName)
  }, [])

  const selectedModel = useMemo(
    () =>
      selectedModelName
        ? facets.visibleModels.find(
            (model) => model.model_name === selectedModelName
          ) || null
        : null,
    [facets.visibleModels, selectedModelName]
  )

  const renderPricingContent = () => {
    if (filteredModels.length === 0) {
      return (
        <EmptyState
          searchQuery={searchInput}
          hasActiveFilters={hasActiveFilters}
          onClearFilters={clearFilters}
        />
      )
    }

    // A different result set starts on the first page in either view.
    const resultKey = JSON.stringify([
      scope,
      platform,
      searchInput,
      groupFilter,
      quotaTypeFilter,
      endpointTypeFilter,
      sortBy,
    ])
    if (isPhone || viewMode === VIEW_MODES.CARD) {
      return (
        <ModelCardGrid
          key={resultKey}
          models={filteredModels}
          platformPriceGroups={platformPriceGroups}
          endpointMap={endpointMap}
          onModelClick={handleModelClick}
          priceRate={priceRate}
          usdExchangeRate={usdExchangeRate}
          tokenUnit={tokenUnit}
          showRechargePrice={showRechargePrice}
          selectedGroup={groupFilter}
        />
      )
    }

    return (
      <PricingTable
        key={resultKey}
        models={filteredModels}
        platformPriceGroups={platformPriceGroups}
        endpointMap={endpointMap}
        priceRate={priceRate}
        usdExchangeRate={usdExchangeRate}
        tokenUnit={tokenUnit}
        showRechargePrice={showRechargePrice}
        selectedGroup={groupFilter}
        onModelClick={handleModelClick}
      />
    )
  }

  if (error) {
    return (
      <PublicLayout>
        <ErrorState
          onRetry={() => {
            void refetch()
          }}
        />
      </PublicLayout>
    )
  }

  if (isLoading) {
    return (
      <PublicLayout showMainContainer={false}>
        <div className={PAGE_CLASS}>
          <LoadingSkeleton viewMode={viewMode} />
        </div>
      </PublicLayout>
    )
  }

  const filters: PricingSidebarProps = {
    facets,
    displayTiers,
    platform,
    onPlatformChange: setPlatform,
    groups: availableGroups,
    groupCatalog,
    groupMarketActivity,
    groupRatios: groupRatio,
    groupFilter,
    onGroupChange: setGroupFilter,
    quotaTypeFilter,
    onQuotaTypeChange: setQuotaTypeFilter,
    endpointTypeFilter,
    onEndpointTypeChange: setEndpointTypeFilter,
    models,
    hasActiveFilters: hasActiveFilters || Boolean(searchInput),
    onClearFilters: clearFilters,
  }

  return (
    <PublicLayout showMainContainer={false}>
      <PageTransition className={cn(PAGE_CLASS, 'space-y-4')}>
        <MarketHeader modelCount={models.length} />
        <BillingExplainer displayTiers={displayTiers} />
        <div className='grid items-start gap-4 xl:grid-cols-[18rem_minmax(0,1fr)]'>
          {hasSidebar && (
            <aside className='bg-card sticky top-20 max-h-[calc(100dvh-6rem)] overflow-y-auto overscroll-contain rounded-xl border p-4'>
              <PricingSidebar {...filters} />
            </aside>
          )}
          <main className='@container/market min-w-0 space-y-4'>
            <PricingToolbar
              filteredCount={filteredModels.length}
              totalCount={models.length}
              filter={
                !hasSidebar && (
                  <PricingFilterSheet
                    filters={filters}
                    activeCount={activeFilterCount}
                    resultCount={filteredModels.length}
                  />
                )
              }
              search={
                <SearchBar
                  value={searchInput}
                  onChange={setSearchInput}
                  onClear={clearSearch}
                  placeholder={t(
                    'Search model name, provider, endpoint, or tag...'
                  )}
                  className='w-full min-w-0 sm:w-auto sm:max-w-md sm:flex-1'
                />
              }
              sortBy={sortBy}
              modelOrder={modelOrder}
              onSortChange={setSortBy}
              tokenUnit={tokenUnit}
              onTokenUnitChange={setTokenUnit}
              showRechargePrice={showRechargePrice}
              onRechargePriceChange={setShowRechargePrice}
              showViewMode={!isPhone}
              viewMode={viewMode}
              onViewModeChange={setViewMode}
            />
            {groupFilter !== FILTER_ALL && (
              <GroupSpotlight
                key={groupFilter}
                group={groupFilter}
                catalog={groupCatalog}
                ratio={groupRatio?.[groupFilter]}
                displayOnly={displayTiers}
                onClear={() => setGroupFilter(FILTER_ALL)}
              />
            )}
            {renderPricingContent()}
          </main>
        </div>

        {selectedModel && (
          <ModelDetailsDrawer
            selectedGroup={groupFilter}
            open={Boolean(selectedModel)}
            onOpenChange={(open) => {
              if (!open) setSelectedModelName(null)
            }}
            model={selectedModel}
            groupRatio={groupRatio || {}}
            usableGroup={usableGroup || {}}
            endpointMap={
              (endpointMap as Record<
                string,
                { path?: string; method?: string }
              >) || {}
            }
            autoGroups={autoGroups || []}
            priceRate={priceRate ?? 1}
            usdExchangeRate={usdExchangeRate ?? 1}
            tokenUnit={tokenUnit}
            showRechargePrice={showRechargePrice}
          />
        )}
      </PageTransition>
    </PublicLayout>
  )
}
