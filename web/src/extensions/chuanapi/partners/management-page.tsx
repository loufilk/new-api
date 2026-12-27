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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { RotateCw } from 'lucide-react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { SimpleRecordPager } from '@/features/agent-platform/components/simple-record-pager'
import { formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import {
  getAdminPartnerSettings,
  listPartnerApplications,
  PARTNER_PAGE_SIZE,
  partnerKey,
  privateRead,
  saveAdminPartnerSettings,
} from './api'
import { PartnerApplicationDetailDialog } from './application-detail-dialog'
import { ApplicationStatus } from './application-status'
import { partnerManagementAccess } from './permissions'
import type {
  PartnerApplication,
  PartnerApplicationStatus,
  PartnerApplicationSettings,
} from './types'

const statuses: Array<{ value: PartnerApplicationStatus | ''; label: string }> =
  [
    { value: 'submitted', label: 'Submitted' },
    { value: 'reviewing', label: 'Reviewing' },
    { value: 'approved', label: 'Approved' },
    { value: 'rejected', label: 'Rejected' },
    { value: 'cancelled', label: 'Cancelled' },
  ]

function PartnerSettings(props: { settings: PartnerApplicationSettings }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [enabled, setEnabled] = useState(props.settings.partner_enabled)
  const [instructions, setInstructions] = useState(
    props.settings.partner_instructions
  )
  const save = useMutation({
    gcTime: 0,
    mutationFn: () =>
      saveAdminPartnerSettings({
        revision: props.settings.revision,
        partner_enabled: enabled,
        partner_instructions: instructions,
      }),
    onSuccess: () => {
      void client.invalidateQueries({
        queryKey: [...partnerKey, 'admin', 'settings'],
      })
      toast.success(t('Partner settings saved.'))
    },
    onError: (error) => handleServerError(error),
    meta: { errorToast: false },
  })

  return (
    <Card className='min-w-0'>
      <CardHeader>
        <CardTitle>{t('Partner application settings')}</CardTitle>
      </CardHeader>
      <CardContent>
        <FieldGroup className='gap-4'>
          <Field
            orientation='horizontal'
            className='items-center justify-between'
          >
            <FieldLabel htmlFor='partner-intake-enabled'>
              {t('Accept partner applications')}
            </FieldLabel>
            <Switch
              id='partner-intake-enabled'
              checked={enabled}
              onCheckedChange={setEnabled}
              disabled={save.isPending}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor='partner-instructions'>
              {t('Application instructions')}
            </FieldLabel>
            <Textarea
              id='partner-instructions'
              value={instructions}
              onChange={(event) => setInstructions(event.target.value)}
              rows={4}
              maxLength={3000}
              disabled={save.isPending}
            />
          </Field>
          <div className='flex flex-wrap items-center justify-between gap-3'>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Changes apply to new submissions. Existing applications keep their status.'
              )}
            </p>
            <Button
              disabled={
                save.isPending ||
                (enabled === props.settings.partner_enabled &&
                  instructions === props.settings.partner_instructions)
              }
              onClick={() => save.mutate()}
            >
              {save.isPending ? t('Saving...') : t('Save Settings')}
            </Button>
          </div>
        </FieldGroup>
      </CardContent>
    </Card>
  )
}

function PartnerSettingsPanel(props: { reviewer: number; canEdit: boolean }) {
  const { t } = useTranslation()
  const settings = useQuery({
    ...privateRead,
    queryKey: [...partnerKey, 'admin', 'settings', props.reviewer],
    queryFn: ({ signal }) => getAdminPartnerSettings(signal),
  })

  if (settings.isPending) return <LoadingState className='min-h-24' />
  if (settings.isError) {
    return (
      <ErrorState
        className='min-h-28'
        title={t('Unable to load partner application settings')}
        onRetry={() => void settings.refetch()}
      />
    )
  }
  if (props.canEdit) {
    return (
      <PartnerSettings key={settings.data.revision} settings={settings.data} />
    )
  }
  return (
    <Card className='min-w-0'>
      <CardHeader>
        <CardTitle>{t('Partner application settings')}</CardTitle>
      </CardHeader>
      <CardContent>
        <dl className='flex flex-col gap-4 text-sm'>
          <div>
            <dt className='text-muted-foreground'>
              {t('Accept partner applications')}
            </dt>
            <dd>
              <Badge variant='outline'>
                {t(settings.data.partner_enabled ? 'Enabled' : 'Disabled')}
              </Badge>
            </dd>
          </div>
          <div>
            <dt className='text-muted-foreground'>
              {t('Application instructions')}
            </dt>
            <dd className='break-words whitespace-pre-wrap'>
              {settings.data.partner_instructions || t('Not provided')}
            </dd>
          </div>
        </dl>
      </CardContent>
    </Card>
  )
}

function ReviewQueue(props: { reviewer: number; canReview: boolean }) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [status, setStatus] = useState<PartnerApplicationStatus | ''>(
    'submitted'
  )
  const [selected, setSelected] = useState<number | null>(null)
  const detailTrigger = useRef<HTMLButtonElement>(null)
  const statusFilter = useRef<HTMLSelectElement>(null)
  const query = useQuery({
    ...privateRead,
    queryKey: [...partnerKey, 'admin', props.reviewer, 'list', status, page],
    queryFn: ({ signal }) =>
      listPartnerApplications({ admin: true, page, status, signal }),
  })

  return (
    <section className='flex flex-col gap-4'>
      <div className='flex flex-wrap items-center gap-3'>
        <Field orientation='horizontal' className='w-auto items-center gap-2'>
          <FieldLabel htmlFor='partner-status-filter'>
            {t('Application status')}
          </FieldLabel>
          <NativeSelect
            id='partner-status-filter'
            ref={statusFilter}
            className='min-w-40'
            value={status}
            onChange={(event) => {
              setPage(1)
              setStatus(event.target.value as PartnerApplicationStatus | '')
            }}
          >
            <NativeSelectOption value=''>
              {t('All statuses')}
            </NativeSelectOption>
            {statuses.map((item) => (
              <NativeSelectOption key={item.value} value={item.value}>
                {t(item.label)}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </Field>
        <Button
          className='ms-auto'
          size='sm'
          variant='outline'
          disabled={query.isFetching}
          onClick={() => void query.refetch()}
        >
          <RotateCw
            aria-hidden='true'
            data-icon='inline-start'
            className={query.isFetching ? 'animate-spin' : undefined}
          />
          {t('Refresh')}
        </Button>
      </div>
      {query.isPending && <LoadingState />}
      {query.isError && (
        <ErrorState
          title={t('Unable to load partner applications')}
          onRetry={() => void query.refetch()}
        />
      )}
      {query.data && !query.isError && (
        <>
          {query.data.items.length ? (
            <StaticDataTable
              data={query.data.items}
              getRowKey={(row) => row.id}
              tableClassName='w-full'
              columns={[
                {
                  id: 'application',
                  header: t('Application No.'),
                  className: 'w-20 whitespace-normal',
                  cell: (row: PartnerApplication) => (
                    <Button
                      variant='link'
                      size='sm'
                      aria-label={`${t('View application')} #${row.id}`}
                      onClick={(event) => {
                        detailTrigger.current = event.currentTarget
                        setSelected(row.id)
                      }}
                    >
                      #{row.id}
                    </Button>
                  ),
                },
                {
                  id: 'user',
                  header: t('User ID'),
                  className: 'hidden md:table-cell',
                  cellClassName: 'hidden md:table-cell',
                  cell: (row: PartnerApplication) => row.user_id,
                },
                {
                  id: 'site',
                  header: t('Site name'),
                  className: 'whitespace-normal',
                  cellClassName: 'min-w-0 whitespace-normal',
                  cell: (row: PartnerApplication) => (
                    <span className='break-all whitespace-normal'>
                      {row.site_name}
                    </span>
                  ),
                },
                {
                  id: 'status',
                  header: t('Application status'),
                  className: 'whitespace-normal',
                  cellClassName: 'whitespace-normal',
                  cell: (row: PartnerApplication) => (
                    <ApplicationStatus status={row.status} />
                  ),
                },
                {
                  id: 'created',
                  header: t('Submitted'),
                  className: 'hidden md:table-cell',
                  cellClassName: 'hidden md:table-cell',
                  cell: (row: PartnerApplication) =>
                    formatTimestamp(row.created_at),
                },
              ]}
            />
          ) : (
            <EmptyState
              className='min-h-40'
              title={t('No partner applications found')}
            />
          )}
          {query.data.total > PARTNER_PAGE_SIZE && (
            <SimpleRecordPager
              page={page}
              total={query.data.total}
              pageSize={PARTNER_PAGE_SIZE}
              onChange={setPage}
            />
          )}
        </>
      )}
      <PartnerApplicationDetailDialog
        key={selected ?? 'closed'}
        id={selected}
        reviewer={props.reviewer}
        canReview={props.canReview}
        onClose={() => {
          const previous = detailTrigger.current
          setSelected(null)
          requestAnimationFrame(() => {
            // Review can remove the row from the active filter.
            const target = previous?.isConnected
              ? previous
              : statusFilter.current
            target?.focus()
          })
        }}
      />
    </section>
  )
}

export default function PartnerApplicationManagementPage() {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const access = partnerManagementAccess(user)

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Partner applications')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Content>
        {user && access.open ? (
          <div className='flex flex-col gap-6'>
            {access.readApplications && (
              <Card className='min-w-0'>
                <CardHeader>
                  <CardTitle>{t('Application review')}</CardTitle>
                </CardHeader>
                <CardContent>
                  <ReviewQueue
                    key={user.id}
                    reviewer={user.id}
                    canReview={access.reviewApplications}
                  />
                </CardContent>
              </Card>
            )}
            {access.readSettings && (
              <PartnerSettingsPanel
                key={user.id}
                reviewer={user.id}
                canEdit={access.editSettings}
              />
            )}
          </div>
        ) : (
          <EmptyState title={t('Access Forbidden')} bordered />
        )}
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
