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
import { useCallback } from 'react'
import type { SubmitErrorHandler, UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { fromRequestPluginConfigDraft } from '@/features/task-plugins/lib/request-plugins'
import { handleServerError } from '@/lib/handle-server-error'

import type { TaskPluginOption } from '../api'
import type { MissingModelsAction } from '../components/dialogs/missing-models-confirmation-dialog'
import { CHANNEL_TYPE_TASK_PLUGIN, ERROR_MESSAGES } from '../constants'
import {
  findMissingModelsInMapping,
  formatModelsArray,
  hasModelConfigChanged,
  parseModelsString,
  validateModelMappingJson,
  type ChannelFormValues,
} from '../lib'
import { SENSITIVE_FORM_FIELDS } from '../lib/channel-editor'
import {
  collectInvalidStatusCodeEntries,
  collectNewDisallowedStatusCodeRedirects,
} from '../lib/status-code-risk-guard'
import type { Channel } from '../types'
import { useChannelMutateForm } from './use-channel-mutate-form'
import { usePendingQuestion } from './use-pending-question'

type ChannelSubmitParams = {
  form: UseFormReturn<ChannelFormValues>
  currentRow: Channel | null | undefined
  channel: Channel | undefined
  isEditing: boolean
  isMultiKeyChannel: boolean
  /** The saved channel is loaded, or a new channel has its provider. */
  ready: boolean
  sensitiveLocked: boolean
  /** Set while the bound plugin gets its credentials from its own login. */
  loginPlugin: TaskPluginOption | undefined
  pluginConfigSchema: TaskPluginOption['channelConfig']
  showErrors: (...fields: string[]) => void
  onSuccess: () => void
  onLoginNeeded: (channelId: number, plugin: TaskPluginOption) => void
}

/** Checks the draft, asks about risky parts and saves the channel. */
export function useChannelSubmit(props: ChannelSubmitParams) {
  const { t } = useTranslation()
  const {
    form,
    isEditing,
    ready,
    sensitiveLocked,
    loginPlugin,
    pluginConfigSchema,
    showErrors,
    onLoginNeeded,
  } = props
  const { dirtyFields, defaultValues, isSubmitting } = form.formState
  const missingModels = usePendingQuestion<string[], MissingModelsAction>(
    'cancel'
  )
  const statusCodeRisk = usePendingQuestion<string[], boolean>(false)
  const askAboutMissingModels = missingModels.ask
  const askAboutStatusCodes = statusCodeRisk.ask
  const mutation = useChannelMutateForm({
    currentRow: props.currentRow,
    storedHeaderPassthrough: props.channel?.header_passthrough_enabled,
    isEditing,
    isMultiKeyChannel: props.isMultiKeyChannel,
    onSuccess: props.onSuccess,
  })
  const saveChannel = mutation.mutateAsync

  const onSubmit = useCallback(
    async (data: ChannelFormValues) => {
      if (!ready) return
      // Validate key is required when creating
      if (!isEditing && !loginPlugin && !data.key?.trim()) {
        form.setError('key', {
          type: 'manual',
          message: ERROR_MESSAGES.REQUIRED_KEY,
        })
        showErrors('key')
        return
      }

      if (sensitiveLocked) {
        const hasSensitiveChanges = SENSITIVE_FORM_FIELDS.some((field) =>
          Boolean(dirtyFields[field])
        )
        if (hasSensitiveChanges) {
          toast.error(
            t('You do not have permission to edit sensitive channel settings.')
          )
          return
        }
      }

      // Edited plugin settings are saved as values; untouched ones stay as
      // they were saved.
      if (
        data.type === CHANNEL_TYPE_TASK_PLUGIN &&
        pluginConfigSchema &&
        data.plugin_config_draft
      ) {
        const parsed = fromRequestPluginConfigDraft(
          pluginConfigSchema,
          data.plugin_config_draft
        )
        if (Object.keys(parsed.errors).length > 0) {
          showErrors('plugin_config')
          toast.error(t('Please fix the highlighted fields before saving'))
          return
        }
        data.plugin_config = parsed.config
      }

      // Validate status_code_mapping entries
      if (data.status_code_mapping?.trim()) {
        const invalidEntries = collectInvalidStatusCodeEntries(
          data.status_code_mapping
        )
        if (invalidEntries.length > 0) {
          const message = t(
            'Invalid status code mapping entries: {{entries}}',
            {
              entries: invalidEntries.join(', '),
            }
          )
          form.setError('status_code_mapping', { type: 'manual', message })
          showErrors('status_code_mapping')
          toast.error(message)
          return
        }

        const riskyRedirects = collectNewDisallowedStatusCodeRedirects(
          defaultValues?.status_code_mapping ?? '',
          data.status_code_mapping
        )
        if (riskyRedirects.length > 0) {
          const confirmed = await askAboutStatusCodes(riskyRedirects)
          if (!confirmed) return
        }
      }

      // Validate model_mapping JSON format
      const hasModelMapping =
        typeof data.model_mapping === 'string' &&
        data.model_mapping.trim() !== ''
      const modelMappingValue = data.model_mapping || ''

      if (hasModelMapping) {
        const validation = validateModelMappingJson(modelMappingValue)
        if (!validation.valid) {
          form.setError('model_mapping', {
            type: 'manual',
            message: t(validation.error || 'Invalid model mapping'),
          })
          showErrors('model_mapping')
          handleServerError(
            validation,
            t(validation.error || 'Invalid model mapping')
          )
          return
        }
      }

      // Normalize models array
      const normalizedModels = parseModelsString(data.models || '')

      // Check for missing models in model_mapping
      if (hasModelMapping) {
        const missingModels = findMissingModelsInMapping(
          modelMappingValue,
          normalizedModels
        )

        const shouldPromptMissing =
          missingModels.length > 0 &&
          hasModelConfigChanged(
            normalizedModels,
            data.model_mapping || '',
            parseModelsString(defaultValues?.models ?? ''),
            defaultValues?.model_mapping ?? ''
          )

        if (shouldPromptMissing) {
          const confirmAction = await askAboutMissingModels(missingModels)
          if (confirmAction === 'cancel') {
            return
          }
          if (confirmAction === 'add') {
            const updatedModels = [
              ...new Set([...normalizedModels, ...missingModels]),
            ]
            data.models = formatModelsArray(updatedModels)
            form.setValue('models', data.models)
          }
        }
      }

      // A login plugin never takes a typed key, even one left over from
      // another provider.
      if (loginPlugin) data.key = ''

      try {
        const result = await saveChannel(data)
        if (!isEditing && loginPlugin && result.channelId) {
          onLoginNeeded(result.channelId, loginPlugin)
        }
      } catch {
        // The mutation reports the server error; keep the draft open for correction.
      }
    },
    [
      isEditing,
      ready,
      loginPlugin,
      pluginConfigSchema,
      sensitiveLocked,
      dirtyFields,
      defaultValues,
      form,
      askAboutMissingModels,
      askAboutStatusCodes,
      saveChannel,
      showErrors,
      onLoginNeeded,
      t,
    ]
  )

  const onInvalid = useCallback<SubmitErrorHandler<ChannelFormValues>>(
    (errors) => {
      showErrors(...Object.keys(errors))
      toast.error(t('Please fix the highlighted fields before saving'))
    },
    [showErrors, t]
  )

  return {
    onSubmit,
    onInvalid,
    isSubmitting: mutation.isPending || isSubmitting,
    missingModels,
    statusCodeRisk,
  }
}
