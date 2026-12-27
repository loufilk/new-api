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
import { Copy, Eye, Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'

import { useChannelEditorContext } from '../channel-editor-context'

/** The stored key, shown only after the admin proves who they are. */
export function ChannelSavedKey() {
  const { t } = useTranslation()
  const { copyToClipboard } = useCopyToClipboard()
  const { keyDisclosure } = useChannelEditorContext()
  const { channelKey, handleRevealKey } = keyDisclosure
  const isBusy =
    keyDisclosure.isChannelKeyLoading || keyDisclosure.verification.isActive

  return (
    <div className='border-border/60 mt-2 flex flex-col gap-3 border-t pt-4'>
      <div className='flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between'>
        <div>
          <p className='text-sm font-medium'>{t('Current key')}</p>
          <p className='text-muted-foreground text-xs'>
            {t('Verification required to reveal the saved key.')}
          </p>
        </div>
        <div className='flex items-center gap-2'>
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={handleRevealKey}
            disabled={isBusy}
          >
            {isBusy ? (
              <Loader2 className='animate-spin' aria-hidden='true' />
            ) : (
              <Eye aria-hidden='true' />
            )}
            {t('Reveal key')}
          </Button>
          <Button
            type='button'
            variant='ghost'
            size='sm'
            onClick={async () => {
              if (channelKey) await copyToClipboard(channelKey)
            }}
            disabled={!channelKey}
          >
            <Copy aria-hidden='true' />
            {t('Copy')}
          </Button>
        </div>
      </div>
      <Input
        readOnly
        value={channelKey ?? ''}
        placeholder={t('Hidden — verify to reveal')}
        className='font-mono'
      />
    </div>
  )
}
