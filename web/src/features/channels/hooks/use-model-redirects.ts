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
import { useCallback, useRef, useState, useSyncExternalStore } from 'react'
import type { UseFormReturn } from 'react-hook-form'

import type {
  ModelMappingBatchResult,
  ModelMappingBatchSource,
} from '../components/model-mapping-batch-dialog'
import type { ModelMappingDraftRequest } from '../components/model-mapping-editor'
import {
  formatModelsArray,
  mergeModelMappingPairs,
  parseModelsString,
  type ChannelFormValues,
} from '../lib'
import {
  getMappingPairs,
  getModelMappingSyncBaseline,
} from '../lib/channel-editor'
import type { ChannelEditorView } from './use-channel-editor-view'
import {
  REDIRECT_PANEL_MIN_VIEWPORT,
  useRedirectPanelPlacement,
} from './use-redirect-panel-placement'

function subscribeToResize(onChange: () => void) {
  window.addEventListener('resize', onChange)
  return () => window.removeEventListener('resize', onChange)
}

const isViewportWide = () => window.innerWidth >= REDIRECT_PANEL_MIN_VIEWPORT

/** Model mapping edits, inline or in the floating panel beside the sheet. */
export function useModelRedirects(
  form: UseFormReturn<ChannelFormValues>,
  view: ChannelEditorView
) {
  const { formRef, side, showBlock } = view
  const viewportWide = useSyncExternalStore(subscribeToResize, isViewportWide)
  const [draftRequest, setDraftRequest] =
    useState<ModelMappingDraftRequest | null>(null)
  const draftToken = useRef(0)
  const [batchSource, setBatchSource] =
    useState<ModelMappingBatchSource | null>(null)
  const [panelOpen, setPanelOpen] = useState(false)
  const [syncModels, setSyncModels] = useState(true)
  const panelPlacement = useRedirectPanelPlacement(
    formRef,
    panelOpen && viewportWide,
    side
  )
  const syncedAliases = useRef(new Set<string>())
  const syncedTargets = useRef(new Set<string>())

  // The drawer stays mounted between channels, so the sync baseline must be
  // rebuilt whenever another channel is loaded.
  const resetSync = useCallback((mapping = '', modelsValue = '') => {
    const baseline = getModelMappingSyncBaseline(mapping, modelsValue)
    syncedAliases.current = baseline.aliases
    syncedTargets.current = baseline.targets
  }, [])

  // Keep the model list in step with mappings edited from the redirect panel:
  // complete pairs publish the request name and hide the raw upstream name,
  // deleting a pair reverses that. The refs remember what this sync changed so
  // only its own additions and removals are undone.
  const syncModelsWithMapping = useCallback(
    (mapping: string) => {
      const pairs = getMappingPairs(mapping)
      if (!pairs) return
      const aliases = new Set(pairs.map((pair) => pair.from))
      const targets = new Set(pairs.map((pair) => pair.to))
      const models = new Set(
        parseModelsString(form.getValues('models') || '').filter(
          (model) => !syncedAliases.current.has(model) || aliases.has(model)
        )
      )
      for (const target of syncedTargets.current) models.add(target)
      for (const target of targets) models.delete(target)
      for (const alias of aliases) models.add(alias)
      syncedAliases.current = aliases
      syncedTargets.current = targets
      form.setValue('models', formatModelsArray([...models]))
    },
    [form]
  )

  const applyBatch = useCallback(
    (result: ModelMappingBatchResult) => {
      const current = form.getValues('model_mapping') || ''
      const merged = mergeModelMappingPairs(current, result.pairs)
      if (merged === null) return
      form.setValue('model_mapping', merged, { shouldDirty: true })
      if (result.syncModels) {
        // Mapping edits made outside the redirect panel are not synced, so
        // rebase on the current values and revert only this batch's changes.
        resetSync(current, form.getValues('models') || '')
        syncModelsWithMapping(merged)
      }
    },
    [form, resetSync, syncModelsWithMapping]
  )

  const changeFromPanel = useCallback(
    (value: string) => {
      form.setValue('model_mapping', value, { shouldDirty: true })
    },
    [form]
  )
  const commitFromPanel = useCallback(
    (value: string) => {
      if (syncModels) syncModelsWithMapping(value)
    },
    [syncModels, syncModelsWithMapping]
  )

  const openPanel = useCallback(() => {
    // Pre-existing mappings count as already synced, so opening the panel
    // never rewrites the model list on its own.
    resetSync(
      form.getValues('model_mapping') || '',
      form.getValues('models') || ''
    )
    setPanelOpen(true)
  }, [form, resetSync])
  const closePanel = useCallback(() => setPanelOpen(false), [])

  const raiseDraft = useCallback(
    (from: string, to: string, focus?: ModelMappingDraftRequest['focus']) => {
      draftToken.current += 1
      setDraftRequest({ from, to, focus, token: draftToken.current })
    },
    []
  )
  // Open a mapping row for a model the user picked elsewhere and hand focus to
  // the mapping editor. Drafts are saved once both names are set.
  const requestDraft = useCallback(
    (from: string, to: string) => {
      showBlock('mapping')
      raiseDraft(from, to)
    },
    [showBlock, raiseDraft]
  )
  // Open a draft without guessing or publishing a request name.
  const redirectFetchedModel = useCallback(
    (model: string) => {
      if (!isViewportWide()) {
        requestDraft('', model)
        return
      }
      openPanel()
      raiseDraft('', model, 'from')
    },
    [requestDraft, openPanel, raiseDraft]
  )

  return {
    viewportWide,
    draftRequest,
    clearDraftRequest: useCallback(() => setDraftRequest(null), []),
    requestDraft,
    redirectFetchedModel,
    batchSource,
    setBatchSource,
    applyBatch,
    panelOpen,
    panelPlacement: panelOpen && viewportWide ? panelPlacement : null,
    openPanel,
    closePanel,
    changeFromPanel,
    commitFromPanel,
    syncModels,
    setSyncModels,
    resetSync,
  }
}
