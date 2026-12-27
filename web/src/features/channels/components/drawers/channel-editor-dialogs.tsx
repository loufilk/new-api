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

import { SecureVerificationDialog } from '@/features/auth/secure-verification'

import { channelsQueryKeys } from '../../lib'
import { AdvancedCustomEditorDialog } from '../dialogs/advanced-custom-editor-dialog'
import { ConfigureModelsDialog } from '../dialogs/configure-models-dialog'
import { MissingModelsConfirmationDialog } from '../dialogs/missing-models-confirmation-dialog'
import { ParamOverrideEditorDialog } from '../dialogs/param-override-editor-dialog'
import { PluginLoginDialog } from '../dialogs/plugin-login-dialog'
import { StatusCodeRiskDialog } from '../dialogs/status-code-risk-dialog'
import { ModelMappingBatchDialog } from '../model-mapping-batch-dialog'
import { useChannelEditorContext } from './channel-editor-context'

/**
 * Dialogs opened from the form. They live outside of it so that submitting
 * one of them never submits the channel.
 */
export function ChannelEditorDialogs() {
  const queryClient = useQueryClient()
  const {
    open,
    form,
    values,
    view,
    models,
    plugin,
    discovery,
    redirects,
    submission,
    sensitiveLocked,
    keyDisclosure,
    paramOverrideEditorOpen,
    setParamOverrideEditorOpen,
    routesEditorOpen,
    setRoutesEditorOpen,
    loginRequest,
    setLoginRequest,
  } = useChannelEditorContext()
  const { missingModels, statusCodeRisk } = submission

  return (
    <>
      {open && view.modelConfiguration && (
        <ConfigureModelsDialog
          open
          models={models.names}
          plugins={plugin.extensions}
          initialPluginKey={view.modelConfiguration.pluginKey}
          onOpenChange={(nextOpen) => {
            if (!nextOpen) view.setModelConfiguration(null)
          }}
          onApply={models.select}
          onRedirect={(model) => redirects.requestDraft(model, '')}
        />
      )}

      {open && redirects.batchSource && (
        <ModelMappingBatchDialog
          open
          upstreamModels={discovery.models}
          channelModels={models.names}
          initialSource={redirects.batchSource}
          onOpenChange={(nextOpen) => {
            if (!nextOpen) redirects.setBatchSource(null)
          }}
          onApply={redirects.applyBatch}
        />
      )}

      {paramOverrideEditorOpen && !sensitiveLocked && (
        <ParamOverrideEditorDialog
          open
          value={values.param_override || ''}
          onOpenChange={setParamOverrideEditorOpen}
          onSave={(nextValue) => {
            form.setValue('param_override', nextValue, {
              shouldDirty: true,
              shouldValidate: true,
            })
          }}
        />
      )}

      {routesEditorOpen && !sensitiveLocked && (
        <AdvancedCustomEditorDialog
          open
          value={values.advanced_custom || ''}
          onOpenChange={setRoutesEditorOpen}
          onSave={(nextValue) => {
            form.setValue('advanced_custom', nextValue, {
              shouldDirty: true,
              shouldValidate: true,
            })
          }}
        />
      )}

      <SecureVerificationDialog {...keyDisclosure.verification.dialogProps} />

      <MissingModelsConfirmationDialog
        open={missingModels.open}
        missingModels={missingModels.details ?? []}
        onConfirm={missingModels.answer}
      />

      <StatusCodeRiskDialog
        open={statusCodeRisk.open}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) statusCodeRisk.answer(false)
        }}
        detailItems={statusCodeRisk.details ?? []}
        onConfirm={() => statusCodeRisk.answer(true)}
      />

      {loginRequest && (
        <PluginLoginDialog
          open
          onOpenChange={(nextOpen) => {
            if (!nextOpen) setLoginRequest(null)
          }}
          channelId={loginRequest.channelId}
          keyIndex={loginRequest.keyIndex}
          add={loginRequest.add}
          plugin={loginRequest.plugin}
          onDone={() => {
            // A login can enable the channel, so the list refreshes too.
            void queryClient.invalidateQueries({
              queryKey: channelsQueryKeys.detail(loginRequest.channelId),
            })
            void queryClient.invalidateQueries({
              queryKey: channelsQueryKeys.lists(),
            })
          }}
        />
      )}
    </>
  )
}
