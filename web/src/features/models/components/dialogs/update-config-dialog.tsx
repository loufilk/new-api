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
import { useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useForm, type Resolver } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { Dialog } from '@/components/dialog'
import { JsonCodeEditor } from '@/components/json-code-editor'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { handleServerError } from '@/lib/handle-server-error'

import { getDeployment, updateDeployment } from '../../api'
import {
  deploymentListPrefix,
  deploymentLookupKey,
  requireDeploymentDetails,
  useDeploymentCheck,
  writeOwnedDeployment,
  type DeploymentReadScope,
} from '../../lib/deployment-session'

const schema = z.object({
  image_url: z.string().optional(),
  traffic_port: z.coerce.number().int().min(1).max(65535).optional(),
  entrypoint: z.string().optional(),
  args: z.string().optional(),
  command: z.string().optional(),
  registry_username: z.string().optional(),
  registry_secret: z.string().optional(),
  env_json: z.string().optional(),
  secret_env_json: z.string().optional(),
})

type Values = z.input<typeof schema>

const UPDATE_CONFIG_FORM_ID = 'update-config-form'

function normalizeJsonObject(input?: string) {
  if (!input || !input.trim()) return undefined
  const parsed = JSON.parse(input)
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new Error('JSON must be an object')
  }
  return Object.fromEntries(
    Object.entries(parsed as Record<string, unknown>).map(([k, v]) => [
      k,
      String(v),
    ])
  ) as Record<string, string>
}

function canonicalJson(value: object) {
  return JSON.stringify(value, (_key, entry: unknown) =>
    entry && typeof entry === 'object' && !Array.isArray(entry)
      ? Object.fromEntries(
          Object.entries(entry).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
        )
      : entry
  )
}

function buildEnvUpdate(input: string | undefined, original: object) {
  if (!input?.trim()) return undefined
  const parsed: unknown = JSON.parse(input)
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed))
    throw new Error('Invalid environment values')
  if (canonicalJson(parsed) === canonicalJson(original)) return undefined
  // The write API accepts a dictionary of strings. Never silently coerce
  // values from an existing configuration into that narrower contract.
  if (!Object.values(parsed).every((value) => typeof value === 'string'))
    throw new Error('Invalid environment values')
  return parsed as Record<string, string>
}

async function loadConfig(deploymentId: string | number, signal: AbortSignal) {
  const details = await requireDeploymentDetails(deploymentId, () =>
    getDeployment(deploymentId, signal)
  )
  const raw = details.container_config
  if (!raw || typeof raw !== 'object' || Array.isArray(raw))
    throw new Error('Deployment configuration unavailable')
  const config = raw as Record<string, unknown>
  const { image_url, traffic_port, entrypoint, env_variables } = config
  if (
    typeof image_url !== 'string' ||
    typeof traffic_port !== 'number' ||
    !Number.isInteger(traffic_port) ||
    traffic_port < 0 ||
    traffic_port > 65535 ||
    (entrypoint !== null &&
      (!Array.isArray(entrypoint) ||
        !entrypoint.every((v) => typeof v === 'string'))) ||
    (env_variables !== null &&
      (!env_variables ||
        typeof env_variables !== 'object' ||
        Array.isArray(env_variables)))
  ) {
    throw new Error('Deployment configuration unavailable')
  }
  return {
    imageUrl: image_url,
    trafficPort: traffic_port || undefined,
    entrypoint: entrypoint ?? [],
    env: env_variables ?? {},
  }
}

export function UpdateConfigDialog({
  open,
  onOpenChange,
  deploymentId,
  canDispatch,
  reportCommandError,
  scope,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  deploymentId: string | number
  canDispatch: (id: string | number) => boolean
  reportCommandError: (
    id: string | number,
    error: unknown,
    label: string
  ) => void
  scope: DeploymentReadScope
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const form = useForm<Values>({
    resolver: zodResolver(schema) as unknown as Resolver<Values>,
    defaultValues: {
      image_url: '',
      traffic_port: undefined,
      entrypoint: '',
      args: '',
      command: '',
      registry_username: '',
      registry_secret: '',
      env_json: '',
      secret_env_json: '',
    },
  })

  const detailsCheck = useDeploymentCheck(
    scope,
    deploymentLookupKey(scope, 'update-details', deploymentId),
    open && !!deploymentId,
    (signal) => loadConfig(deploymentId, signal)
  )
  const details = detailsCheck.data
  const [hydrated, setHydrated] = useState<typeof details>()
  const submitting = useRef(false)
  const { isDirty } = form.formState
  const canSave = !!details && details === hydrated && detailsCheck.ready
  const conflict = !!details && !!hydrated && details !== hydrated && isDirty

  useEffect(() => {
    if (!open || !details || details === hydrated || conflict) return
    form.reset({
      image_url: details.imageUrl,
      traffic_port: details.trafficPort,
      entrypoint: details.entrypoint.join(' '),
      args: '',
      command: '',
      registry_username: '',
      registry_secret: '',
      env_json: Object.keys(details.env).length
        ? JSON.stringify(details.env, null, 2)
        : '',
      secret_env_json: '',
    })
    // Do not enable submit until the successful details snapshot populated the draft.
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setHydrated(details)
  }, [open, details, hydrated, conflict, form])

  const title = useMemo(
    () =>
      deploymentId
        ? `${t('Update configuration')} - ${deploymentId}`
        : t('Update configuration'),
    [deploymentId, t]
  )

  const onSubmit = async (values: Values) => {
    if (
      !open ||
      !deploymentId ||
      submitting.current ||
      !details ||
      !canSave ||
      !detailsCheck.current() ||
      !canDispatch(deploymentId)
    )
      return
    let env_variables: Record<string, string> | undefined
    try {
      env_variables = buildEnvUpdate(values.env_json, details.env)
    } catch {
      // Parser errors can contain a snippet of the form; keep them local and generic.
      form.setError('env_json', {
        message: t('Invalid JSON format or values out of allowed range'),
      })
      return
    }
    try {
      const secret_env_variables = normalizeJsonObject(values.secret_env_json)
      // The display joins argv for editing. Resending that display as a
      // split array would corrupt unchanged arguments that contain spaces.
      const entrypointText = values.entrypoint?.trim()
      const entrypoint =
        entrypointText && entrypointText !== details.entrypoint.join(' ').trim()
          ? entrypointText.split(' ').map((x) => x.trim()).filter(Boolean)
          : undefined
      const args = values.args
        ? values.args
            .split(' ')
            .map((x) => x.trim())
            .filter(Boolean)
        : undefined

      if (!detailsCheck.current() || !canDispatch(deploymentId)) return
      submitting.current = true
      const payload = {
        image_url: values.image_url?.trim() || undefined,
        traffic_port:
          typeof values.traffic_port === 'number'
            ? values.traffic_port
            : undefined,
        registry_username: values.registry_username?.trim() || undefined,
        registry_secret: values.registry_secret?.trim() || undefined,
        command: values.command?.trim() || undefined,
        ...(entrypoint?.length ? { entrypoint } : {}),
        ...(args?.length ? { args } : {}),
        ...(env_variables ? { env_variables } : {}),
        ...(secret_env_variables ? { secret_env_variables } : {}),
      }
      const res = await writeOwnedDeployment(
        scope,
        () => detailsCheck.current() && canDispatch(deploymentId),
        (config) => updateDeployment(deploymentId, payload, config)
      )
      if (!canDispatch(deploymentId)) return
      if (res.success) {
        toast.success(t('Updated successfully'))
        queryClient.invalidateQueries({
          queryKey: deploymentListPrefix(scope.owner),
        })
        onOpenChange(false)
        return
      }
      handleServerError(res, t('Update failed'))
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('Update failed')
      reportCommandError(deploymentId, err, msg)
    } finally {
      submitting.current = false
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={title}
      contentClassName='max-h-(--dialog-available-height) overflow-y-auto max-sm:w-screen max-sm:max-w-none max-sm:rounded-none max-sm:p-4 sm:max-w-3xl'
      contentHeight='auto'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form={UPDATE_CONFIG_FORM_ID}
            disabled={!canSave || form.formState.isSubmitting}
          >
            {form.formState.isSubmitting ? (
              <Loader2 className='mr-2 h-4 w-4 animate-spin' />
            ) : null}
            {t('Update')}
          </Button>
        </>
      }
    >
      {detailsCheck.pending ? (
        <div className='flex items-center justify-center py-10'>
          <Loader2 className='text-muted-foreground h-6 w-6 animate-spin' />
        </div>
      ) : !detailsCheck.ready ? (
        <div role='alert'>
          {t('Failed to load')}
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={detailsCheck.retry}
          >
            {t('Retry')}
          </Button>
        </div>
      ) : conflict ? (
        <div role='alert'>
          {t(
            'Could not load or save the settings. Reload them before retrying to avoid overwriting another administrator’s changes.'
          )}
        </div>
      ) : (
        <div className='max-h-[calc(100dvh-8.5rem)] overflow-y-auto py-2 pr-1 sm:max-h-[72vh]'>
          <Form {...form}>
            <form
              id={UPDATE_CONFIG_FORM_ID}
              onSubmit={(event) => {
                if (
                  !open ||
                  !deploymentId ||
                  !canSave ||
                  !detailsCheck.current() ||
                  !canDispatch(deploymentId)
                ) {
                  event.preventDefault()
                  return
                }
                void form.handleSubmit(onSubmit)(event)
              }}
              autoComplete='off'
              className='space-y-4'
            >
              <div className='grid gap-3 md:grid-cols-2 md:gap-4'>
                <FormField
                  control={form.control}
                  name='image_url'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Image')}</FormLabel>
                      <FormControl>
                        <Input placeholder='ollama/ollama:latest' {...field} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='traffic_port'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Port')}</FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={1}
                          max={65535}
                          value={
                            typeof field.value === 'number' ||
                            typeof field.value === 'string'
                              ? field.value
                              : ''
                          }
                          onChange={(e) => {
                            const v = e.target.value
                            field.onChange(v === '' ? undefined : Number(v))
                          }}
                          onBlur={field.onBlur}
                          name={field.name}
                          ref={field.ref}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>

              <div className='grid gap-3 md:grid-cols-2 md:gap-4'>
                <FormField
                  control={form.control}
                  name='entrypoint'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Entrypoint (space separated)')}</FormLabel>
                      <FormControl>
                        <Input placeholder='bash -lc' {...field} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='args'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Args (space separated)')}</FormLabel>
                      <FormControl>
                        <Input placeholder='--foo bar' {...field} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>

              <FormField
                control={form.control}
                name='command'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Command')}</FormLabel>
                    <FormControl>
                      <Input placeholder='Optional' {...field} />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <Collapsible className='rounded-md border p-3'>
                <CollapsibleTrigger className='cursor-pointer text-sm'>
                  {t('Registry (optional)')}
                </CollapsibleTrigger>
                <CollapsibleContent>
                  <div className='mt-3 grid gap-3 md:grid-cols-2 md:gap-4'>
                    <FormField
                      control={form.control}
                      name='registry_username'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Registry username')}</FormLabel>
                          <FormControl>
                            <Input autoComplete='off' {...field} />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                    <FormField
                      control={form.control}
                      name='registry_secret'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Registry secret')}</FormLabel>
                          <FormControl>
                            <Input
                              type='password'
                              autoComplete='off'
                              {...field}
                            />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  </div>
                </CollapsibleContent>
              </Collapsible>

              <Collapsible className='rounded-md border p-3'>
                <CollapsibleTrigger className='cursor-pointer text-sm'>
                  {t('Environment variables')}
                </CollapsibleTrigger>
                <CollapsibleContent>
                  <div className='mt-3 grid gap-3 md:grid-cols-2 md:gap-4'>
                    <FormField
                      control={form.control}
                      name='env_json'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Env (JSON object)')}</FormLabel>
                          <FormControl>
                            <JsonCodeEditor
                              value={field.value || ''}
                              onChange={field.onChange}
                              name={field.name}
                              onBlur={field.onBlur}
                              textareaRef={field.ref}
                              placeholder='{"KEY":"VALUE"}'
                              heightClassName='h-40 min-h-40 max-h-40'
                            />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                    <FormField
                      control={form.control}
                      name='secret_env_json'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Secret env (JSON object)')}</FormLabel>
                          <FormControl>
                            <JsonCodeEditor
                              value={field.value || ''}
                              onChange={field.onChange}
                              name={field.name}
                              onBlur={field.onBlur}
                              textareaRef={field.ref}
                              placeholder='{"SECRET":"VALUE"}'
                              heightClassName='h-40 min-h-40 max-h-40'
                            />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  </div>
                </CollapsibleContent>
              </Collapsible>
            </form>
          </Form>
        </div>
      )}
    </Dialog>
  )
}
