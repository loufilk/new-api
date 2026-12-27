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
import { ArrowRightLeft, PanelLeftOpen } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { UpstreamModelSelection } from '../../upstream-model-selection'
import { useChannelEditorContext } from '../channel-editor-context'

/** The outcome of reading the upstream's model list. */
export function ChannelModelDiscovery() {
  const { t } = useTranslation()
  const { discovery, isEditing, isBatchMode } = useChannelEditorContext()

  return (
    <div aria-live='polite' className='space-y-3 empty:hidden'>
      {discovery.status === 'loading' && (
        <LoadingState
          className='min-h-0 py-4'
          message={t('Fetching models...')}
        />
      )}
      {discovery.status === 'error' && (
        <ErrorState
          className='min-h-0 p-3'
          title={t('Failed to fetch models')}
          description={getServerErrorMessage(
            discovery.error,
            t('Failed to fetch models')
          )}
          onRetry={() => {
            void discovery.fetch()
          }}
        />
      )}
      {discovery.status === 'stale' && (
        <Alert>
          <AlertDescription>
            {t(
              'Connection settings changed. Fetch models again to refresh the list.'
            )}
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={discovery.fetch}
            >
              {t('Fetch Models')}
            </Button>
          </AlertDescription>
        </Alert>
      )}
      {discovery.status === 'success' && discovery.models.length === 0 && (
        <EmptyState
          className='min-h-0 p-3'
          title={t('No models returned by the upstream')}
          description={t('You can add models manually or try fetching again.')}
          action={
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={discovery.fetch}
            >
              {t('Retry')}
            </Button>
          }
        />
      )}
      {discovery.models.length > 0 && <FetchedModels />}
      {isEditing && !discovery.usesDraft && (
        <p className='text-muted-foreground text-xs'>
          {t('Model discovery uses the saved channel connection settings.')}
        </p>
      )}
      {!isEditing && isBatchMode && (
        <p className='text-muted-foreground text-xs'>
          {t('Model discovery uses the first key; other keys are not tested.')}
        </p>
      )}
    </div>
  )
}

function FetchedModels() {
  const { t } = useTranslation()
  const { discovery, models, redirects, isEditing, savedModels } =
    useChannelEditorContext()

  return (
    <div className='space-y-3'>
      <UpstreamModelSelection
        models={discovery.models}
        selected={models.names}
        existingModels={isEditing ? savedModels : models.names}
        onChange={models.select}
        showChanges={isEditing}
        redirectModels={models.redirectTargets}
        redirectSourceModels={models.redirectSources}
        onRedirectModel={redirects.redirectFetchedModel}
        aliases={models.upstreamAliases}
      />
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <p className='text-muted-foreground text-xs'>
          {t('Redirect fetched upstream names to the names your users call.')}
        </p>
        <div className='flex flex-wrap gap-2'>
          {redirects.viewportWide && (
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={
                redirects.panelOpen ? redirects.closePanel : redirects.openPanel
              }
            >
              <PanelLeftOpen aria-hidden='true' />
              {redirects.panelOpen
                ? t('Hide redirect panel')
                : t('Redirect panel')}
            </Button>
          )}
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => redirects.setBatchSource('upstream')}
          >
            <ArrowRightLeft aria-hidden='true' />
            {t('Batch redirect')}
          </Button>
        </div>
      </div>
    </div>
  )
}
