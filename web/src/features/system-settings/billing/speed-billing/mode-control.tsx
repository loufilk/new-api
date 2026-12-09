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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Controller, useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  Field,
  FieldContent,
  FieldGroup,
  FieldTitle,
} from '@/components/ui/field'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { handleServerError } from '@/lib/handle-server-error'

import {
  billingModeChangeSchema,
  getBillingModeStatus,
  updateBillingMode,
  type BillingModeChange,
  type BillingModeStatus,
} from './mode-api'
import { BillingModeProgress } from './mode-status'

export function BillingModeControl(props: { userId: number }) {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey: ['billing-mode', props.userId],
    queryFn: ({ signal }) => getBillingModeStatus(signal),
    retry: false,
    staleTime: 0,
    refetchOnMount: 'always',
    refetchInterval: (query) => (query.state.data?.enabled ? 5000 : false),
    refetchIntervalInBackground: false,
    meta: { errorToast: false, redirectOnInternalServerError: false },
  })
  if (query.isError) {
    return (
      <ErrorState
        title={t('Failed to load billing mode')}
        onRetry={() => void query.refetch()}
      />
    )
  }
  if (!query.isFetchedAfterMount || !query.data) {
    return <LoadingState message={t('Loading billing mode...')} />
  }
  if (!query.data.enabled && query.data.target_mode === 'speed_first') {
    return (
      <Card aria-live='polite'>
        <CardHeader>
          <CardTitle>{t('Global speed-first mode')}</CardTitle>
          <CardDescription>
            {t(
              'All accounts use speed-first billing for new requests, including the first request from a new account.'
            )}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <Button
            type='button'
            variant='outline'
            disabled={query.isFetching}
            onClick={() => void query.refetch()}
          >
            {t('Refresh mode status')}
          </Button>
        </CardContent>
      </Card>
    )
  }
  return (
    <BillingModeForm
      key={`${query.data.revision}:${query.data.target_mode}`}
      userId={props.userId}
      status={query.data}
      refresh={() => void query.refetch()}
      refreshing={query.isFetching}
    />
  )
}

function BillingModeForm(props: {
  userId: number
  status: BillingModeStatus
  refresh: () => void
  refreshing: boolean
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [pending, setPending] = useState<BillingModeChange | null>(null)
  const form = useForm<BillingModeChange>({
    resolver: zodResolver(billingModeChangeSchema),
    defaultValues: {
      target_mode: props.status.target_mode,
      expected_revision: props.status.revision,
    },
  })
  const selected = useWatch({ control: form.control, name: 'target_mode' })
  const mutation = useMutation({
    mutationFn: updateBillingMode,
    retry: false,
    onSuccess: async () => {
      setPending(null)
      toast.success(t('Billing mode change requested.'))
      await Promise.all([
        client.invalidateQueries({ queryKey: ['billing-mode', props.userId] }),
        client.invalidateQueries({
          queryKey: ['speed-billing-status', props.userId],
        }),
      ])
    },
    onError: async (error) => {
      handleServerError(error)
      setPending(null)
      await client.invalidateQueries({
        queryKey: ['billing-mode', props.userId],
      })
    },
  })
  const disabled = !props.status.can_switch || mutation.isPending
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Billing mode')}</CardTitle>
        <CardDescription>
          {t(
            props.status.retain_strict_responsibilities
              ? 'New requests can move to speed-first while prior strict requests and bills remain tracked separately. Switching back waits for outstanding work to finish.'
              : 'New requests move to the selected mode when their account is ready. Requests already running keep their original billing mode.'
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className='min-w-0 space-y-5'>
        <form onSubmit={form.handleSubmit((values) => setPending(values))}>
          <FieldGroup>
            <Field orientation='responsive' data-disabled={disabled}>
              <FieldContent>
                <FieldTitle id='billing-mode-target-label'>
                  {t('Target billing mode')}
                </FieldTitle>
              </FieldContent>
              <Controller
                control={form.control}
                name='target_mode'
                render={({ field }) => (
                  <ToggleGroup
                    value={[field.value]}
                    onValueChange={(values) => {
                      const value = values[0]
                      if (value === 'strict' || value === 'speed_first') {
                        field.onChange(value)
                      }
                    }}
                    disabled={disabled}
                    aria-labelledby='billing-mode-target-label'
                    variant='outline'
                  >
                    <ToggleGroupItem value='strict'>
                      {t('Strict mode')}
                    </ToggleGroupItem>
                    <ToggleGroupItem value='speed_first'>
                      {t('Speed-first mode')}
                    </ToggleGroupItem>
                  </ToggleGroup>
                )}
              />
            </Field>
            <div className='flex flex-wrap gap-2'>
              <Button
                type='submit'
                disabled={disabled || selected === props.status.target_mode}
              >
                {t('Change billing mode')}
              </Button>
              <Button
                type='button'
                variant='outline'
                disabled={props.refreshing}
                onClick={props.refresh}
              >
                {t('Refresh mode status')}
              </Button>
            </div>
          </FieldGroup>
        </form>
        <BillingModeProgress status={props.status} />
        <ConfirmDialog
          open={pending !== null}
          onOpenChange={(open) => {
            if (!open && !mutation.isPending) setPending(null)
          }}
          title={t('Confirm billing mode change')}
          desc={
            props.status.retain_strict_responsibilities &&
            pending?.target_mode === 'speed_first'
              ? t(
                  'Move new requests to speed-first? Prior strict requests and bills will remain tracked until they are settled or reviewed.'
                )
              : t(
                  'Switch eligible accounts to {{mode}}? Running requests keep their current mode while accounts finish their outstanding billing.',
                  {
                    mode:
                      pending?.target_mode === 'speed_first'
                        ? t('Speed-first mode')
                        : t('Strict mode'),
                  }
                )
          }
          confirmText={t('Request mode change')}
          isLoading={mutation.isPending}
          disabled={!props.status.can_switch}
          handleConfirm={() => {
            if (pending && props.status.can_switch) mutation.mutate(pending)
          }}
        />
      </CardContent>
    </Card>
  )
}
