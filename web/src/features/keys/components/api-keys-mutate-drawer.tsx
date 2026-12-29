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
import { isAxiosError } from 'axios'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { groupPlatform } from '@/features/pricing/lib/market-groups'
import { useStatus } from '@/hooks/use-status'
import { getUserGroups } from '@/lib/api'
import { getAuthSessionEpoch } from '@/lib/auth-session'
import { getCurrencyDisplay } from '@/lib/currency'
import { formatQuota } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import {
  createApiKey,
  getApiKey,
  getApiKeyScopeModels,
  getSavedApiKeyModels,
  updateApiKey,
} from '../api'
import { ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import { useGroupCatalogue } from '../hooks/use-group-catalogue'
import type { MarketKeyDraft } from '../lib/market-key-draft'
import {
  EMPTY_MULTI_GROUP,
  sharedModels,
  toggleGroup,
  toGroupRoutes,
} from '../lib/multi-group'
import {
  changesRouting,
  createFixedKeyPayload,
  expirySeconds,
  initialKeyValues,
  isLegacyApiKey,
  parseKeyIpAllowlist,
  quotaUnits,
  type FixedKeyValues,
  updateFixedKeyPayload,
} from '../lib/single-group-form'
import type { ApiKey } from '../types'
import { useApiKeys } from './api-keys-provider'
import {
  KeyGroupCards,
  type KeyGroupCard,
  type KeyGroupPreviewDetails,
  type KeyGroupStatus,
} from './key-group-cards'
import { KeyGroupRoutes } from './key-group-routes'
import { KeyTransferReview } from './key-transfer-review'

type ApiKeyMutateDrawerProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: ApiKey
  onCreated?: () => void
  draft?: MarketKeyDraft
  previewDetails?: KeyGroupPreviewDetails
  groupStatuses?: Record<string, KeyGroupStatus>
}

const nowSeconds = () => Math.floor(Date.now() / 1000)

export function ApiKeysMutateDrawer({
  open,
  onOpenChange,
  currentRow,
  onCreated,
  draft,
  previewDetails,
  groupStatuses,
}: ApiKeyMutateDrawerProps) {
  const { t } = useTranslation()
  const userId = useAuthStore((state) => state.auth.user?.id ?? null)
  const groups = useQuery({
    queryKey: ['user-groups', userId],
    queryFn: async () => requireServerSuccess(await getUserGroups()),
    enabled: open,
    staleTime: 0,
    refetchOnWindowFocus: false,
  })
  const currentId = currentRow?.id
  const detail = useQuery({
    queryKey: ['api-key', userId, currentId],
    queryFn: async () => {
      if (currentId === undefined) throw new Error('API key ID is required')
      return requireServerSuccess(await getApiKey(currentId))
    },
    enabled: open && currentId !== undefined,
    staleTime: 0,
    refetchOnWindowFocus: false,
  })
  const [generation, setGeneration] = useState(0)
  const groupCards = useMemo(
    () =>
      Object.entries(groups.data?.data ?? {})
        .filter(([id]) => id && id !== 'auto')
        .map(([id, info]): KeyGroupCard => {
          const { catalog } = info
          return {
            id,
            label: catalog?.label || id,
            description: catalog?.description || info.desc || '',
            platform: groupPlatform(catalog),
            sortOrder: catalog?.sort_order ?? 0,
            ratio: info.ratio,
            badges: catalog?.badges,
            icon: catalog?.icon,
            exclusive: catalog?.exclusive,
          }
        }),
    [groups.data]
  )
  const error = groups.isError || (currentRow && detail.isError)
  const ready =
    groups.isSuccess &&
    groups.isFetchedAfterMount &&
    (!currentRow || (detail.isFetchedAfterMount && !!detail.data?.data))
  const reload = async () => {
    const result = await detail.refetch()
    if (result.isSuccess) setGeneration((previous) => previous + 1)
  }

  const errorContent = (
    <ErrorState
      title={t('Failed to load API key settings')}
      onRetry={() => {
        void groups.refetch()
        if (currentRow) void detail.refetch()
      }}
    />
  )
  let content: React.ReactNode = null
  if (error) {
    content = <div className='px-4 py-5 sm:px-6'>{errorContent}</div>
  } else if (!ready) {
    content = (
      <div className='px-4 py-5 sm:px-6'>
        <LoadingState inline size='sm' message={t('Loading...')} />
      </div>
    )
  } else if (open && currentId && detail.data?.data?.pending_transfer_id) {
    content = (
      <KeyTransferReview
        key={generation}
        entry={detail.data.data}
        groups={groupCards}
        onClose={() => onOpenChange(false)}
        onReload={reload}
      />
    )
  } else if (open) {
    content = (
      <ApiKeyEditor
        key={`${userId}:${currentId ?? 'create'}:${generation}`}
        currentKey={detail.data?.data}
        groups={groupCards}
        draft={currentRow ? undefined : draft}
        previewDetails={previewDetails}
        groupStatuses={groupStatuses}
        onClose={() => onOpenChange(false)}
        onCreated={onCreated}
        onReload={reload}
      />
    )
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className='flex min-h-0 flex-col gap-0 overflow-hidden p-0 sm:max-w-[72rem]'>
        <DialogHeader className='shrink-0 gap-1 border-b px-4 py-4 pe-12 sm:px-6 sm:pe-12'>
          <DialogTitle>
            {currentRow ? t('Update API Key') : t('Create API Key')}
          </DialogTitle>
          <DialogDescription>
            {detail.data?.data?.pending_transfer_id
              ? t('This key is paused until you review the group transfer.')
              : t('Choose the group or groups this API key uses.')}
          </DialogDescription>
        </DialogHeader>
        {content}
      </DialogContent>
    </Dialog>
  )
}

function ApiKeyEditor({
  currentKey: initialKey,
  groups,
  draft,
  previewDetails,
  groupStatuses,
  onClose,
  onCreated,
  onReload,
}: {
  currentKey?: ApiKey
  groups: KeyGroupCard[]
  draft?: MarketKeyDraft
  previewDetails?: KeyGroupPreviewDetails
  groupStatuses?: Record<string, KeyGroupStatus>
  onClose: () => void
  onCreated?: () => void
  onReload: () => Promise<void>
}) {
  const { t } = useTranslation()
  const userId = useAuthStore((state) => state.auth.user?.id ?? null)
  useSystemConfigStore((state) => state.config.currency)
  const quotaPerUSD = getCurrencyDisplay().config.quotaPerUnit
  const { triggerRefresh } = useApiKeys()
  const [currentKey] = useState(initialKey)
  const [original] = useState(() =>
    initialKeyValues(currentKey, quotaPerUSD, nowSeconds())
  )
  const groupFromDraft =
    draft?.group && groups.some(({ id }) => id === draft.group)
      ? draft.group
      : undefined
  const [enteredValues, setValues] = useState<FixedKeyValues>(() => ({
    ...original,
    group: groupFromDraft ?? original.group,
  }))
  const [advanced, setAdvanced] = useState(
    !!draft?.model ||
      original.modelLimited ||
      !!original.ips ||
      !!original.dailyQuota ||
      original.autoTransfer
  )
  const [unavailableInitialGroup, setUnavailableInitialGroup] = useState(
    !!draft?.group && !groupFromDraft
  )
  const [draftModel, setDraftModel] = useState(draft?.model)
  const [busy, setBusy] = useState(false)
  const [conflict, setConflict] = useState(false)
  const [error, setError] = useState('')
  const inFlight = useRef(false)
  const routesSection = useRef<HTMLDivElement>(null)
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])
  const set = <K extends keyof FixedKeyValues>(
    field: K,
    next: FixedKeyValues[K]
  ) => setValues((previous) => ({ ...previous, [field]: next }))

  const legacy = !!currentKey && isLegacyApiKey(currentKey)
  const authorized = groups.some(({ id }) => id === enteredValues.group)
  const { multiple, multi } = enteredValues
  const changedGroup = changesRouting(enteredValues, original)
  const maxGroups = useStatus().status?.max_token_groups ?? 5
  const catalogueGroups = useMemo(() => {
    if (!multiple) return []
    const known = new Set(groups.map(({ id }) => id))
    return multi.routes.map(({ group }) => group).filter((id) => known.has(id))
  }, [groups, multi, multiple])
  const catalogue = useGroupCatalogue(catalogueGroups, userId)
  const shared = useMemo(
    () => sharedModels(multi, catalogue.catalogue),
    [catalogue.catalogue, multi]
  )
  const routes = useMemo(() => toGroupRoutes(multi, shared), [multi, shared])
  const emptyRoute = routes.find((route) => !route.all && !route.models.length)
  const validRoutes =
    routes.length > 1 &&
    routes.length <= maxGroups &&
    routes.length === catalogueGroups.length &&
    !catalogue.loading &&
    !catalogue.failed &&
    !emptyRoute
  const validSingleGroup =
    authorized && groupStatuses?.[enteredValues.group]?.state !== 'offline'
  const validGroup =
    (currentKey && !changedGroup) || (multiple ? validRoutes : validSingleGroup)
  const validVersion =
    !legacy || !changedGroup || !!currentKey?.settings_version
  const showModelQuery = !multiple && (advanced || !!draftModel)
  const savedId = legacy && !changedGroup ? currentKey?.id : undefined
  const modelsAvailable = authorized || savedId !== undefined
  const models = useQuery({
    queryKey: [
      'api-key-fixed-scope-models',
      userId,
      enteredValues.group,
      savedId,
    ],
    queryFn: async () =>
      requireServerSuccess(
        savedId !== undefined
          ? await getSavedApiKeyModels(savedId)
          : await getApiKeyScopeModels({ group: enteredValues.group })
      ),
    enabled: showModelQuery && modelsAvailable,
    staleTime: 0,
    refetchOnWindowFocus: false,
  })
  const checkingDraft = !!draftModel && authorized
  const freshModels =
    models.isSuccess && models.isFetchedAfterMount && !models.isFetching
  const verifiedDraft =
    checkingDraft &&
    freshModels &&
    models.data?.data?.includes(draftModel ?? '')
      ? draftModel
      : undefined
  const draftPending = checkingDraft && !freshModels && !models.isError
  const draftRejected =
    unavailableInitialGroup ||
    (checkingDraft && (models.isError || (freshModels && !verifiedDraft)))
  // Keep the catalogue intent until a group is chosen and verified by the
  // server. Changing groups rechecks it; never silently widen the Key.
  const values = useMemo(
    () =>
      verifiedDraft
        ? { ...enteredValues, modelLimited: true, models: [verifiedDraft] }
        : enteredValues,
    [enteredValues, verifiedDraft]
  )
  function chooseMultiple(next: boolean) {
    if (next === multiple) return
    setDraftModel(undefined)
    setValues(() => {
      if (!next || values.multi.routes.length || !authorized) {
        return { ...values, multiple: next }
      }
      // Keep the group and any model restriction already chosen, so that
      // switching never lets the key call more than it could before.
      const { group, modelLimited, models: limits } = values
      return {
        ...values,
        multiple: true,
        multi: {
          ...EMPTY_MULTI_GROUP,
          routes: [
            { group, all: !modelLimited, models: modelLimited ? limits : [] },
          ],
        },
      }
    })
  }
  function editModelLimit(next: boolean, choices: string[]) {
    setDraftModel(undefined)
    setValues((previous) => ({
      ...previous,
      modelLimited: next,
      models: choices,
    }))
  }
  const modelOptions = useMemo(() => {
    const available = models.data?.data ?? []
    const names = new Set(available)
    return [
      ...available.map((model) => ({ label: model, value: model })),
      ...values.models
        .filter((model) => !names.has(model))
        .map((model) => ({
          label: model,
          value: model,
          hint: t('Unavailable for current routing scope'),
        })),
    ]
  }, [models.data, t, values.models])
  const dailyUnits = quotaUnits(values.dailyQuota, quotaPerUSD)
  const dailyValid =
    values.dailyQuota === original.dailyQuota ||
    (Number.isFinite(dailyUnits) &&
      (dailyUnits > 0 || Number(values.dailyQuota) === 0))
  const quotaValid =
    (currentKey && values.quota === original.quota) ||
    Number.isFinite(quotaUnits(values.quota, quotaPerUSD))
  const expiryValid =
    (currentKey && values.days === original.days) ||
    Number.isFinite(expirySeconds(values.days, nowSeconds()))
  const ipValid =
    (currentKey && values.ips === original.ips) ||
    parseKeyIpAllowlist(values.ips) !== undefined
  const nameTooLong = [...values.name.trim()].length > 50
  const canSave =
    !!values.name.trim() &&
    !nameTooLong &&
    validGroup &&
    validVersion &&
    quotaValid &&
    dailyValid &&
    expiryValid &&
    ipValid &&
    !busy &&
    !conflict &&
    !draftPending &&
    !draftRejected

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!canSave || inFlight.current) return
    inFlight.current = true
    setBusy(true)
    setError('')
    const epoch = getAuthSessionEpoch()
    const active = () => mounted.current && epoch === getAuthSessionEpoch()
    if (currentKey) {
      const payload = updateFixedKeyPayload(
        currentKey,
        values,
        original,
        quotaPerUSD,
        nowSeconds(),
        multiple && changedGroup ? routes : undefined
      )
      if (Object.keys(payload).length === 2) {
        inFlight.current = false
        onClose()
        return
      }
      try {
        requireServerSuccess(await updateApiKey(payload))
        if (!active()) return
        triggerRefresh()
        toast.success(t(SUCCESS_MESSAGES.API_KEY_UPDATED))
        onClose()
      } catch (err) {
        if (!active()) return
        if (isAxiosError(err) && err.response?.status === 409) {
          setConflict(true)
          triggerRefresh()
        } else {
          setError(t(ERROR_MESSAGES.UPDATE_FAILED))
          handleServerError(err, t(ERROR_MESSAGES.UPDATE_FAILED))
        }
      } finally {
        if (active()) {
          inFlight.current = false
          setBusy(false)
        }
      }
      return
    }
    try {
      requireServerSuccess(
        await createApiKey(
          createFixedKeyPayload(
            values,
            quotaPerUSD,
            nowSeconds(),
            multiple ? routes : undefined
          )
        )
      )
      if (!active()) return
      triggerRefresh()
      toast.success(t(SUCCESS_MESSAGES.API_KEY_CREATED))
      onCreated?.()
      onClose()
    } catch (err) {
      if (!active()) return
      // A lost response can be a successful write. Refresh; never auto-replay.
      triggerRefresh()
      setError(
        t('Could not confirm key creation. Check the list before trying again.')
      )
      handleServerError(err, t(ERROR_MESSAGES.CREATE_FAILED))
    } finally {
      if (active()) {
        inFlight.current = false
        setBusy(false)
      }
    }
  }

  const saveLabel = currentKey ? t('Save changes') : t('Create')

  const fields = (
    <div
      data-slot='api-key-form-body'
      className='min-h-0 flex-1 space-y-4 overflow-y-auto overscroll-contain px-4 py-4 sm:px-6'
    >
      <div className='grid grid-cols-1 gap-3 sm:grid-cols-3'>
        <div className='grid gap-1.5'>
          <Label htmlFor='fixed-key-name'>{t('Token Name')}</Label>
          <Input
            id='fixed-key-name'
            autoComplete='off'
            placeholder={t('Enter token name')}
            value={values.name}
            onChange={(event) => set('name', event.target.value)}
            required
            aria-invalid={nameTooLong}
          />
          {nameTooLong && (
            <p className='text-destructive text-xs'>
              {t('Token name is too long')}
            </p>
          )}
        </div>
        <div className='grid gap-1.5'>
          <Label htmlFor='fixed-key-quota'>
            {currentKey ? t('Remaining quota (USD)') : t('Maximum quota (USD)')}
          </Label>
          <Input
            id='fixed-key-quota'
            inputMode='decimal'
            placeholder={t('Unlimited')}
            value={values.quota}
            onChange={(event) => set('quota', event.target.value)}
            aria-invalid={!quotaValid}
          />
          {!quotaValid && (
            <p className='text-destructive text-xs'>
              {t('Quota must be zero or greater')}
            </p>
          )}
        </div>
        <div className='grid gap-1.5'>
          <Label htmlFor='fixed-key-expiry'>{t('Validity (days)')}</Label>
          <Input
            id='fixed-key-expiry'
            inputMode='numeric'
            placeholder={t('Never expires')}
            value={values.days}
            onChange={(event) => set('days', event.target.value)}
            aria-invalid={!expiryValid}
          />
          {!expiryValid && (
            <p className='text-destructive text-xs'>
              {t('Enter a positive whole number of days or leave it blank.')}
            </p>
          )}
          {currentKey &&
            currentKey.expired_time !== -1 &&
            values.days === original.days && (
              <p className='text-muted-foreground text-xs'>
                {t('Current expiry: {{date}}', {
                  date: new Date(
                    currentKey.expired_time * 1000
                  ).toLocaleString(),
                })}
              </p>
            )}
        </div>
      </div>
      {legacy && (
        <div className='rounded-md border p-3 text-xs' role='note'>
          {multiple
            ? t(
                'This key uses legacy routing. Saving replaces it with the groups below.'
              )
            : t(
                'This key uses legacy routing. Leave the group unchanged to keep its current routing. Selecting a group switches the key to that group only.'
              )}
          {changedGroup && (
            <Button
              type='button'
              variant='ghost'
              size='xs'
              onClick={() =>
                setValues((previous) => ({
                  ...previous,
                  group: original.group,
                  multiple: original.multiple,
                  multi: original.multi,
                }))
              }
            >
              {t('Keep current routing')}
            </Button>
          )}
          {!validVersion && (
            <p className='text-destructive'>
              {t('Reload the key settings before changing its routing.')}
            </p>
          )}
        </div>
      )}
      {!!original.group &&
        !groups.some(({ id }) => id === original.group) &&
        !changedGroup && (
          <p className='text-muted-foreground text-xs' role='note'>
            {t(
              'The current group is unavailable. Select an authorized group to change it.'
            )}
          </p>
        )}
      {draftRejected && (
        <div
          className='flex flex-wrap items-center justify-between gap-2 rounded-md border p-2 text-xs'
          role='status'
        >
          <p>
            {t(
              'The group or model from the catalogue is unavailable. Select an authorized option.'
            )}
          </p>
          <Button
            type='button'
            variant='outline'
            size='xs'
            onClick={() => {
              setDraftModel(undefined)
              setUnavailableInitialGroup(false)
            }}
          >
            {t('Discard catalogue draft')}
          </Button>
        </div>
      )}
      <div className='space-y-1.5'>
        <div
          role='group'
          aria-label={t('Groups for this key')}
          className='flex flex-wrap gap-1.5'
        >
          {[false, true].map((several) => (
            <Button
              key={String(several)}
              type='button'
              size='sm'
              variant={several === multiple ? 'default' : 'secondary'}
              className='rounded-full px-3'
              aria-pressed={several === multiple}
              // A catalogue model must first be tied to its group or discarded.
              disabled={
                busy ||
                unavailableInitialGroup ||
                (!!draftModel && !verifiedDraft)
              }
              onClick={() => chooseMultiple(several)}
            >
              {several ? t('Several groups') : t('One group')}
            </Button>
          ))}
        </div>
        <p className='text-muted-foreground text-xs'>
          {multiple
            ? t(
                'One key calls models from several groups. Each model always uses one group and its rate.'
              )
            : t('Every model of this key uses the same group and rate.')}
        </p>
      </div>
      <KeyGroupCards
        groups={groups}
        selected={
          multiple ? multi.routes.map(({ group }) => group) : [values.group]
        }
        multiple={multiple}
        full={multi.routes.length >= maxGroups}
        previewDetails={previewDetails}
        statuses={groupStatuses}
        disabled={busy || draftPending}
        onChange={(group) => {
          if (multiple) {
            set('multi', toggleGroup(multi, group))
            return
          }
          set('group', group)
          if (draftModel) setUnavailableInitialGroup(false)
        }}
      />
      {multiple && (
        <div ref={routesSection}>
          <KeyGroupRoutes
            draft={multi}
            groups={groups}
            catalogue={catalogue.catalogue}
            shared={shared}
            loading={catalogue.loading}
            failed={catalogue.failed}
            disabled={busy}
            onChange={(next) => set('multi', next)}
            onRetry={catalogue.retry}
          />
        </div>
      )}
      {multiple && emptyRoute && !catalogue.loading && (
        <p role='status' className='text-destructive text-xs'>
          {t('Select at least one model for group {{group}}', {
            group:
              groups.find(({ id }) => id === emptyRoute.group)?.label ??
              emptyRoute.group,
          })}
        </p>
      )}
      <div className='space-y-3 rounded-md border px-3 py-2.5'>
        <Button
          type='button'
          variant='ghost'
          className='w-full justify-start px-0'
          aria-expanded={advanced}
          onClick={() => setAdvanced(!advanced)}
        >
          {t('Advanced Settings')}
        </Button>
        {advanced && (
          <div className='space-y-3'>
            <div className='grid gap-1.5'>
              <Label htmlFor='fixed-key-daily'>{t('Daily limit (USD)')}</Label>
              <Input
                id='fixed-key-daily'
                inputMode='decimal'
                placeholder={t('Unlimited')}
                value={values.dailyQuota}
                onChange={(event) => set('dailyQuota', event.target.value)}
                aria-invalid={!dailyValid}
                disabled={busy}
              />
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Resets at midnight in Beijing. Leave blank or enter 0 for no daily limit.'
                )}
              </p>
              {!dailyValid && (
                <p className='text-destructive text-xs'>
                  {t('Enter a valid amount or leave this field blank.')}
                </p>
              )}
              {!!currentKey?.daily_quota &&
                currentKey.daily_used_quota != null && (
                  <p className='text-muted-foreground text-xs'>
                    {t('{{used}} of {{total}} used', {
                      used: formatQuota(currentKey.daily_used_quota),
                      total: formatQuota(currentKey.daily_quota),
                    })}
                  </p>
                )}
            </div>
            {!multiple && (!legacy || changedGroup) && (
              <div className='space-y-1'>
                <div className='flex items-center justify-between gap-2'>
                  <Label htmlFor='fixed-key-transfer'>
                    {t('Allow automatic group transfer')}
                  </Label>
                  <Switch
                    id='fixed-key-transfer'
                    checked={values.autoTransfer}
                    disabled={busy}
                    onCheckedChange={(checked) => set('autoTransfer', checked)}
                  />
                </div>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'If this group closes, move this key to a replacement at the same or lower rate. A higher rate pauses the key until you confirm.'
                  )}
                </p>
              </div>
            )}
            {!multiple && (
              <div className='flex items-center justify-between gap-2'>
                <Label htmlFor='fixed-key-model-limit'>
                  {t('Model limits enabled')}
                </Label>
                <Switch
                  id='fixed-key-model-limit'
                  checked={values.modelLimited}
                  disabled={busy || draftPending || draftRejected}
                  onCheckedChange={(checked) =>
                    editModelLimit(checked, values.models)
                  }
                />
              </div>
            )}
            {!multiple && values.modelLimited && (
              <div className='grid gap-1.5'>
                <Label>{t('Model allowlist')}</Label>
                <MultiSelect
                  options={modelOptions}
                  selected={values.models}
                  onChange={(choices) => editModelLimit(true, choices)}
                  placeholder={t('Select models')}
                  disabled={
                    busy ||
                    draftPending ||
                    !modelsAvailable ||
                    models.isFetching ||
                    models.isError
                  }
                />
                {models.isError && (
                  <Button
                    type='button'
                    size='xs'
                    variant='outline'
                    onClick={() => void models.refetch()}
                  >
                    {t('Retry')}
                  </Button>
                )}
                {!values.models.length && (
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Model restrictions are enabled with an empty allowlist. This key cannot use any model.'
                    )}
                  </p>
                )}
              </div>
            )}
            <div className='grid gap-1.5'>
              <Label htmlFor='fixed-key-ip-list'>
                {t('IP Whitelist (supports CIDR)')}
              </Label>
              <Textarea
                id='fixed-key-ip-list'
                value={values.ips}
                aria-invalid={!ipValid}
                placeholder={'192.0.2.1\n2001:db8::/32'}
                onChange={(event) => set('ips', event.target.value)}
              />
              {!ipValid && (
                <p className='text-destructive text-xs'>
                  {t('Enter valid IP addresses or networks, one per line.')}
                </p>
              )}
            </div>
            <div className='flex items-center justify-between gap-2'>
              <Label htmlFor='fixed-key-query-user-quota'>
                {t('Allow querying user quota')}
              </Label>
              <Switch
                id='fixed-key-query-user-quota'
                checked={values.allowUserQuotaQuery}
                disabled={busy}
                onCheckedChange={(checked) =>
                  set('allowUserQuotaQuery', checked)
                }
              />
            </div>
          </div>
        )}
      </div>
      {error && (
        <p role='alert' className='text-destructive text-sm'>
          {error}
        </p>
      )}
      {conflict && (
        <div
          role='alert'
          className='flex items-center justify-between gap-2 rounded-md border p-2 text-sm'
        >
          <p>{t('This key changed elsewhere. Reload before saving.')}</p>
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => void onReload()}
          >
            {t('Reload')}
          </Button>
        </div>
      )}
    </div>
  )

  return (
    <form
      className='flex min-h-0 flex-1 flex-col'
      onSubmit={submit}
      noValidate
      aria-busy={busy}
    >
      {fields}
      <DialogFooter className='m-0 shrink-0 flex-row flex-wrap items-center gap-2 px-4 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] sm:px-6'>
        {multiple && shared.length > 0 && (
          // The choices sit below the group list; a default must not go unseen.
          <Button
            type='button'
            variant='link'
            className='me-auto h-auto min-h-8 basis-full justify-start px-0 text-start whitespace-normal sm:basis-auto'
            onClick={() =>
              routesSection.current?.scrollIntoView({ block: 'start' })
            }
          >
            {t(
              'Models in more than one group: {{count}}. Check which group each one uses.',
              { count: shared.length }
            )}
          </Button>
        )}
        <Button
          type='button'
          variant='outline'
          className='flex-1 sm:flex-none'
          onClick={onClose}
          disabled={busy}
        >
          {t('Cancel')}
        </Button>
        <Button
          type='submit'
          className='flex-1 sm:flex-none'
          disabled={!canSave}
        >
          {busy ? t('Saving...') : saveLabel}
        </Button>
      </DialogFooter>
    </form>
  )
}
