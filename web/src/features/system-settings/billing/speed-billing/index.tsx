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
import { RefreshCw } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { formatTimestamp } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { getSpeedBillingStatus } from './api'
import { SpeedBillingConfiguration } from './configuration'
import { SpeedBillingDeadLetters } from './dead-letters'
import { SpeedBillingMetrics } from './metrics'

export function SpeedBillingPanel() {
  const user = useAuthStore((state) => state.auth.user)
  if (user?.role !== ROLE.SUPER_ADMIN) return null
  return <SpeedBillingMonitor key={user.id} userId={user.id} />
}

function SpeedBillingMonitor(props: { userId: number }) {
  const { t } = useTranslation()
  const [autoRefresh, setAutoRefresh] = useState(false)
  const query = useQuery({
    queryKey: ['speed-billing-status', props.userId],
    queryFn: ({ signal }) => getSpeedBillingStatus(signal),
    retry: false,
    staleTime: 0,
    refetchOnMount: 'always',
    refetchInterval: autoRefresh ? 5000 : false,
    refetchIntervalInBackground: false,
    meta: { errorToast: false, redirectOnInternalServerError: false },
  })
  if (query.isError) {
    return (
      <ErrorState
        title={t('Failed to load speed billing status')}
        onRetry={() => void query.refetch()}
      />
    )
  }
  if (!query.isFetchedAfterMount || !query.data) {
    return <LoadingState message={t('Loading speed billing status...')} />
  }
  const data = query.data
  return (
    <div className='min-w-0 space-y-5 pb-4'>
      <div className='bg-card flex flex-wrap items-start justify-between gap-4 rounded-xl border p-4'>
        <div className='min-w-0 space-y-2'>
          <div className='flex flex-wrap items-center gap-2'>
            <Badge variant={data.accounting.enabled ? 'secondary' : 'outline'}>
              {data.accounting.enabled
                ? t('Speed-first mode')
                : t('Strict mode')}
            </Badge>
            <Badge
              className='h-auto max-w-full whitespace-normal'
              variant='outline'
            >
              {data.accounting.consumer_running
                ? t('Consumer running on this node')
                : t('No consumer on this node')}
            </Badge>
          </div>
          <p className='text-sm font-medium break-all'>
            {t('Node: {{name}}', { name: data.node_name || t('Unnamed node') })}
          </p>
          <p className='text-muted-foreground text-xs'>
            {t('Updated at {{time}}', {
              time: formatTimestamp(data.sampled_at),
            })}
          </p>
        </div>
        <div className='flex flex-wrap items-center gap-3'>
          <div className='flex items-center gap-2'>
            <Switch
              id='speed-billing-auto-refresh'
              checked={autoRefresh}
              onCheckedChange={setAutoRefresh}
            />
            <Label htmlFor='speed-billing-auto-refresh' className='text-xs'>
              {t('Refresh every 5 seconds')}
            </Label>
          </div>
          <Button
            variant='outline'
            size='sm'
            disabled={query.isFetching}
            onClick={() => void query.refetch()}
          >
            <RefreshCw
              aria-hidden='true'
              className={query.isFetching ? 'animate-spin' : undefined}
            />
            {t('Refresh status')}
          </Button>
        </div>
      </div>
      <SpeedBillingMetrics status={data} />
      <SpeedBillingConfiguration status={data} />
      <SpeedBillingDeadLetters
        userId={props.userId}
        redisEnabled={data.storage.redis_enabled}
      />
    </div>
  )
}
