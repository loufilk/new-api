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
import { CheckCircle2, ChevronDown, Info, KeyRound } from 'lucide-react'
import { useId, useMemo, useRef, useState } from 'react'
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
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { canvasLinkConfigKey } from '@/features/canvas-link/hooks/use-canvas-site-url'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import {
  getServerErrorMessage,
  getServerErrorSources,
  getServerErrorStatus,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { SettingsCard } from '../../components/settings-card'
import {
  SettingsFormGrid,
  SettingsSwitchContent,
  SettingsSwitchField,
  SettingsSwitchItem,
} from '../../components/settings-form-layout'
import { SettingsPageFormActions } from '../../components/settings-page-context'
import { useResetForm } from '../../hooks/use-reset-form'
import {
  canvasCallbackUrl,
  deactivatePreviousCanvasSecret,
  getCanvasIntegration,
  isCanvasCallbackUrl,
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
    canvas_groups: config.canvas_groups.join('\n'),
    secret: '',
    text_token_enabled: config.text_token_enabled,
    text_token_name: config.text_token_name,
    text_models: config.text_models.join('\n'),
  }
}

export function CanvasIntegrationPanel() {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  if (user?.role !== ROLE.SUPER_ADMIN) {
    return <ErrorState title={t('Permission denied')} />
  }
  return <CanvasIntegrationLoader key={user.id} userId={user.id} />
}

function CanvasIntegrationLoader(props: { userId: number }) {
  const editorId = useId()
  const query = useQuery({
    queryKey: ['canvas-integration', props.userId, editorId],
    queryFn: ({ signal }) => getCanvasIntegration(signal),
    retry: false,
    gcTime: 0,
    staleTime: 'static',
    refetchOnReconnect: false,
    refetchOnWindowFocus: false,
    meta: { errorToast: false, redirectOnInternalServerError: false },
  })
  if (!query.data) {
    if (query.isError)
      return <ErrorState onRetry={() => void query.refetch()} />
    return <LoadingState />
  }
  return <CanvasEditorSnapshot initial={query.data} />
}

// Never silently give a draft the revision of a later query result. Only
// this editor’s own acknowledged actions are allowed to advance its base.
function CanvasEditorSnapshot(props: {
  initial: Awaited<ReturnType<typeof getCanvasIntegration>>
}) {
  const { t } = useTranslation()
  const [snapshot, setSnapshot] = useState(props.initial)
  if (!('edit_revision' in snapshot)) {
    return (
      <ErrorState
        title={t('Configuration incomplete')}
        description={
          snapshot.validation_code === 'LEGACY_TOKEN_NAME_CONFLICT'
            ? t('Use a different name from the Canvas API key.')
            : t('Failed to load settings')
        }
      />
    )
  }
  return <CanvasIntegrationForm config={snapshot} onSaved={setSnapshot} />
}

function CanvasIntegrationForm(props: {
  config: CanvasIntegrationConfig
  onSaved: (value: CanvasIntegrationConfig) => void
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [rejected, setRejected] = useState(false)
  const [saving, setSaving] = useState(false)
  const [rotating, setRotating] = useState(false)
  const [retiring, setRetiring] = useState(false)
  const [confirmRetry, setConfirmRetry] = useState(false)
  const [confirmRotation, setConfirmRotation] = useState(false)
  const [confirmRetirement, setConfirmRetirement] = useState(false)
  const [keepPrevious, setKeepPrevious] = useState(true)
  const [newSecret, setNewSecret] = useState('')
  const pending = useRef(false)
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
          canvas_groups: z.string(),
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
  const pendingRevocation =
    !props.config.text_token_enabled &&
    Boolean(props.config.text_tokens_pending_revocation)
  const conflict =
    rejected || (pendingRevocation && !props.config.revocation_revision)
  const dirty = form.formState.isDirty
  const revision = props.config.edit_revision
  const retryRevision =
    !dirty && pendingRevocation ? props.config.revocation_revision : undefined
  const writeError = (error: unknown, fallback: string) => {
    if (
      getServerErrorStatus(error) === 409 &&
      getServerErrorSources(error).some(
        (source) => source.code === 'CANVAS_LINK_CONFIG_CHANGED'
      )
    ) {
      setRejected(true)
      setConfirmRetry(false)
      setConfirmRotation(false)
      setConfirmRetirement(false)
      return
    }
    toast.error(getServerErrorMessage(error, fallback))
  }

  const updateConfig = (config: CanvasIntegrationConfig) => {
    props.onSaved(config)
    void queryClient.invalidateQueries({ queryKey: canvasLinkConfigKey })
  }

  // Credentials stay in this form's memory; never retain mutation variables or
  // one-time secret responses in the shared query/mutation cache.
  const save = async (values: FormValues) => {
    if (pending.current || conflict || !dirty) return
    pending.current = true
    setSaving(true)
    try {
      const suggested = canvasCallbackUrl(values.site_url)
      const config = await updateCanvasIntegration({
        edit_revision: revision,
        enabled: values.enabled,
        site_url: values.site_url,
        token_name: values.token_name,
        redirect_uris: [
          ...new Set(
            [suggested, ...splitLines(values.extra_callbacks)].filter(Boolean)
          ),
        ],
        allowed_groups: splitLines(values.allowed_groups),
        canvas_groups: splitLines(values.canvas_groups),
        secret: values.secret.trim() || undefined,
        text_token_enabled: values.text_token_enabled,
        text_token_name: values.text_token_name,
        text_models: splitLines(values.text_models),
      })
      form.reset(canvasFormValues(config))
      updateConfig(config)
      if (
        config.text_tokens_pending_revocation &&
        !config.revocation_revision
      ) {
        setRejected(true)
      } else if (config.text_tokens_pending_revocation) {
        toast.warning(
          t(
            'Settings saved, but some issued text API keys could not be deleted yet. Save again to retry.'
          )
        )
      } else {
        toast.success(t('Settings saved successfully'))
      }
    } catch (error) {
      writeError(error, t('Failed to save settings'))
    } finally {
      pending.current = false
      setSaving(false)
    }
  }

  const retryRevocation = async () => {
    if (pending.current || conflict || !retryRevision) return
    pending.current = true
    setSaving(true)
    try {
      const config = await updateCanvasIntegration({
        edit_revision: revision,
        retry_revocation: retryRevision,
      })
      props.onSaved(config)
      setConfirmRetry(false)
      if (!config.text_tokens_pending_revocation) toast.success(t('Success'))
      else if (!config.revocation_revision) setRejected(true)
      else toast.warning(t('Pending'))
    } catch (error) {
      writeError(error, t('Failed to save settings'))
    } finally {
      pending.current = false
      setSaving(false)
    }
  }

  const rotate = async () => {
    if (pending.current || conflict) return
    pending.current = true
    setRotating(true)
    try {
      const result = await rotateCanvasSecret(revision, keepPrevious)
      updateConfig(result.config)
      form.setValue('secret', '', { shouldDirty: true })
      form.clearErrors('secret')
      setConfirmRotation(false)
      setNewSecret(result.secret)
    } catch (error) {
      writeError(error, t('Could not generate a shared secret'))
    } finally {
      pending.current = false
      setRotating(false)
    }
  }

  const retirePrevious = async () => {
    if (pending.current || conflict) return
    pending.current = true
    setRetiring(true)
    try {
      updateConfig(await deactivatePreviousCanvasSecret(revision))
      setConfirmRetirement(false)
      toast.success(t('Previous shared secret deactivated'))
    } catch (error) {
      writeError(error, t('Failed to save settings'))
    } finally {
      pending.current = false
      setRetiring(false)
    }
  }

  return (
    <div className='flex min-w-0 flex-col gap-6'>
      <CanvasSavedStatus config={props.config} />
      {conflict && (
        <Alert variant='destructive' role='alert'>
          <AlertDescription>
            {t(
              'Could not load or save the settings. Reload them before retrying to avoid overwriting another administrator’s changes.'
            )}
          </AlertDescription>
        </Alert>
      )}
      <Form {...form}>
        <form
          onSubmit={(event) => void form.handleSubmit(save)(event)}
          className='min-w-0 space-y-6'
        >
          <SettingsPageFormActions
            onSave={() => {
              if (retryRevision) setConfirmRetry(true)
              else void form.handleSubmit(save)()
            }}
            isSaving={saving}
            isSaveDisabled={busy || conflict || (!dirty && !retryRevision)}
          />
          <fieldset disabled={busy} className='min-w-0 space-y-6'>
            <SettingsCard
              title={t('Connect Canvas Studio')}
              description={t(
                'Deploy Canvas Studio independently and let members use their existing account and wallet.'
              )}
            >
              <SettingsFormGrid>
                <FormField
                  control={form.control}
                  name='enabled'
                  render={({ field }) => (
                    <SettingsSwitchItem>
                      <SettingsSwitchContent>
                        <FormLabel>
                          {t('Enable account linking and Canvas-only groups')}
                        </FormLabel>
                        <FormDescription>
                          {t(
                            'Turning this off blocks new account links. Existing members can no longer use Canvas-only groups for new requests. Their API keys remain active, so they can still track submitted tasks and download results.'
                          )}
                        </FormDescription>
                      </SettingsSwitchContent>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </SettingsSwitchItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name='site_url'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Canvas website')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          type='url'
                          placeholder='https://canvas.example.com'
                          autoComplete='off'
                        />
                      </FormControl>
                      <FormDescription>
                        {t(
                          'The public address members use to open Canvas Studio.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name='token_name'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Canvas API key name')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          autoComplete='off'
                          placeholder='Canvas Studio'
                        />
                      </FormControl>
                      <FormDescription>
                        {t(
                          'Members can find and revoke this key from API Keys.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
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
                          variant='outline'
                          disabled={conflict}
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
                            variant='outline'
                            disabled={conflict}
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
                  <FormField
                    control={form.control}
                    name='extra_callbacks'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Additional callback URLs')}</FormLabel>
                        <FormControl>
                          <Textarea {...field} rows={3} />
                        </FormControl>
                        <FormDescription>
                          {t(
                            'One exact URL per line. The default callback above is always included.'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={form.control}
                    name='allowed_groups'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Allowed account groups')}</FormLabel>
                        <FormControl>
                          <Textarea {...field} rows={3} />
                        </FormControl>
                        <FormDescription>
                          {t(
                            'This list controls account linking and access to Canvas-only groups for existing members. Enter one account group per line or leave blank to allow all groups.'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={form.control}
                    name='canvas_groups'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Canvas-only groups')}</FormLabel>
                        <FormControl>
                          <Textarea {...field} rows={3} />
                        </FormControl>
                        <FormDescription>
                          {t(
                            'Enter one exclusive group per line. The Canvas site can use models in these groups when it sends requests for linked members. Members with an individual grant can still use that group directly.'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </SettingsFormGrid>
              </CollapsibleContent>
            </Collapsible>
          </fieldset>
        </form>
      </Form>
      <CanvasDeployment config={props.config} />
      <ConfirmDialog
        open={confirmRetry}
        onOpenChange={(open) => {
          if (!saving) setConfirmRetry(open)
        }}
        title={t('Text API key')}
        destructive
        desc={t(
          "Created on the member's next Canvas authorization. Saving with this off deletes the text keys already issued."
        )}
        confirmText={t('Retry')}
        isLoading={saving}
        handleConfirm={() => void retryRevocation()}
      />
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
        isLoading={retiring}
        handleConfirm={() => void retirePrevious()}
      />
    </div>
  )
}

function CanvasSavedStatus(props: { config: CanvasIntegrationConfig }) {
  const { t, i18n } = useTranslation()
  const config = props.config
  const StatusIcon = config.status === 'ready' ? CheckCircle2 : Info
  const statusLabels = {
    ready: t('Canvas integration enabled'),
    disabled: t('Account linking and Canvas-only groups disabled'),
    incomplete: t('Configuration incomplete'),
  } as const
  const fieldLabels: Record<string, string> = {
    site_url: 'Canvas website',
    redirect_uris: 'Default callback URL',
    secret: 'Shared secret',
    configuration: 'Configuration',
  }
  return (
    <Alert>
      <StatusIcon />
      <AlertTitle className='flex flex-wrap items-center gap-2'>
        {t('Saved configuration')}
        <Badge variant={config.status === 'ready' ? 'secondary' : 'outline'}>
          {statusLabels[config.status]}
        </Badge>
      </AlertTitle>
      <AlertDescription className='space-y-1'>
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
        {!config.text_token_enabled &&
          Boolean(config.text_tokens_pending_revocation) && (
            <p>
              {t('Text API key name')}: {config.text_token_name} ·{' '}
              {t('Pending')}:{' '}
              {config.text_tokens_pending_revocation === -1
                ? t('Unknown')
                : formatNumber(
                    config.text_tokens_pending_revocation ?? 0,
                    toIntlLocale(i18n.resolvedLanguage || i18n.language)
                  )}
            </p>
          )}
        {config.missing_fields.length > 0 && (
          <p>
            {t('Complete these fields: {{fields}}', {
              fields: config.missing_fields
                .map((field) => t(fieldLabels[field] || field))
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
