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
import { Route, Settings } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'

import { FIELD_DESCRIPTIONS } from '../../../constants'
import { formatModelNames } from '../../../lib/channel-editor'
import { supportsChannelPluginExtensions } from '../../../lib/channel-plugin-extensions'
import { ChannelPluginExtensions } from '../../channel-plugin-extensions'
import { useChannelEditorContext } from '../channel-editor-context'
import { ChannelWarningAlert } from './channel-warning-alert'

/** The published models, with their plugin sources and redirect notes. */
export function ChannelModelsField() {
  const { t } = useTranslation()
  const { form, values, view, models, plugin, canBindTaskPlugin } =
    useChannelEditorContext()
  const mappingCount = models.mapping.entries.length
  const exposedTargets = models.mapping.exposedTargetModels

  return (
    <FormField
      control={form.control}
      name='models'
      render={() => (
        <FormItem role='group' aria-label={t('Models')} className='gap-3'>
          <div className='flex items-start justify-between gap-3'>
            <div className='min-w-0 space-y-1'>
              <FormLabel required>{t('Models')}</FormLabel>
              <FormDescription>{t(FIELD_DESCRIPTIONS.MODELS)}</FormDescription>
            </div>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => view.setModelConfiguration({})}
              disabled={
                models.names.length === 0 &&
                !plugin.extensions.some((item) => item.models.length > 0)
              }
            >
              <Settings aria-hidden='true' />
              {t('Configure Models')}
            </Button>
          </div>
          <FormControl>
            <MultiSelect
              options={models.options}
              selected={models.names}
              onChange={models.select}
              placeholder={t('Select models or add custom ones')}
              allowCreate
              createLabel='Add custom model "{{value}}"'
              maxVisibleChips={8}
              copyChipOnClick
            />
          </FormControl>
          {mappingCount > 0 && (
            <div className='text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-1 text-xs'>
              <Route className='size-3.5 shrink-0' aria-hidden='true' />
              <span>
                {t('{{count}} model(s) redirected', { count: mappingCount })}
              </span>
              <Button
                type='button'
                variant='link'
                size='sm'
                className='h-auto p-0 text-xs'
                onClick={() => view.showBlock('mapping')}
              >
                {t('Edit mapping')}
              </Button>
            </div>
          )}
          {canBindTaskPlugin &&
            supportsChannelPluginExtensions(values.type) &&
            !view.choosingProvider && <PluginExtensions />}
          {exposedTargets.length > 0 && (
            <ChannelWarningAlert
              actions={
                <>
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    onClick={() =>
                      models.replace(
                        models.names.filter(
                          (model) => !exposedTargets.includes(model)
                        )
                      )
                    }
                  >
                    {t('Remove mapped targets')}
                  </Button>
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    onClick={() => view.showBlock('mapping')}
                  >
                    {t('View mapping')}
                  </Button>
                </>
              }
            >
              {t('The mapped upstream model(s)')}{' '}
              {formatModelNames(exposedTargets)}{' '}
              {t(
                'are also listed here. Remove them from Models to keep the `/v1/models` response user-friendly and hide vendor-specific names.'
              )}
            </ChannelWarningAlert>
          )}
          <FormMessage />
        </FormItem>
      )}
    />
  )
}

function PluginExtensions() {
  const { t } = useTranslation()
  const { view, models, plugin, queries } = useChannelEditorContext()
  const { pluginOptionsQuery } = queries

  return (
    <>
      {pluginOptionsQuery.isLoading && (
        <LoadingState inline message={t('Loading plugins...')} />
      )}
      {pluginOptionsQuery.isError && (
        <ErrorState
          className='min-h-0 p-3'
          title={t('Failed to load plugins')}
          onRetry={() => {
            void pluginOptionsQuery.refetch()
          }}
        />
      )}
      <ChannelPluginExtensions
        plugins={plugin.extensions}
        selected={models.names}
        onConfigure={(pluginKey) => view.setModelConfiguration({ pluginKey })}
      />
    </>
  )
}
