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
import { Copy, Eraser, FileText, Sparkles } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { useChannelEditorContext } from '../channel-editor-context'

/** Ways to fill, copy or empty the model list at once. */
export function ChannelModelActions() {
  const { t } = useTranslation()
  const { values, models, discovery, queries } = useChannelEditorContext()
  const isEmpty = models.names.length === 0

  return (
    <div className='space-y-3'>
      <div className='flex flex-wrap gap-2'>
        {discovery.fetchable && (
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={discovery.fetch}
            disabled={!discovery.allowed || discovery.status === 'loading'}
          >
            <Sparkles aria-hidden='true' />
            {t('Fetch from Upstream')}
          </Button>
        )}
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={models.fillRelated}
          disabled={models.related.length === 0}
        >
          <FileText aria-hidden='true' />
          {t('Fill Related Models')}
        </Button>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={models.copy}
          disabled={isEmpty}
        >
          <Copy aria-hidden='true' />
          {t('Copy All')}
        </Button>
        <Button
          type='button'
          variant='ghost'
          size='sm'
          onClick={models.clear}
          disabled={isEmpty}
        >
          <Eraser aria-hidden='true' />
          {t('Clear All')}
        </Button>
      </div>
      {discovery.fetchable && !discovery.allowed && (
        <p className='text-muted-foreground text-xs'>
          {t('No permission to perform this action')}
        </p>
      )}
      {values.type === 45 && !discovery.fetchable && (
        <p className='text-muted-foreground text-xs'>
          {t('This channel type does not support fetching models')}
        </p>
      )}
      {queries.prefillGroups.length > 0 && (
        <div className='flex flex-wrap items-center gap-2'>
          <span className='text-muted-foreground text-xs'>
            {t('Preset groups')}:
          </span>
          {queries.prefillGroups.map((group) => (
            <Button
              key={group.id}
              type='button'
              variant='secondary'
              size='sm'
              onClick={() => models.addPreset(group)}
            >
              {group.name}
            </Button>
          ))}
        </div>
      )}
    </div>
  )
}
