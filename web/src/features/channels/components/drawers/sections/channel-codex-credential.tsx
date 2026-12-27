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
import { useQueryClient } from '@tanstack/react-query'
import { Loader2, RefreshCw } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import { refreshCodexCredential } from '../../../api'
import { channelsQueryKeys } from '../../../lib'
import { useChannelEditorContext } from '../channel-editor-context'
import { ChannelWarningAlert } from './channel-warning-alert'

export function ChannelCodexCredential() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { channelId, sensitiveLocked } = useChannelEditorContext()
  const [isRefreshing, setIsRefreshing] = useState(false)

  const refresh = async (id: number) => {
    setIsRefreshing(true)
    try {
      const response = await refreshCodexCredential(id)
      if (!response.success) {
        throw createServerError(response, t('Failed to refresh credential'))
      }
      toast.success(t('Credential refreshed'))
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.detail(id),
      })
    } catch (error) {
      handleServerError(error, t('Refresh failed'))
    }
    setIsRefreshing(false)
  }

  return (
    <div className='border-border/60 flex flex-col gap-3 border-y py-4'>
      <div className='flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between'>
        <p className='text-muted-foreground text-xs'>
          {t('Codex channels use an OAuth JSON credential as the key.')}
        </p>
        {channelId !== null && (
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => refresh(channelId)}
            disabled={sensitiveLocked || isRefreshing}
          >
            {isRefreshing ? (
              <Loader2 className='animate-spin' aria-hidden='true' />
            ) : (
              <RefreshCw aria-hidden='true' />
            )}
            {isRefreshing ? t('Refreshing...') : t('Refresh credential')}
          </Button>
        )}
      </div>
      <ChannelWarningAlert>
        {t(
          "Disclaimer: Personal use only. Do not distribute or share any credentials. This channel has prerequisites and requires prior setup; use it only if you understand the flow and risks, and comply with OpenAI's terms and policies. Credentials and configuration are for Codex CLI integration only, and are not intended for any other client, platform, or channel."
        )}
      </ChannelWarningAlert>
    </div>
  )
}
