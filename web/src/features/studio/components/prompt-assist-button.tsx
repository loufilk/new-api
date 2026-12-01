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
import { Sparkles } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'

import { requestPromptAssist } from '../api'
import { useStudioCatalog } from '../hooks/use-studio-catalog'

type PromptAssistButtonProps = {
  kind: 'image' | 'video'
  prompt: string
  onResult: (prompt: string) => void
}

/**
 * "帮写提示词". Hidden when the account has no chat model, because the
 * rewrite is a normal chat request billed to the account.
 */
export function PromptAssistButton(props: PromptAssistButtonProps) {
  const { t } = useTranslation()
  const catalog = useStudioCatalog()
  const [loading, setLoading] = useState(false)
  const assistant = catalog.assistant
  if (!assistant) return null

  const run = async () => {
    setLoading(true)
    try {
      const result = await requestPromptAssist({
        group: assistant.group,
        model: assistant.model,
        kind: props.kind,
        prompt: props.prompt,
      })
      props.onResult(result)
    } catch {
      toast.error(t('Could not write the prompt. Try again.'))
    } finally {
      setLoading(false)
    }
  }

  return (
    <Button
      type='button'
      variant='ghost'
      size='sm'
      disabled={loading || !props.prompt.trim()}
      title={t('Uses {{model}} and is billed as a normal chat request', {
        model: assistant.model,
      })}
      onClick={() => void run()}
    >
      <Sparkles aria-hidden='true' />
      {loading ? t('Writing...') : t('Help me write')}
    </Button>
  )
}
