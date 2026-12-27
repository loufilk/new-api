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
import { ArrowRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { LearnMore } from '@/components/learn-more'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { PopoverDescription, PopoverTitle } from '@/components/ui/popover'

import { FIELD_DESCRIPTIONS } from '../../../constants'
import { formatModelNames } from '../../../lib/channel-editor'
import { ModelMappingEditor } from '../../model-mapping-editor'
import { useChannelEditorContext } from '../channel-editor-context'
import { ChannelWarningAlert } from './channel-warning-alert'

const EXAMPLE_MAPPING = [{ source: 'client-model', target: 'upstream-model' }]
const VISIBLE_MAPPINGS = 3

/** Which upstream model answers for each name customers call. */
export function ChannelModelMapping() {
  const { t } = useTranslation()
  const { redirects } = useChannelEditorContext()

  return (
    <div role='group' aria-label={t('Model Mapping')}>
      {redirects.panelPlacement ? (
        <Alert>
          <AlertDescription className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
            <span>
              {t('Model mappings are being edited in the floating panel.')}
            </span>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={redirects.closePanel}
            >
              {t('Close the panel to edit here')}
            </Button>
          </AlertDescription>
        </Alert>
      ) : (
        <ModelMappingField />
      )}
    </div>
  )
}

function ModelMappingField() {
  const { t } = useTranslation()
  const {
    form,
    view,
    models,
    discovery,
    redirects,
    openBatchMapping,
    isSubmitting,
  } = useChannelEditorContext()
  const { mapping } = models
  const canAddInBatch = models.names.length > 0 || discovery.models.length > 0

  return (
    <FormField
      control={form.control}
      name='model_mapping'
      render={({ field }) => (
        <FormItem className='gap-3'>
          <div className='space-y-1'>
            <div className='flex items-center gap-2'>
              <FormLabel>{t('Model Mapping')}</FormLabel>
              <RequestFlowHelp />
            </div>
            <FormDescription>
              {t(FIELD_DESCRIPTIONS.MODEL_MAPPING)}
            </FormDescription>
          </div>
          <FormControl>
            <ModelMappingEditor
              value={field.value || ''}
              onChange={field.onChange}
              disabled={isSubmitting}
              sourceModelOptions={models.names}
              targetModelOptions={models.options.map((option) => option.value)}
              onBatchAdd={canAddInBatch ? openBatchMapping : undefined}
              draftRequest={redirects.draftRequest}
              onDraftRequestHandled={redirects.clearDraftRequest}
            />
          </FormControl>
          {mapping.invalidJson && (
            <Alert variant='destructive'>
              <AlertDescription>
                {t('Model Mapping must be a JSON object like')}{' '}
                <code className='font-mono'>{'{"gpt-4":"Azure-GPT4"}'}</code>
                {t('. Please fix the JSON before saving.')}
              </AlertDescription>
            </Alert>
          )}
          {mapping.missingSourceModels.length > 0 && (
            <ChannelWarningAlert
              actions={
                <>
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    onClick={() =>
                      models.replace([
                        ...models.names,
                        ...mapping.missingSourceModels,
                      ])
                    }
                  >
                    {t('Add missing models')}
                  </Button>
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    onClick={() => view.showBlock('models')}
                  >
                    {t('View models')}
                  </Button>
                </>
              }
            >
              {t('Add')} {formatModelNames(mapping.missingSourceModels)}{' '}
              {t(
                'to the Models list so users can use them before the mapping sends traffic upstream.'
              )}
            </ChannelWarningAlert>
          )}
          <FormMessage />
        </FormItem>
      )}
    />
  )
}

function RequestFlowHelp() {
  const { t } = useTranslation()
  const { models } = useChannelEditorContext()
  const { entries } = models.mapping
  const examples =
    entries.length > 0 ? entries.slice(0, VISIBLE_MAPPINGS) : EXAMPLE_MAPPING
  const hiddenCount = entries.length - VISIBLE_MAPPINGS

  return (
    <LearnMore
      triggerProps={{
        type: 'button',
        'aria-label': t('How model mapping works'),
        className: 'size-4 rounded-full',
      }}
      contentProps={{
        collisionPadding: 16,
        className: 'w-96 max-w-[calc(100vw-2rem)] gap-3 p-4 text-sm leading-6',
      }}
    >
      <PopoverTitle className='text-foreground'>
        {t('Request flow')}
      </PopoverTitle>
      <div className='space-y-2 font-mono'>
        {examples.map((pair) => (
          <div
            key={`${pair.source}-${pair.target}`}
            className='grid grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] items-start gap-3'
          >
            <span className='min-w-0 wrap-anywhere'>{pair.source}</span>
            <ArrowRight className='mt-1 size-4 shrink-0' aria-hidden='true' />
            <span className='min-w-0 wrap-anywhere'>{pair.target}</span>
          </div>
        ))}
        {hiddenCount > 0 && (
          <div>
            +{hiddenCount} {t('more mapping')}
            {hiddenCount > 1 ? 's' : ''}
          </div>
        )}
      </div>
      <PopoverDescription className='leading-6'>
        {t(
          'Users call the model on the left. The platform forwards the request to the upstream model on the right.'
        )}
      </PopoverDescription>
    </LearnMore>
  )
}
