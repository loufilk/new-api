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
import { Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import {
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerFormClassName,
} from '@/components/drawer-layout'
import { ErrorState } from '@/components/error-state'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Form } from '@/components/ui/form'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetFooter,
} from '@/components/ui/sheet'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import {
  useChannelEditor,
  type ChannelMutateDrawerProps,
} from '../../hooks/use-channel-editor'
import { ModelRedirectPanel } from '../model-redirect-panel'
import { ChannelEditorBody } from './channel-editor-body'
import {
  ChannelEditorContext,
  useChannelEditorContext,
} from './channel-editor-context'
import { ChannelEditorDialogs } from './channel-editor-dialogs'
import { ChannelEditorHeader } from './channel-editor-header'
import { ChannelProviderPicker } from './channel-provider-picker'
import { ChannelEditorLoadingState } from './sections/channel-editor-loading-state'
import { ChannelWarningAlert } from './sections/channel-warning-alert'

/** Creates a channel, or edits the one in `currentRow`, in a side sheet. */
export function ChannelMutateDrawer(props: ChannelMutateDrawerProps) {
  const editor = useChannelEditor(props)

  return (
    <ChannelEditorContext value={editor}>
      <Sheet open={editor.open} onOpenChange={editor.changeOpen}>
        <SheetContent
          side={editor.view.side}
          className={sideDrawerContentClassName('sm:max-w-7xl')}
        >
          <ChannelEditorHeader />
          <ProviderList />
          <EditorNotices />
          <EditorForm />
          <EditorFooter />
          <RedirectPanel />
        </SheetContent>
      </Sheet>
      <ChannelEditorDialogs />
    </ChannelEditorContext>
  )
}

function ProviderList() {
  const {
    view,
    isEditing,
    provider,
    selectProvider,
    queries,
    canBindTaskPlugin,
    canEditSensitive,
    isSubmitting,
  } = useChannelEditorContext()
  const { pluginOptionsQuery } = queries
  if (!view.choosingProvider) return null

  return (
    <ChannelProviderPicker
      isCreating={!isEditing}
      plugins={pluginOptionsQuery.data ?? []}
      currentProvider={provider}
      canBindPlugin={canBindTaskPlugin}
      loading={pluginOptionsQuery.isLoading}
      failed={pluginOptionsQuery.isError}
      disabled={isSubmitting || !canEditSensitive}
      onRetry={() => {
        void pluginOptionsQuery.refetch()
      }}
      onSelect={selectProvider}
    />
  )
}

function EditorNotices() {
  const { t } = useTranslation()
  const { sensitiveLocked, connection } = useChannelEditorContext()
  const { detected } = connection

  return (
    <>
      {sensitiveLocked && (
        <ChannelWarningAlert>
          {t('Sensitive channel settings are read-only for your account.')}{' '}
          {t(
            'You can still edit non-sensitive operations fields such as models, groups, priority, and weight.'
          )}
        </ChannelWarningAlert>
      )}
      {detected && (
        <Alert>
          <AlertDescription className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
            <span>{t('Connection info detected in clipboard')}</span>
            <span className='flex shrink-0 gap-2'>
              <Button
                type='button'
                size='sm'
                onClick={() => connection.apply(detected)}
              >
                {t('Fill in')}
              </Button>
              <Button
                type='button'
                variant='ghost'
                size='sm'
                onClick={connection.dismiss}
              >
                {t('Ignore')}
              </Button>
            </span>
          </AlertDescription>
        </Alert>
      )}
    </>
  )
}

function EditorForm() {
  const { formRef, view, form, submission } = useChannelEditorContext()

  return (
    <Form {...form}>
      <form
        id='channel-form'
        ref={formRef}
        onSubmit={form.handleSubmit(submission.onSubmit, submission.onInvalid)}
        className={sideDrawerFormClassName(
          cn('relative', view.choosingProvider && 'hidden')
        )}
        hidden={view.choosingProvider}
      >
        <EditorContent />
      </form>
    </Form>
  )
}

function EditorContent() {
  const { t } = useTranslation()
  const { isEditing, provider, channel, queries } = useChannelEditorContext()
  const { channelQuery } = queries

  if (isEditing && channelQuery.isError && !channel) {
    return (
      <ErrorState
        title={t('Failed to load channel')}
        description={getServerErrorMessage(
          channelQuery.error,
          t('Failed to load channel')
        )}
        onRetry={() => {
          void channelQuery.refetch()
        }}
      />
    )
  }
  if (isEditing && !channel) return <ChannelEditorLoadingState />
  if (!provider) return null
  return <ChannelEditorBody />
}

function EditorFooter() {
  const { t } = useTranslation()
  const {
    view,
    isEditing,
    provider,
    plugin,
    channel,
    canEditSensitive,
    isSubmitting,
  } = useChannelEditorContext()
  const { choosingProvider, setChoosingProvider } = view
  let submitLabel = t('Create Channel')
  if (plugin.hasLogin) submitLabel = t('Save and log in')
  if (isEditing) submitLabel = t('Update Channel')

  return (
    <SheetFooter className={sideDrawerFooterClassName()}>
      {choosingProvider && provider ? (
        <Button
          type='button'
          variant='outline'
          disabled={isSubmitting}
          onClick={() => setChoosingProvider(false)}
        >
          {t('Cancel')}
        </Button>
      ) : (
        <SheetClose
          render={<Button variant='outline' disabled={isSubmitting} />}
        >
          {t('Cancel')}
        </SheetClose>
      )}
      {!choosingProvider && (
        <Button
          form='channel-form'
          type='submit'
          disabled={isSubmitting || (isEditing ? !channel : !canEditSensitive)}
        >
          {isSubmitting && (
            <Loader2 className='animate-spin' aria-hidden='true' />
          )}
          {submitLabel}
        </Button>
      )}
    </SheetFooter>
  )
}

function RedirectPanel() {
  const {
    redirects,
    models,
    discovery,
    values,
    openBatchMapping,
    isSubmitting,
  } = useChannelEditorContext()
  const { panelPlacement } = redirects
  if (!panelPlacement) return null
  const names = models.options.map((option) => option.value)

  return (
    <ModelRedirectPanel
      defaultPosition={{ x: panelPlacement.x, y: panelPlacement.y }}
      width={panelPlacement.width}
      onClose={redirects.closePanel}
      mappingCount={models.mapping.entries.length}
      mappingValue={values.model_mapping || ''}
      onMappingChange={redirects.changeFromPanel}
      onMappingCommit={redirects.commitFromPanel}
      onBatchAdd={openBatchMapping}
      syncModels={redirects.syncModels}
      onSyncModelsChange={redirects.setSyncModels}
      sourceModelOptions={names}
      targetModelOptions={[...new Set([...discovery.models, ...names])]}
      draftRequest={redirects.draftRequest}
      onDraftRequestHandled={redirects.clearDraftRequest}
      disabled={isSubmitting}
    />
  )
}
