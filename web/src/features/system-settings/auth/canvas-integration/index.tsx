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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { CheckCircle2, ChevronDown, Info, KeyRound } from 'lucide-react'
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { canvasLinkConfigKey } from '@/features/canvas-link/hooks/use-canvas-site-url'
import { toIntlLocale } from '@/i18n/languages'
import { getAuthSessionEpoch } from '@/lib/auth-session'
import { formatNumber } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import { getServerErrorStatus } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { SettingsCard } from '../../components/settings-card'
import {
  SettingsFormGrid,
  SettingsSwitchField,
  SettingsFormSwitch,
  SettingsFormField,
} from '../../components/settings-form-layout'
import { SettingsPageFormActions } from '../../components/settings-page-context'
import { useResetForm } from '../../hooks/use-reset-form'
import {
  canvasCallbackUrl,
  canvasWriteIssue,
  deactivatePreviousCanvasSecret,
  getCanvasIntegration,
  isCanvasCallbackUrl,
  reviewCanvasKeyName,
  rotateCanvasSecret,
  updateCanvasIntegration,
  type CanvasIntegrationConfig,
} from './api'
import {
  CanvasTextKeyFields,
  MAX_TEXT_MODEL_LENGTH,
  MAX_TEXT_MODELS,
} from './text-key-fields'

function splitLines(value: string): string[] {
  return [
    ...new Set(
      value
        .split('\n')
        .map((line) => line.trim())
        .filter(Boolean)
    ),
  ]
}

function canvasFormValues(config: CanvasIntegrationConfig) {
  return {
    enabled: config.enabled,
    site_url: config.site_url,
    token_name: config.token_name,
    extra_callbacks: config.redirect_uris
      .filter((uri) => uri !== canvasCallbackUrl(config.site_url))
      .join('\n'),
    allowed_groups: config.allowed_groups.join('\n'),
    secret: '',
    text_token_enabled: config.text_token_enabled,
    text_token_name: config.text_token_name,
    text_models: config.text_models.join('\n'),
  }
}

function isTransientRead(error: unknown) {
  const status = getServerErrorStatus(error)
  if (status !== undefined) {
    return status === 408 || status === 429 || (status >= 500 && status < 600)
  }
  return (
    isAxiosError(error) &&
    ['ERR_NETWORK', 'ECONNABORTED', 'ETIMEDOUT'].includes(error.code ?? '')
  )
}

type WriteNotice = 'changed' | 'review' | 'unknown' | 'unconfirmed'

type PanelAction = 'save' | 'rotate' | 'retire' | 'refresh'
type AdminRead = { signal: AbortSignal; data?: CanvasIntegrationConfig }

const reviewHash = '#canvas-legacy-name-review'

export function CanvasIntegrationPanel() {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const epoch = useAuthStore(getAuthSessionEpoch)
  // Choose once at mount. A hash change cannot replace a live form or reveal one.
  const [reviewOnly] = useState(
    () => typeof window !== 'undefined' && window.location.hash === reviewHash
  )
  if (user?.role !== ROLE.SUPER_ADMIN) {
    return <ErrorState title={t('Permission denied')} />
  }
  if (reviewOnly) {
    return <CanvasNameReview key={epoch} userId={user.id} epoch={epoch} />
  }
  return <CanvasIntegrationLoader key={epoch} userId={user.id} epoch={epoch} />
}

function CanvasNameReview(props: { userId: number; epoch: number }) {
  const { t } = useTranslation()
  const [result, setResult] = useState<
    'idle' | 'pending' | 'unknown' | 'denied' | boolean
  >('idle')
  const active = useRef<AbortController | null>(null)

  useLayoutEffect(() => {
    const request = new AbortController()
    active.current = request
    // Latch a same-session demotion even if React batches two store updates.
    const unsubscribe = useAuthStore.subscribe(({ auth }) => {
      if (
        auth.user?.role !== ROLE.SUPER_ADMIN ||
        auth.user.id !== props.userId ||
        getAuthSessionEpoch() !== props.epoch
      ) {
        request.abort()
        setResult('denied')
      }
    })
    return () => {
      unsubscribe()
      request.abort()
    }
  }, [props.userId, props.epoch])

  async function check() {
    const request = active.current
    if (!request || request.signal.aborted) return
    active.current = null // one explicit check per mount, never an editor refresh
    setResult('pending')
    try {
      const saved = await reviewCanvasKeyName(request.signal)
      if (!request.signal.aborted) setResult(saved ?? 'unknown')
    } catch (error) {
      if (request.signal.aborted) return
      const status = getServerErrorStatus(error)
      setResult(status === 401 || status === 403 ? 'denied' : 'unknown')
    }
  }

  if (result === 'denied') return <ErrorState title={t('Permission denied')} />
  return (
    <Alert>
      <Info />
      <AlertTitle>{t('Canvas key name check (read-only)')}</AlertTitle>
      <AlertDescription className='space-y-2'>
        {result === 'idle' && (
          <Button type='button' onClick={() => void check()}>
            {t('Check')}
          </Button>
        )}
        {result === 'pending' && t('Checking…')}
        {result === 'unknown' &&
          t('The check was inconclusive. It does not change settings.')}
        {typeof result === 'boolean' && (
          <>
            <p>
              {t(
                'The saved Canvas API key name matches the default text key name. This configuration cannot authorize new connections. This view is read-only.'
              )}
            </p>
            <p>
              {t('Saved switch state')}: {result ? t('Enabled') : t('Disabled')}
            </p>
          </>
        )}
      </AlertDescription>
    </Alert>
  )
}

function CanvasIntegrationLoader(props: { userId: number; epoch: number }) {
  const { t } = useTranslation()
  const request = useRef<AdminRead | null>(null)
  const [verification, setVerification] = useState<
    AdminRead | 'verified' | null
  >(null)
  const query = useQuery({
    queryKey: ['canvas-integration', props.userId],
    queryFn: async ({ signal }) => {
      const read: AdminRead = { signal }
      request.current = read
      try {
        const config = await getCanvasIntegration(signal)
        if (!signal.aborted && request.current === read) {
          read.data = config
          // A response alone is not authorization: wait for this exact object
          // to reach the observer. Keep the mounted form across later reads.
          setVerification((old) => (old === 'verified' ? old : read))
        }
        return config
      } catch (error) {
        const status = getServerErrorStatus(error)
        // Replace, rather than retain, the last snapshot after losing access.
        if (status === 401 || status === 403) return null
        throw error
      }
    },
    // Match the actual parsed response by identity, even for equal values.
    structuralSharing: false,
    // A manual refresh should report a transport failure, not queue a write
    // unlock for an unspecified future reconnect.
    networkMode: 'offlineFirst',
    retry: false,
    gcTime: 0,
    staleTime: 0,
    refetchOnMount: 'always',
    refetchOnWindowFocus: false,
    meta: { errorToast: false, redirectOnInternalServerError: false },
  })
  const transient = query.isRefetchError && isTransientRead(query.error)
  const verifiedHere = verification === 'verified'
  if (verifiedHere && (query.data === null || (query.isError && !transient))) {
    setVerification(null)
  } else if (verification && !verifiedHere && !query.isFetching) {
    // Discard a cancelled or superseded first read, including cache writes.
    const matches =
      query.isSuccess &&
      verification.data === query.data &&
      !verification.signal.aborted
    setVerification(matches ? 'verified' : null)
  }

  const refresh = async () => {
    // refetch may return a reverted or superseding snapshot on cancellation.
    // Accept only the GET started by this call, never a cache write.
    const previous = request.current
    const pending = query.refetch()
    const read = request.current
    const result = await pending
    return read &&
      read !== previous &&
      read === request.current &&
      !read.signal.aborted &&
      result.isSuccess &&
      read.data === result.data
      ? result.data
      : null
  }

  if (query.data === null) return <ErrorState title={t('Permission denied')} />
  if (
    (query.isError && !(transient && verifiedHere)) ||
    (!verifiedHere && !query.isFetching)
  ) {
    return <ErrorState onRetry={() => void query.refetch()} />
  }
  if (!query.data || !verifiedHere) return <LoadingState />
  return (
    <CanvasIntegrationForm
      config={query.data}
      userId={props.userId}
      epoch={props.epoch}
      readFailed={transient}
      reading={query.isFetching}
      refresh={refresh}
    />
  )
}

function CanvasIntegrationForm(props: {
  config: CanvasIntegrationConfig
  userId: number
  epoch: number
  readFailed: boolean
  reading: boolean
  refresh: () => Promise<CanvasIntegrationConfig | null>
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [action, setAction] = useState<PanelAction>()
  const saving = action === 'save'
  const rotating = action === 'rotate'
  const retiring = action === 'retire'
  // Each operation belongs to this mounted form, not just this account.
  const active = useRef<AbortController | 'idle' | null>(null)
  useLayoutEffect(() => {
    active.current = 'idle'
    return () => {
      const operation = active.current
      active.current = null
      if (operation && operation !== 'idle') operation.abort()
    }
  }, [])
  const [confirmRotation, setConfirmRotation] = useState(false)
  const [confirmRetirement, setConfirmRetirement] = useState(false)
  const [keepPrevious, setKeepPrevious] = useState(true)
  const [newSecret, setNewSecret] = useState('')
  const [notice, setNotice] = useState<WriteNotice>()
  const [received, setReceived] = useState<CanvasIntegrationConfig | null>(null)
  const formSchema = useMemo(
    () =>
      z
        .object({
          enabled: z.boolean(),
          site_url: z
            .string()
            .trim()
            .refine(
              (value) => value === '' || Boolean(canvasCallbackUrl(value)),
              t('Enter a valid website URL without a query or fragment.')
            ),
          token_name: z.string().trim().min(1, t('Required')).max(100),
          extra_callbacks: z
            .string()
            .refine(
              (value) => splitLines(value).every(isCanvasCallbackUrl),
              t('Enter one valid callback URL per line.')
            ),
          allowed_groups: z.string(),
          secret: z
            .string()
            .refine(
              (value) => value.trim() === '' || value.trim().length >= 32,
              t('Use a shared secret of at least 32 characters.')
            ),
          text_token_enabled: z.boolean(),
          text_token_name: z.string().trim().min(1, t('Required')).max(50),
          text_models: z.string().refine((value) => {
            const models = splitLines(value)
            return (
              models.length <= MAX_TEXT_MODELS &&
              models.every(
                (model) =>
                  model.length <= MAX_TEXT_MODEL_LENGTH && !model.includes(',')
              )
            )
          }, t('Enter up to 50 model names without commas, each up to 128 characters.')),
        })
        .superRefine((value, context) => {
          if (value.text_token_name === value.token_name) {
            context.addIssue({
              code: 'custom',
              path: ['text_token_name'],
              message: t('Use a different name from the Canvas API key.'),
            })
          }
          if (
            value.text_token_enabled &&
            !splitLines(value.text_models).length
          ) {
            context.addIssue({
              code: 'custom',
              path: ['text_models'],
              message: t('Enter at least one text model.'),
            })
          }
          if (!value.enabled) return
          if (!value.site_url) {
            context.addIssue({
              code: 'custom',
              path: ['site_url'],
              message: t('Required'),
            })
          }
          if (!props.config.secret_configured && !value.secret.trim()) {
            context.addIssue({
              code: 'custom',
              path: ['secret'],
              message: t(
                'Add or generate a shared secret before enabling Canvas Studio.'
              ),
            })
          }
        }),
    [t, props.config.secret_configured]
  )
  type FormValues = z.infer<typeof formSchema>
  const defaults = useMemo(() => canvasFormValues(props.config), [props.config])
  const form = useForm<FormValues>({
    resolver: zodResolver(formSchema),
    defaultValues: defaults,
  })
  useResetForm(form, defaults)
  const siteUrl = useWatch({ control: form.control, name: 'site_url' })
  const callback = canvasCallbackUrl(siteUrl)
  const busy = saving || rotating || retiring
  const stale =
    props.readFailed || (notice !== undefined && notice !== 'unconfirmed')
  const writeBlocked = busy || stale || props.reading

  // Close outstanding confirmations before commit, without clearing a
  // one-time value already received in the live copy dialog.
  if (props.readFailed && (confirmRotation || confirmRetirement)) {
    setConfirmRotation(false)
    setConfirmRetirement(false)
  }

  // Consume this refresh once, only after the observer adopts its exact GET.
  // A read does not confirm a lost write receipt.
  if (received && props.config === received) {
    setNotice((old) =>
      old === 'unknown' || old === 'unconfirmed' ? 'unconfirmed' : undefined
    )
    setReceived(null)
  }

  const key = ['canvas-integration', props.userId]
  const authorized = () => {
    const user = useAuthStore.getState().auth.user
    return (
      user?.id === props.userId &&
      user.role === ROLE.SUPER_ADMIN &&
      getAuthSessionEpoch() === props.epoch &&
      queryClient.getQueryData(key) != null
    )
  }

  const canWrite = () => {
    const state = queryClient.getQueryState(key)
    return (
      !writeBlocked &&
      state?.status === 'success' &&
      state.fetchStatus === 'idle' &&
      state.data === props.config
    )
  }

  const updateConfig = (
    current: () => boolean,
    config: CanvasIntegrationConfig | null
  ) => {
    if (!current()) return false
    // Discard reads started before this write result.
    void queryClient.cancelQueries({ queryKey: key, exact: true })
    if (!current()) return false
    queryClient.setQueryData(key, config)
    if (!config || !current()) return false
    setNotice(undefined)
    void queryClient.invalidateQueries({ queryKey: canvasLinkConfigKey })
    return current()
  }

  const reportFailure = (
    current: () => boolean,
    error: unknown,
    fallback: string
  ) => {
    const status = getServerErrorStatus(error)
    if (status === 401 || status === 403) {
      updateConfig(current, null)
      return
    }
    const issue = canvasWriteIssue(error)
    if (
      status === 409 ||
      status === undefined ||
      status === 408 ||
      status >= 500
    ) {
      // One persistent alert; never ask the admin to reload the entire page.
      setConfirmRotation(false)
      setConfirmRetirement(false)
      setNotice(issue === 'review' || issue === 'changed' ? issue : 'unknown')
      return
    }
    toast.error(
      issue === 'invalid' ? t('Invalid canvas link configuration') : fallback
    )
  }

  // Acquire before async form validation. A late callback cannot act on
  // another mount's cache, dialog, notifications or busy state.
  const run = async (
    kind: PanelAction,
    perform: (current: () => boolean, signal: AbortSignal) => Promise<void>
  ) => {
    if (
      active.current !== 'idle' ||
      !authorized() ||
      (kind === 'refresh' ? props.reading : !canWrite())
    ) {
      return
    }
    const operation = new AbortController()
    active.current = operation
    const current = () => active.current === operation && authorized()
    setAction(kind)
    try {
      await perform(current, operation.signal)
    } catch (error) {
      if (!current() || kind === 'refresh') return
      reportFailure(
        current,
        error,
        kind === 'rotate'
          ? t('Could not generate a shared secret')
          : t('Failed to save settings')
      )
    } finally {
      if (current()) {
        active.current = 'idle'
        setAction(undefined)
      }
    }
  }

  const refresh = () =>
    run('refresh', async (current) => {
      const data = await props.refresh()
      if (current() && data === queryClient.getQueryData(key)) setReceived(data)
    })

  // No credentials or one-time replies in the query/mutation cache.
  const save = () =>
    run('save', (current, signal) =>
      form.handleSubmit(async (values) => {
        if (!current() || !canWrite()) return
        const suggested = canvasCallbackUrl(values.site_url)
        const config = await updateCanvasIntegration(
          {
            enabled: values.enabled,
            site_url: values.site_url,
            token_name: values.token_name,
            redirect_uris: [
              ...new Set(
                [suggested, ...splitLines(values.extra_callbacks)].filter(
                  Boolean
                )
              ),
            ],
            allowed_groups: splitLines(values.allowed_groups),
            secret: values.secret.trim() || undefined,
            text_token_enabled: values.text_token_enabled,
            text_token_name: values.text_token_name,
            text_models: splitLines(values.text_models),
          },
          signal
        )
        if (!updateConfig(current, config)) return
        form.reset(canvasFormValues(config))
        if (!current()) return
        if (config.text_tokens_pending_revocation) {
          toast.warning(
            t(
              'Settings saved, but some issued text API keys could not be deleted yet. Save again to retry.'
            )
          )
        } else {
          toast.success(t('Settings saved successfully'))
        }
      })()
    )

  const rotate = () =>
    run('rotate', async (current, signal) => {
      const result = await rotateCanvasSecret(keepPrevious, signal)
      if (!updateConfig(current, result.config)) return
      form.setValue('secret', '', { shouldDirty: true })
      form.clearErrors('secret')
      if (!current()) return
      setConfirmRotation(false)
      if (current()) setNewSecret(result.secret)
    })

  const retirePrevious = () =>
    run('retire', async (current, signal) => {
      const config = await deactivatePreviousCanvasSecret(signal)
      if (!updateConfig(current, config)) return
      setConfirmRetirement(false)
      if (current()) toast.success(t('Previous shared secret deactivated'))
    })

  return (
    <div className='flex min-w-0 flex-col gap-6'>
      <CanvasSavedStatus
        config={props.config}
        notice={notice}
        stale={stale}
        readFailed={props.readFailed}
        refreshing={props.reading || action !== undefined}
        canInspect={
          !form.formState.isDirty &&
          !newSecret &&
          !confirmRotation &&
          !confirmRetirement
        }
        onRefresh={() => void refresh()}
      />
      <Form {...form}>
        <form
          onSubmit={(event) => {
            event.preventDefault()
            void save()
          }}
          className='min-w-0 space-y-6'
        >
          <SettingsPageFormActions
            onSave={() => void save()}
            isSaving={saving}
            isSaveDisabled={writeBlocked || !form.formState.isDirty}
          />
          <fieldset disabled={busy} className='min-w-0 space-y-6'>
            <SettingsCard
              title={t('Connect Canvas Studio')}
              description={t(
                'Deploy Canvas Studio independently and let members use their existing account and wallet.'
              )}
            >
              <SettingsFormGrid>
                <SettingsFormSwitch
                  control={form.control}
                  name='enabled'
                  label={t('Allow new Canvas authorizations')}
                >
                  {t(
                    'Turning this off stops new account links. Existing Canvas API keys remain active until revoked in API Keys.'
                  )}
                </SettingsFormSwitch>
                <SettingsFormField
                  control={form.control}
                  name='site_url'
                  label={t('Canvas website')}
                  description={t(
                    'The public address members use to open Canvas Studio.'
                  )}
                  render={({ field }) => (
                    <Input
                      {...field}
                      type='url'
                      placeholder='https://canvas.example.com'
                      autoComplete='off'
                    />
                  )}
                />
                <SettingsFormField
                  control={form.control}
                  name='token_name'
                  label={t('Canvas API key name')}
                  description={t(
                    'Members can find and revoke this key from API Keys.'
                  )}
                  render={({ field }) => (
                    <Input
                      {...field}
                      autoComplete='off'
                      placeholder='Canvas Studio'
                    />
                  )}
                />
                <div className='min-w-0 space-y-1.5 lg:col-span-2'>
                  <p className='text-sm font-medium'>
                    {t('Default callback URL')}
                  </p>
                  <p className='bg-muted/40 rounded-lg p-3 font-mono text-xs break-all'>
                    {callback ||
                      t(
                        'Enter the Canvas website to generate its callback URL.'
                      )}
                  </p>
                </div>
                <FormField
                  control={form.control}
                  name='secret'
                  render={({ field }) => (
                    <FormItem className='lg:col-span-2'>
                      <FormLabel>{t('Shared secret')}</FormLabel>
                      <div className='flex flex-wrap gap-2'>
                        <FormControl>
                          <Input
                            {...field}
                            type='password'
                            autoComplete='new-password'
                            className='min-w-0 flex-1 basis-52'
                            placeholder={
                              props.config.secret_configured
                                ? t('Configured — leave empty to keep it')
                                : t('Paste the Canvas server shared secret')
                            }
                          />
                        </FormControl>
                        <Button
                          type='button'
                          disabled={writeBlocked}
                          variant='outline'
                          onClick={() => {
                            setKeepPrevious(true)
                            setConfirmRotation(true)
                          }}
                        >
                          <KeyRound />
                          {props.config.secret_configured
                            ? t('Rotate secret')
                            : t('Generate secret')}
                        </Button>
                        {props.config.secret_slots > 1 && (
                          <Button
                            type='button'
                            disabled={writeBlocked}
                            variant='outline'
                            onClick={() => setConfirmRetirement(true)}
                          >
                            {t('Deactivate previous secret')}
                          </Button>
                        )}
                      </div>
                      <FormDescription>
                        {t(
                          'Use the same value for CANVAS_LINK_SECRET on the Canvas server. Saved secrets are never displayed again.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </SettingsFormGrid>
            </SettingsCard>
            <CanvasTextKeyFields />
            <Collapsible className='rounded-xl border'>
              <CollapsibleTrigger className='flex w-full items-center justify-between gap-3 p-4 text-start text-sm font-medium'>
                {t('Advanced settings')}
                <ChevronDown className='size-4 shrink-0' />
              </CollapsibleTrigger>
              <CollapsibleContent className='px-4 pb-5'>
                <SettingsFormGrid>
                  <SettingsFormField
                    control={form.control}
                    name='extra_callbacks'
                    label={t('Additional callback URLs')}
                    description={t(
                      'One exact URL per line. The default callback above is always included.'
                    )}
                    render={({ field }) => <Textarea {...field} rows={3} />}
                  />
                  <SettingsFormField
                    control={form.control}
                    name='allowed_groups'
                    label={t('Allowed account groups')}
                    description={t(
                      'Leave empty to allow all account groups. Otherwise enter one group name per line.'
                    )}
                    render={({ field }) => <Textarea {...field} rows={3} />}
                  />
                </SettingsFormGrid>
              </CollapsibleContent>
            </Collapsible>
          </fieldset>
        </form>
      </Form>
      {!stale && <CanvasDeployment config={props.config} />}
      <ConfirmDialog
        open={confirmRotation}
        onOpenChange={(open) => {
          if (!rotating) setConfirmRotation(open)
        }}
        title={
          props.config.secret_configured
            ? t('Rotate shared secret')
            : t('Generate shared secret')
        }
        desc={t(
          'The new secret is shown once. Copy it to the Canvas server before closing the next dialog.'
        )}
        confirmText={t('Generate secret')}
        disabled={writeBlocked}
        isLoading={rotating}
        handleConfirm={() => void rotate()}
      >
        {props.config.secret_configured && (
          <SettingsSwitchField
            controlId='canvas-keep-secret'
            label={t('Keep the previous secret active')}
            description={t(
              'Allow the running Canvas server to keep working while you update its secret.'
            )}
            checked={keepPrevious}
            onCheckedChange={setKeepPrevious}
            disabled={rotating}
          />
        )}
      </ConfirmDialog>
      <Dialog
        open={Boolean(newSecret)}
        onOpenChange={(open) => {
          if (!open) setNewSecret('')
        }}
        title={t('Copy your new shared secret')}
        description={t(
          'Set CANVAS_LINK_SECRET on the Canvas server, then restart it. This value will not be shown again.'
        )}
        footer={<Button onClick={() => setNewSecret('')}>{t('Done')}</Button>}
      >
        <div className='flex min-w-0 flex-col gap-3'>
          <code className='bg-muted rounded-lg p-3 text-sm break-all'>
            {newSecret}
          </code>
          <CopyButton value={newSecret} variant='outline' size='default'>
            {t('Copy secret')}
          </CopyButton>
        </div>
      </Dialog>
      <ConfirmDialog
        open={confirmRetirement}
        onOpenChange={(open) => {
          if (!retiring) setConfirmRetirement(open)
        }}
        title={t('Deactivate previous shared secret')}
        desc={t(
          'Confirm Canvas Studio is using the new secret. Connections using the previous secret will stop working.'
        )}
        confirmText={t('Deactivate previous secret')}
        disabled={writeBlocked}
        isLoading={retiring}
        handleConfirm={() => void retirePrevious()}
      />
    </div>
  )
}

function CanvasSavedStatus(props: {
  config: CanvasIntegrationConfig
  notice?: WriteNotice
  stale: boolean
  readFailed: boolean
  refreshing: boolean
  canInspect: boolean
  onRefresh: () => void
}) {
  const { t, i18n } = useTranslation()
  const banner = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (props.stale && props.notice) {
      banner.current?.scrollIntoView?.({ block: 'nearest' })
    }
  }, [props.stale, props.notice])
  const config = props.config
  const legacy = config.validation_code === 'CANVAS_LINK_LEGACY_GROUPS'
  const review =
    config.validation_code === 'CANVAS_LINK_CONFIG_REVIEW_REQUIRED' ||
    config.missing_fields.includes('configuration') ||
    props.notice === 'review'
  let status: CanvasIntegrationConfig['status'] | 'unknown' = config.status
  if (status === 'ready' && (legacy || review)) status = 'incomplete'
  if (props.stale && status === 'ready') status = 'unknown'
  const StatusIcon = status === 'ready' ? CheckCircle2 : Info
  const statusLabels = {
    ready: 'Ready for new authorizations',
    unknown: 'Unknown',
    disabled: 'New authorizations disabled',
    incomplete: 'Configuration incomplete',
  } as const
  const fieldLabels: Record<string, string> = {
    site_url: 'Canvas website',
    redirect_uris: 'Default callback URL',
    secret: 'Shared secret',
    configuration: 'Configuration',
  }
  return (
    <Alert ref={banner}>
      <StatusIcon />
      <AlertTitle className='flex flex-wrap items-center gap-2'>
        {t('Saved configuration')}
        <Badge variant={status === 'ready' ? 'secondary' : 'outline'}>
          {t(statusLabels[status])}
        </Badge>
      </AlertTitle>
      <AlertDescription className='space-y-1'>
        {legacy && (
          <p className='text-destructive font-medium'>
            {t(
              'Legacy Canvas groups need a compatible gateway. New authorizations are blocked.'
            )}
          </p>
        )}
        {review && (!legacy || props.notice === 'review') && (
          <p className='text-destructive font-medium'>
            {t('Review the saved Canvas configuration before making changes.')}
          </p>
        )}
        {props.canInspect &&
          !props.stale &&
          !props.refreshing &&
          !props.notice &&
          config.configuration_source === 'database' &&
          config.validation_code === 'CANVAS_LINK_CONFIG_REVIEW_REQUIRED' && (
            <a
              className='underline'
              href={`/system-settings/auth/canvas${reviewHash}`}
              target='_blank'
              rel='noopener noreferrer'
            >
              {t('Canvas key name check (read-only)')} · {t('Open in new tab')}
            </a>
          )}
        {props.notice === 'changed' && (
          <p>
            {t(
              'Canvas settings changed. Refresh the saved values without discarding your edits.'
            )}
          </p>
        )}
        {(props.notice === 'unknown' || props.notice === 'unconfirmed') && (
          <p>
            {t(
              'The change may already have taken effect. Check the saved status before acting again. A generated secret cannot be retrieved.'
            )}
          </p>
        )}
        {props.readFailed && (
          <p>
            {t('Could not load the settings. Your draft is intact. Try again.')}
          </p>
        )}
        {props.stale && (
          <Button
            type='button'
            variant='outline'
            size='sm'
            disabled={props.refreshing}
            onClick={props.onRefresh}
          >
            {t('Refresh status')}
          </Button>
        )}
        {!props.stale && (
          <>
            <p>
              {config.secret_configured
                ? t('Active shared secrets: {{secrets}}', {
                    secrets: formatNumber(
                      config.secret_slots,
                      toIntlLocale(i18n.resolvedLanguage || i18n.language)
                    ),
                  })
                : t('Shared secret not configured')}
            </p>
            {config.missing_fields.length > 0 && (
              <p>
                {t('Complete these fields: {{fields}}', {
                  fields: config.missing_fields
                    .map((field) => t(fieldLabels[field]))
                    .join(', '),
                })}
              </p>
            )}
            {config.configuration_source === 'environment' && (
              <p>
                {t(
                  'Current values come from environment variables. Saving here makes the database settings authoritative.'
                )}
              </p>
            )}
          </>
        )}
      </AlertDescription>
    </Alert>
  )
}

function CanvasDeployment(props: { config: CanvasIntegrationConfig }) {
  const { t } = useTranslation()
  const snippet = [
    `STUDIO_PUBLIC_URL=${JSON.stringify(props.config.site_url)}`,
    `NEWAPI_PUBLIC_URL=${JSON.stringify(window.location.origin)}`,
    `NEWAPI_INTERNAL_URL=${JSON.stringify(window.location.origin)}`,
    'CANVAS_LINK_SECRET=',
  ].join('\n')
  return (
    <SettingsCard
      title={t('Canvas server configuration')}
      description={t(
        'Copy these saved addresses to the Canvas server environment, then fill in its shared secret.'
      )}
    >
      <div className='min-w-0 space-y-3'>
        <pre className='bg-muted/40 overflow-x-auto rounded-lg p-3 text-xs'>
          <code>{snippet}</code>
        </pre>
        <div className='flex flex-wrap gap-2'>
          <CopyButton value={snippet} variant='outline' size='default'>
            {t('Copy deployment configuration')}
          </CopyButton>
        </div>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Use an internal New API address for NEWAPI_INTERNAL_URL when available. Canvas Studio keeps its own project database and sends usage to this account wallet.'
          )}
        </p>
      </div>
    </SettingsCard>
  )
}
