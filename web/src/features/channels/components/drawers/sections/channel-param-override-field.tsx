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
import { ChevronDown, Code, Wand2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { JsonCodeEditor } from '@/components/json-code-editor'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'

import {
  hasOtherOverrides,
  parseOverride,
} from '../../../lib/param-override-common'
import { ParamOverrideCommon } from '../../param-override-common'
import { useChannelEditorContext } from '../channel-editor-context'

const SAMPLE_RULES = JSON.stringify(
  {
    operations: [
      {
        path: 'temperature',
        mode: 'set',
        value: 0.7,
        conditions: [{ path: 'model', mode: 'prefix', value: 'gpt' }],
        logic: 'AND',
      },
    ],
  },
  null,
  2
)

export function ChannelParamOverrideField() {
  const { t } = useTranslation()
  const { form, sensitiveLocked, isSubmitting, setParamOverrideEditorOpen } =
    useChannelEditorContext()
  const disabled = sensitiveLocked || isSubmitting

  return (
    <FormField
      control={form.control}
      name='param_override'
      render={({ field }) => (
        <FormItem className='gap-3 border-t pt-4'>
          <div className='space-y-1'>
            <FormLabel>{t('Parameter Override')}</FormLabel>
            <FormDescription>
              {t(
                'Override request parameters. Cannot override stream parameter.'
              )}
            </FormDescription>
          </div>
          <div className='flex flex-wrap gap-2'>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => setParamOverrideEditorOpen(true)}
            >
              <Wand2 aria-hidden='true' />
              {t('Visual edit')}
            </Button>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => field.onChange(SAMPLE_RULES)}
            >
              <Code aria-hidden='true' />
              {t('New Format Template')}
            </Button>
            <Button
              type='button'
              variant='ghost'
              size='sm'
              onClick={() => field.onChange('')}
            >
              {t('Clear')}
            </Button>
          </div>
          <ParamOverrideCommon
            value={field.value || ''}
            onChange={field.onChange}
            disabled={disabled}
          />
          <Collapsible
            defaultOpen={hasOtherOverrides(parseOverride(field.value || ''))}
          >
            <CollapsibleTrigger
              render={
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  className='group text-muted-foreground -ms-2'
                />
              }
            >
              <ChevronDown className='transition-transform group-data-panel-open:rotate-180' />
              {t('Edit as JSON')}
            </CollapsibleTrigger>
            <CollapsibleContent keepMounted className='pt-2'>
              <FormControl>
                <JsonCodeEditor
                  value={field.value || ''}
                  onChange={field.onChange}
                  name={field.name}
                  onBlur={field.onBlur}
                  textareaRef={field.ref}
                  disabled={disabled}
                  placeholder={t(
                    'Override request parameters. Cannot override stream parameter.'
                  )}
                />
              </FormControl>
            </CollapsibleContent>
          </Collapsible>
          <p className='text-muted-foreground text-sm'>
            {t('Rules for all channels are set on the Request processing page')}
          </p>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
