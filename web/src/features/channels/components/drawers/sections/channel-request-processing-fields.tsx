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
import { useTranslation } from 'react-i18next'

import { CHANNEL_TYPE_OLLAMA } from '../../../constants'
import { ResponsesWebSocketSetting } from '../../responses-websocket-setting'
import { useChannelEditorContext } from '../channel-editor-context'
import { ChannelSwitchField, ChannelTextField } from './channel-form-fields'

export function ChannelRequestProcessingFields() {
  const { t } = useTranslation()
  const { values, plugin, sensitiveLocked, isSubmitting } =
    useChannelEditorContext()

  return (
    <>
      <ResponsesWebSocketSetting
        channelType={values.type}
        supported={plugin.responsesWebsocket}
        disabled={sensitiveLocked || isSubmitting}
      />
      {values.type === 1 && (
        <ChannelSwitchField
          name='force_format'
          label={t('Force Format')}
          description={t(
            'Force format response to OpenAI standard (OpenAI channel only)'
          )}
          disabled={sensitiveLocked}
        />
      )}
      {values.type === CHANNEL_TYPE_OLLAMA && (
        <ChannelSwitchField
          name='ollama_openai_chat'
          label={t('Use OpenAI-compatible Ollama chat API')}
          description={t(
            'Send chat completions to the OpenAI-compatible /v1/chat/completions instead of the native Ollama /api/chat'
          )}
          disabled={sensitiveLocked}
        />
      )}
      <ChannelSwitchField
        name='thinking_to_content'
        label={t('Thinking to Content')}
        description={t('Convert reasoning_content to <think> tag in content')}
        disabled={sensitiveLocked}
      />
      <ChannelTextField
        name='system_prompt'
        rows={3}
        label={t('System Prompt')}
        placeholder={t('Enter system prompt (user prompt takes priority)')}
        description={t('Default system prompt for this channel')}
      />
      <ChannelSwitchField
        name='system_prompt_override'
        label={t('System Prompt Concatenation')}
        description={t(
          'Concatenate channel system prompt with user&apos;s prompt'
        )}
        disabled={sensitiveLocked}
      />
    </>
  )
}
