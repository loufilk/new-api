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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useForm, useFormState } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'
import { shallow } from 'zustand/shallow'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  buildPricingChanges,
  useModelPricing,
  useSaveModelPricing,
  type ModelPricingConfig,
} from '@/features/model-pricing/api'
import { pricingOptions } from '@/features/model-pricing/pricing'
import { useMediaQuery } from '@/hooks'
import { toIntlLocale } from '@/i18n/languages'
import type { TranslateText } from '@/i18n/translate'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorSources,
  requireServerSuccess,
} from '@/lib/server-error-message'

import { getSystemOptions, renameSystemGroups } from '../api'
import { SettingsPageTitleStatusPortal } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { getOptionValue } from '../hooks/use-system-options'
import { useUpdateOption } from '../hooks/use-update-option'
import type { GroupRenameMapping } from '../types'
import { positiveIntegerSchema } from '../utils/numeric-field'
import { GroupRatioForm, type GroupWorkspacePanel } from './group-ratio-form'
import type {
  GroupRatioSaveOutcome,
  GroupRenameEditableValues,
} from './group-rename'
import { ModelRatioForm } from './model-ratio-form'
import { ToolPriceSettings } from './tool-price-settings'
import { UpstreamRatioSync } from './upstream-ratio-sync'
import {
  formatJsonForTextarea,
  type JsonValidationError,
  normalizeJsonString,
  validateJsonString,
} from './utils'

function formatJsonValidationError(
  t: TranslateText,
  error?: JsonValidationError,
  fallback = 'Invalid JSON'
) {
  if (!error) return t(fallback)

  if (error.type === 'required') return t('Value is required')
  if (error.type === 'structure') {
    return t(
      fallback === 'Invalid JSON' ? 'JSON structure is invalid' : fallback
    )
  }

  let locationMessage: string
  if (error.line && error.column) {
    locationMessage = t(
      'JSON is invalid at line {{line}}, column {{column}}.',
      {
        line: error.line,
        column: error.column,
      }
    )
  } else if (error.position !== undefined) {
    locationMessage = t('JSON is invalid at position {{position}}.', {
      position: error.position,
    })
  } else {
    locationMessage = t('JSON is invalid. Please check the syntax.')
  }

  const parts = [locationMessage]

  if (error.missingCommaLine) {
    parts.push(
      t('Check line {{line}} for a missing comma.', {
        line: error.missingCommaLine,
      })
    )
  }

  return parts.join(' ')
}

function createJsonStringField(
  t: TranslateText,
  options?: Parameters<typeof validateJsonString>[1]
) {
  return z.string().superRefine((value, ctx) => {
    const result = validateJsonString(value, options)
    if (!result.valid) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        message: formatJsonValidationError(t, result.error, result.message),
      })
    }
  })
}

const createModelSchema = (t: TranslateText) =>
  z.object({
    ModelPrice: createJsonStringField(t),
    ModelRatio: createJsonStringField(t),
    CacheRatio: createJsonStringField(t),
    CreateCacheRatio: createJsonStringField(t),
    CompletionRatio: createJsonStringField(t),
    ImageRatio: createJsonStringField(t),
    AudioRatio: createJsonStringField(t),
    AudioCompletionRatio: createJsonStringField(t),
    ExposeRatioEnabled: z.boolean(),
    BillingMode: createJsonStringField(t),
    BillingExpr: createJsonStringField(t),
    PluginBillingExpr: createJsonStringField(t),
  })

const createGroupSchema = (t: TranslateText) =>
  z.object({
    GroupRatio: createJsonStringField(t),
    TopupGroupRatio: createJsonStringField(t, {
      predicate: (value) =>
        value !== null &&
        typeof value === 'object' &&
        !Array.isArray(value) &&
        Object.values(value).every(
          (rate) => typeof rate === 'number' && Number.isFinite(rate) && rate >= 0
        ),
      predicateMessage: 'Invalid JSON format or values out of allowed range',
    }),
    UserUsableGroups: createJsonStringField(t),
    GroupGroupRatio: createJsonStringField(t),
    AutoGroups: createJsonStringField(t, {
      predicate: (parsed) =>
        Array.isArray(parsed) &&
        parsed.every((item) => typeof item === 'string'),
      predicateMessage: 'Expected a JSON array of group identifiers',
    }),
    MaxTokenAutoGroups: positiveIntegerSchema(t('Enter a positive integer')),
    DefaultUseAutoGroup: z.boolean(),
    GroupSpecialUsableGroup: createJsonStringField(t),
  })

type ModelFormValues = z.infer<ReturnType<typeof createModelSchema>>
type GroupFormValues = z.infer<ReturnType<typeof createGroupSchema>>

// Canonical string form of the group settings the editor was loaded from. It is
// the comparison base for stale-edit detection and is refreshed after a
// successful save so later saves do not depend on a refetch completing first.
type GroupRenameBaseline = {
  GroupRatio: string
  TopupGroupRatio: string
  UserUsableGroups: string
  GroupGroupRatio: string
  AutoGroups: string
  GroupSpecialUsableGroup: string
  MaxTokenAutoGroups: string
  DefaultUseAutoGroup: string
}

function normalizedModelValues(values: ModelFormValues) {
  return {
    ModelPrice: normalizeJsonString(values.ModelPrice),
    ModelRatio: normalizeJsonString(values.ModelRatio),
    CacheRatio: normalizeJsonString(values.CacheRatio),
    CreateCacheRatio: normalizeJsonString(values.CreateCacheRatio),
    CompletionRatio: normalizeJsonString(values.CompletionRatio),
    ImageRatio: normalizeJsonString(values.ImageRatio),
    AudioRatio: normalizeJsonString(values.AudioRatio),
    AudioCompletionRatio: normalizeJsonString(values.AudioCompletionRatio),
    ExposeRatioEnabled: values.ExposeRatioEnabled,
    BillingMode: normalizeJsonString(values.BillingMode),
    BillingExpr: normalizeJsonString(values.BillingExpr),
    PluginBillingExpr: normalizeJsonString(values.PluginBillingExpr),
  }
}

const GROUP_RENAME_STALE_CODE = 'GROUP_RENAME_STALE'

function groupRenameBaselineFromDefaults(
  defaults: GroupFormValues
): GroupRenameBaseline {
  return {
    GroupRatio: defaults.GroupRatio,
    TopupGroupRatio: defaults.TopupGroupRatio,
    UserUsableGroups: defaults.UserUsableGroups,
    GroupGroupRatio: defaults.GroupGroupRatio,
    AutoGroups: defaults.AutoGroups,
    GroupSpecialUsableGroup: defaults.GroupSpecialUsableGroup,
    MaxTokenAutoGroups: String(defaults.MaxTokenAutoGroups),
    DefaultUseAutoGroup: defaults.DefaultUseAutoGroup ? 'true' : 'false',
  }
}

function isGroupRenameStale(value: unknown): boolean {
  return getServerErrorSources(value).some(
    (source) => source.code === GROUP_RENAME_STALE_CODE
  )
}

type RatioTabId =
  | 'models'
  | 'unset-models'
  | 'groups'
  | 'tool-prices'
  | 'upstream-sync'

type RatioSettingsCardProps = {
  modelDefaults: ModelFormValues
  groupDefaults: GroupFormValues
  toolPricesDefault: string
  titleKey?: string
  visibleTabs?: RatioTabId[]
  groupWorkspacePanel?: GroupWorkspacePanel
  groupWorkspaceActive?: boolean
}

export function RatioSettingsCard({
  modelDefaults: initialModelDefaults,
  groupDefaults: incomingGroupDefaults,
  toolPricesDefault,
  titleKey = 'Pricing Ratios',
  visibleTabs = ['models', 'groups', 'tool-prices', 'upstream-sync'],
  groupWorkspacePanel,
  groupWorkspaceActive,
}: RatioSettingsCardProps) {
  const { t, i18n } = useTranslation()
  const isMobile = useMediaQuery('(max-width: 639px)')
  const updateOption = useUpdateOption()
  const queryClient = useQueryClient()
  const [confirmOpen, setConfirmOpen] = useState(false)
  const groupRenameRequestIds = useRef(new Map<string, string>())
  const groupReloadInFlight = useRef(false)
  const [groupReloadRequired, setGroupReloadRequired] = useState(false)
  const [groupReloading, setGroupReloading] = useState(false)
  const [refreshPending, setRefreshPending] = useState(false)

  const pricingQuery = useModelPricing()
  const savePricing = useSaveModelPricing()
  const [pricingBaseline, setPricingBaseline] =
    useState<ModelPricingConfig | null>(null)
  if (!pricingBaseline && pricingQuery.data) {
    setPricingBaseline(pricingQuery.data)
  }
  const incomingModelDefaults = useMemo(
    () =>
      pricingBaseline
        ? {
            ...initialModelDefaults,
            ...pricingBaseline.options,
            BillingMode:
              pricingBaseline.options['billing_setting.billing_mode'],
            BillingExpr:
              pricingBaseline.options['billing_setting.billing_expr'],
            PluginBillingExpr:
              pricingBaseline.options['billing_setting.plugin_billing_expr'],
          }
        : initialModelDefaults,
    [initialModelDefaults, pricingBaseline]
  )
  const resetMutation = useMutation({
    mutationFn: async () => {
      if (!pricingBaseline) return
      await savePricing.mutateAsync(
        pricingBaseline.entries.map((entry) => ({
          model_name: entry.model_name,
          expected_version: entry.version,
          pricing: {},
          reset: true,
        }))
      )
      const refreshed = await pricingQuery.refetch()
      setPricingBaseline(refreshed.data ?? null)
    },
    onSuccess: () => {
      toast.success(t('Model prices reset successfully'))
      setConfirmOpen(false)
    },
    onError: (error) => handleServerError(error),
  })

  // The settings registry constructs fresh prop objects on each parent render.
  // Only new field values or an explicitly reloaded pricing revision reset the
  // editor. Never replace an acknowledged save with unchanged, cached props.
  const [loadedModel, setLoadedModel] = useState({
    values: incomingModelDefaults,
    revision: pricingBaseline,
  })
  const modelDefaults = loadedModel.values
  const [savedModelValues, setSavedModelValues] = useState(() =>
    normalizedModelValues(modelDefaults)
  )
  if (
    pricingBaseline !== loadedModel.revision ||
    !shallow(incomingModelDefaults, modelDefaults)
  ) {
    setLoadedModel({ values: incomingModelDefaults, revision: pricingBaseline })
    setSavedModelValues(normalizedModelValues(incomingModelDefaults))
  }

  const [groupDefaults, setGroupDefaults] = useState(incomingGroupDefaults)
  const [groupBaseline, setGroupBaseline] = useState<GroupRenameBaseline>(() =>
    groupRenameBaselineFromDefaults(groupDefaults)
  )
  const observedWorkspaceDefaults = useRef(incomingGroupDefaults)
  const [workspacePricingValid, setWorkspacePricingValid] = useState(true)
  if (!groupWorkspacePanel && !shallow(incomingGroupDefaults, groupDefaults)) {
    setGroupDefaults(incomingGroupDefaults)
    setGroupBaseline(groupRenameBaselineFromDefaults(incomingGroupDefaults))
  }
  const modelSchema = useMemo(() => createModelSchema(t), [t])
  const groupSchema = useMemo(() => createGroupSchema(t), [t])
  const groupRenameBaseline = useMemo<GroupRenameEditableValues>(
    () => ({
      GroupRatio: groupBaseline.GroupRatio,
      TopupGroupRatio: groupBaseline.TopupGroupRatio,
      UserUsableGroups: groupBaseline.UserUsableGroups,
      GroupGroupRatio: groupBaseline.GroupGroupRatio,
      AutoGroups: groupBaseline.AutoGroups,
      GroupSpecialUsableGroup: groupBaseline.GroupSpecialUsableGroup,
    }),
    [groupBaseline]
  )

  const modelForm = useForm<ModelFormValues>({
    resolver: zodResolver(modelSchema),
    mode: 'onChange',
    defaultValues: {
      ...modelDefaults,
      ModelPrice: formatJsonForTextarea(modelDefaults.ModelPrice),
      ModelRatio: formatJsonForTextarea(modelDefaults.ModelRatio),
      CacheRatio: formatJsonForTextarea(modelDefaults.CacheRatio),
      CreateCacheRatio: formatJsonForTextarea(modelDefaults.CreateCacheRatio),
      CompletionRatio: formatJsonForTextarea(modelDefaults.CompletionRatio),
      ImageRatio: formatJsonForTextarea(modelDefaults.ImageRatio),
      AudioRatio: formatJsonForTextarea(modelDefaults.AudioRatio),
      AudioCompletionRatio: formatJsonForTextarea(
        modelDefaults.AudioCompletionRatio
      ),
      BillingMode: formatJsonForTextarea(modelDefaults.BillingMode),
      BillingExpr: formatJsonForTextarea(modelDefaults.BillingExpr),
      PluginBillingExpr: formatJsonForTextarea(modelDefaults.PluginBillingExpr),
    },
  })

  const groupForm = useForm<GroupFormValues>({
    resolver: zodResolver(groupSchema),
    mode: 'onChange',
    defaultValues: {
      ...groupDefaults,
      GroupRatio: formatJsonForTextarea(groupDefaults.GroupRatio),
      TopupGroupRatio: formatJsonForTextarea(groupDefaults.TopupGroupRatio),
      UserUsableGroups: formatJsonForTextarea(groupDefaults.UserUsableGroups),
      GroupGroupRatio: formatJsonForTextarea(groupDefaults.GroupGroupRatio),
      AutoGroups: formatJsonForTextarea(groupDefaults.AutoGroups),
      GroupSpecialUsableGroup: formatJsonForTextarea(
        groupDefaults.GroupSpecialUsableGroup
      ),
    },
  })
  const { isDirty: groupDraftDirty } = useFormState({
    control: groupForm.control,
  })

  useEffect(() => {
    if (
      !groupWorkspacePanel ||
      !workspacePricingValid ||
      groupDraftDirty ||
      shallow(incomingGroupDefaults, observedWorkspaceDefaults.current)
    ) {
      return
    }
    // A refresh must never move the CAS baseline underneath an active draft.
    observedWorkspaceDefaults.current = incomingGroupDefaults
    setGroupDefaults(incomingGroupDefaults)
    setGroupBaseline(groupRenameBaselineFromDefaults(incomingGroupDefaults))
  }, [
    groupDraftDirty,
    groupWorkspacePanel,
    incomingGroupDefaults,
    workspacePricingValid,
  ])

  useEffect(() => {
    modelForm.reset({
      ...modelDefaults,
      ModelPrice: formatJsonForTextarea(modelDefaults.ModelPrice),
      ModelRatio: formatJsonForTextarea(modelDefaults.ModelRatio),
      CacheRatio: formatJsonForTextarea(modelDefaults.CacheRatio),
      CreateCacheRatio: formatJsonForTextarea(modelDefaults.CreateCacheRatio),
      CompletionRatio: formatJsonForTextarea(modelDefaults.CompletionRatio),
      ImageRatio: formatJsonForTextarea(modelDefaults.ImageRatio),
      AudioRatio: formatJsonForTextarea(modelDefaults.AudioRatio),
      AudioCompletionRatio: formatJsonForTextarea(
        modelDefaults.AudioCompletionRatio
      ),
      BillingMode: formatJsonForTextarea(modelDefaults.BillingMode),
      BillingExpr: formatJsonForTextarea(modelDefaults.BillingExpr),
      PluginBillingExpr: formatJsonForTextarea(modelDefaults.PluginBillingExpr),
    })
  }, [modelDefaults, modelForm])

  useEffect(() => {
    groupForm.reset({
      ...groupDefaults,
      GroupRatio: formatJsonForTextarea(groupDefaults.GroupRatio),
      TopupGroupRatio: formatJsonForTextarea(groupDefaults.TopupGroupRatio),
      UserUsableGroups: formatJsonForTextarea(groupDefaults.UserUsableGroups),
      GroupGroupRatio: formatJsonForTextarea(groupDefaults.GroupGroupRatio),
      AutoGroups: formatJsonForTextarea(groupDefaults.AutoGroups),
      GroupSpecialUsableGroup: formatJsonForTextarea(
        groupDefaults.GroupSpecialUsableGroup
      ),
    })
  }, [groupDefaults, groupForm])

  const saveModelRatios = useCallback(
    async (values: ModelFormValues) => {
      const normalized = normalizedModelValues(values)

      if (!pricingBaseline) return
      try {
        const changes = buildPricingChanges(
          pricingBaseline,
          pricingOptions(savedModelValues),
          pricingOptions(normalized)
        )
        const visibilityChanged =
          normalized.ExposeRatioEnabled !== savedModelValues.ExposeRatioEnabled
        if (!changes.length && !visibilityChanged) {
          toast.info(t('No model price changes to save'))
          return
        }
        await savePricing.mutateAsync(changes)
        if (visibilityChanged) {
          await updateOption.mutateAsync({
            key: 'ExposeRatioEnabled',
            value: normalized.ExposeRatioEnabled,
          })
        }
        const refreshed = await pricingQuery.refetch()
        setPricingBaseline(refreshed.data ?? null)
        setSavedModelValues(normalized)
        toast.success(t('Model pricing saved'))
      } catch (error) {
        handleServerError(error)
      }
    },
    [
      t,
      updateOption,
      pricingBaseline,
      savePricing,
      pricingQuery,
      savedModelValues,
    ]
  )

  const reloadCurrentGroupSettings = useCallback(async () => {
    if (groupReloadInFlight.current) return
    groupReloadInFlight.current = true
    setGroupReloadRequired(true)
    setGroupReloading(true)
    try {
      await queryClient.cancelQueries({ queryKey: ['system-options'] })
      const refreshed = await queryClient.fetchQuery({
        queryKey: ['system-options'],
        queryFn: async () =>
          requireServerSuccess(await getSystemOptions({ fresh: true })),
        staleTime: 0,
        retry: false,
      })
      const { GroupSpecialUsableGroup, ...otherFields } = groupDefaults
      const fields = {
        ...otherFields,
        'group_ratio_setting.group_special_usable_group':
          GroupSpecialUsableGroup,
      }
      if (
        Object.keys(fields).some(
          (key) => !refreshed.data.some((option) => option.key === key)
        )
      ) {
        throw new Error('Current group settings are incomplete')
      }
      const current = getOptionValue(refreshed.data, fields)
      const values: GroupFormValues = {
        ...current,
        GroupSpecialUsableGroup:
          current['group_ratio_setting.group_special_usable_group'],
      }
      setGroupBaseline(groupRenameBaselineFromDefaults(values))
      groupForm.reset(values)
      setGroupReloadRequired(false)
      setRefreshPending(false)
    } catch (error) {
      handleServerError(error, t('Failed to load current group settings'))
    } finally {
      groupReloadInFlight.current = false
      setGroupReloading(false)
    }
  }, [groupDefaults, groupForm, queryClient, t])

  const saveGroupRatios = useCallback(
    async (
      values: GroupFormValues,
      renames: GroupRenameMapping[]
    ): Promise<GroupRatioSaveOutcome> => {
      const normalized: Record<string, string> = {
        GroupRatio: normalizeJsonString(values.GroupRatio),
        TopupGroupRatio: normalizeJsonString(values.TopupGroupRatio) || '{}',
        UserUsableGroups: normalizeJsonString(values.UserUsableGroups),
        GroupGroupRatio: normalizeJsonString(values.GroupGroupRatio),
        AutoGroups: normalizeJsonString(values.AutoGroups),
        MaxTokenAutoGroups: String(values.MaxTokenAutoGroups),
        DefaultUseAutoGroup: values.DefaultUseAutoGroup ? 'true' : 'false',
        GroupSpecialUsableGroup: normalizeJsonString(
          values.GroupSpecialUsableGroup
        ),
      }
      const baseline: Record<string, string> = { ...groupBaseline }
      // Map form field names to API keys (most are 1:1, except the nested
      // special-usable-group option).
      const apiKeyMap: Record<string, string> = {
        GroupSpecialUsableGroup:
          'group_ratio_setting.group_special_usable_group',
      }

      // Every edited option is saved in the same transaction as the renames,
      // and Expected pins the values these edits were based on so a concurrent
      // write cannot be silently overwritten.
      const options: Record<string, string> = {}
      const expected: Record<string, string> = {}
      for (const [field, value] of Object.entries(normalized)) {
        const current = baseline[field] ?? ''
        if (value === current) continue
        const apiKey = apiKeyMap[field] ?? field
        options[apiKey] = value
        expected[apiKey] = current
      }

      if (renames.length === 0 && Object.keys(options).length === 0) {
        toast.info(t('No changes to save'))
        return 'saved'
      }

      // The stale conflict arrives as HTTP 409, which Axios rejects. Keep the
      // unsaved edits and pending mappings: do not refetch (that would reset
      // the form) and report a specific, translated conflict message.
      const reportConflict = (error: unknown) => {
        if (isGroupRenameStale(error)) {
          toast.error(
            t(
              'The group settings changed on the server. Reload the page and apply your edits again.'
            )
          )
          return true
        }
        if (
          getServerErrorSources(error).some(
            (source) => source.code === 'GROUP_RENAME_REQUEST_CONFLICT'
          )
        ) {
          toast.error(
            t(
              'This rename request was already used for different changes. Reload the page before trying again.'
            )
          )
          return true
        }
        return false
      }

      const fingerprint = JSON.stringify({ renames, options, expected })

      try {
        // Keep an uncertain operation's identity in this page until it succeeds.
        // Only an identical payload may reuse the server's durable receipt.
        let requestId: string | undefined
        if (renames.length > 0) {
          requestId = groupRenameRequestIds.current.get(fingerprint)
          if (!requestId) {
            requestId = globalThis.crypto.randomUUID()
            groupRenameRequestIds.current.set(fingerprint, requestId)
          }
        }
        const response = await renameSystemGroups({
          renames,
          options,
          expected,
          ...(requestId ? { request_id: requestId } : {}),
        })
        if (!response.success) {
          if (reportConflict(response)) return 'failed'
          handleServerError(response, t('Failed to update setting'))
          return 'failed'
        }
        groupRenameRequestIds.current.delete(fingerprint)
        if (response.data?.runtime_refresh_pending) {
          // The transaction succeeded. A retry must only read, never resubmit.
          setRefreshPending(true)
          setGroupReloadRequired(true)
          toast.warning(`${t('Setting saved')} · ${t('Refresh failed')}`)
          return 'partial'
        }
        if (response.data?.replayed) {
          // A receipt is historical: later administrators may already have
          // changed the settings again. Never install its applied_options.
          await reloadCurrentGroupSettings()
        } else {
          const applied = response.data?.applied_options ?? {}
          const nextBaseline: GroupRenameBaseline = { ...groupBaseline }
          for (const [field, value] of Object.entries(normalized)) {
            const apiKey = apiKeyMap[field] ?? field
            nextBaseline[field as keyof GroupRenameBaseline] =
              applied[apiKey] ?? options[apiKey] ?? value
          }
          setGroupBaseline(nextBaseline)
          if (groupWorkspacePanel) {
            // Only the acknowledged server snapshot can clear a dirty workspace.
            setGroupDefaults({
              ...nextBaseline,
              MaxTokenAutoGroups: Number(nextBaseline.MaxTokenAutoGroups),
              DefaultUseAutoGroup: nextBaseline.DefaultUseAutoGroup === 'true',
            })
          }
          await queryClient.invalidateQueries({ queryKey: ['system-options'] })
        }
        if (renames.length || Object.hasOwn(options, 'GroupRatio')) {
          // Activity is recorded by the server in the existing save. Never
          // manufacture a notice from a draft or a replayed receipt.
          const activityFilter = { queryKey: ['admin-group-market-activity'] }
          // An initial activity read may still be in flight when Save returns.
          // Invalidation alone can join that pre-commit read.
          await Promise.all([
            queryClient.cancelQueries(activityFilter),
            queryClient.cancelQueries({ queryKey: ['pricing'] }),
          ])
          void queryClient.invalidateQueries(activityFilter)
          if (!groupWorkspacePanel) {
            void queryClient.invalidateQueries({ queryKey: ['pricing'] })
          }
        }
        if (groupWorkspacePanel) {
          await Promise.all(
            [
              'admin-group-catalog',
              'admin-group-entitlements',
              'admin-personal-pricing',
              'pricing',
              'user-groups',
            ].map((key) => queryClient.invalidateQueries({ queryKey: [key] }))
          )
        }
        if (renames.length > 0 && response.data) {
          const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
          toast.success(
            t(
              'Groups renamed: {{tokens}} API keys, {{users}} users and {{channels}} channels updated.',
              {
                tokens: formatNumber(response.data.tokens, locale),
                users: formatNumber(response.data.users, locale),
                channels: formatNumber(response.data.channels, locale),
              }
            )
          )
        } else {
          toast.success(t('Setting updated successfully'))
        }
        return 'saved'
      } catch (error) {
        if (reportConflict(error)) return 'failed'
        handleServerError(error, t('Failed to update setting'))
        return 'failed'
      }
    },
    [
      queryClient,
      t,
      i18n,
      groupBaseline,
      groupWorkspacePanel,
      reloadCurrentGroupSettings,
    ]
  )

  const handleResetRatios = useCallback(() => {
    setConfirmOpen(true)
  }, [setConfirmOpen])

  const { mutate: resetMutate } = resetMutation
  const handleConfirmReset = useCallback(() => {
    resetMutate()
  }, [resetMutate])

  const tabLabels: Record<RatioTabId, string> = {
    models: 'Model prices',
    'unset-models': 'Unset price models',
    groups: 'Group ratios',
    'tool-prices': 'Tool prices',
    'upstream-sync': 'Upstream price sync',
  }
  const tabsGridClass =
    {
      1: 'grid-cols-1',
      2: 'grid-cols-2',
      3: 'grid-cols-3',
      4: 'grid-cols-4',
      5: 'grid-cols-5',
    }[visibleTabs.length] ?? 'grid-cols-4'
  const defaultTab = visibleTabs[0] ?? 'models'

  const renderTabContent = (tab: RatioTabId) => {
    if (tab === 'models' || tab === 'unset-models') {
      if (pricingQuery.isError) {
        return (
          <ErrorState
            description={pricingQuery.error.message}
            onRetry={() => void pricingQuery.refetch()}
          />
        )
      }
      if (!pricingBaseline) return <LoadingState />
      return (
        <>
          {savePricing.isError && (
            <Button
              variant='outline'
              size='sm'
              onClick={async () => {
                const refreshed = await pricingQuery.refetch()
                if (refreshed.data) setPricingBaseline(refreshed.data)
                savePricing.reset()
              }}
            >
              {t('Reload pricing')}
            </Button>
          )}
          <ModelRatioForm
            form={modelForm}
            savedValues={savedModelValues}
            onSave={saveModelRatios}
            onReset={handleResetRatios}
            isSaving={updateOption.isPending || savePricing.isPending}
            isResetting={resetMutation.isPending}
            variant={tab === 'unset-models' ? 'unset' : 'default'}
          />
        </>
      )
    }
    if (tab === 'groups') {
      if (groupReloading) return <LoadingState />
      if (groupReloadRequired) {
        return (
          <ErrorState
            description={
              refreshPending
                ? `${t('Setting saved')} · ${t('Refresh failed')}`
                : t(
                    'The rename completed, but current group settings could not be loaded. Reload before making more changes.'
                  )
            }
            onRetry={() => void reloadCurrentGroupSettings()}
          />
        )
      }
      return (
        <GroupRatioForm
          form={groupForm}
          baseline={groupRenameBaseline}
          onSave={saveGroupRatios}
          isSaving={updateOption.isPending}
          workspacePanel={groupWorkspacePanel}
          workspaceActive={groupWorkspaceActive}
          onWorkspacePricingValidityChange={setWorkspacePricingValid}
        />
      )
    }
    if (tab === 'tool-prices') {
      return <ToolPriceSettings defaultValue={toolPricesDefault} />
    }
    return <UpstreamRatioSync />
  }

  const renderTabSwitcher = () => (
    <TabsList
      className={
        isMobile
          ? 'flex w-full justify-start overflow-x-auto'
          : `grid w-fit max-w-full ${tabsGridClass}`
      }
    >
      {visibleTabs.map((tab) => (
        <TabsTrigger
          key={tab}
          value={tab}
          className={isMobile ? 'flex-none px-3' : undefined}
        >
          {t(tabLabels[tab])}
        </TabsTrigger>
      ))}
    </TabsList>
  )

  if (
    groupWorkspacePanel &&
    visibleTabs.length === 1 &&
    defaultTab === 'groups'
  ) {
    return renderTabContent('groups')
  }

  return (
    <>
      {visibleTabs.length === 1 ? (
        <SettingsSection
          title={t(titleKey)}
          className={
            defaultTab === 'models' || defaultTab === 'unset-models'
              ? 'min-h-0 flex-1'
              : undefined
          }
        >
          {renderTabContent(defaultTab)}
        </SettingsSection>
      ) : (
        <Tabs defaultValue={defaultTab} className='h-full min-h-0 gap-6'>
          {/* The phone title row is too narrow for the tabs. */}
          {isMobile ? (
            renderTabSwitcher()
          ) : (
            <SettingsPageTitleStatusPortal>
              {renderTabSwitcher()}
            </SettingsPageTitleStatusPortal>
          )}

          <SettingsSection title={t(titleKey)} className='min-h-0 flex-1'>
            {visibleTabs.map((tab) => (
              <TabsContent
                key={tab}
                value={tab}
                className={
                  tab === 'models' || tab === 'unset-models'
                    ? 'flex min-h-0 flex-col data-hidden:hidden'
                    : 'min-h-0'
                }
              >
                {renderTabContent(tab)}
              </TabsContent>
            ))}
          </SettingsSection>
        </Tabs>
      )}

      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title={t('Reset all model prices?')}
        desc={t(
          'This will clear custom pricing ratios and revert to upstream defaults.'
        )}
        destructive
        isLoading={resetMutation.isPending}
        handleConfirm={handleConfirmReset}
        confirmText={t('Reset')}
      />
    </>
  )
}
