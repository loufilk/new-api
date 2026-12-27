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
import { useCallback, useMemo } from 'react'
import type { UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'

import type { TaskPluginOption } from '../api'
import {
  extractMappingSourceModels,
  extractRedirectModels,
  formatModelsArray,
  parseModelsString,
  type ChannelFormValues,
} from '../lib'
import { getModelMappingGuardrail } from '../lib/channel-editor'

type ChannelModelListParams = {
  form: UseFormReturn<ChannelFormValues>
  values: ChannelFormValues
  /** Every model the site knows, for the picker and the presets. */
  allModels: string[]
  extensions: TaskPluginOption[]
  plugins: TaskPluginOption[] | undefined
}

/** The models a channel serves and the ways to fill that list. */
export function useChannelModelList(props: ChannelModelListParams) {
  const { t } = useTranslation()
  const { copyToClipboard } = useCopyToClipboard()
  const { form, allModels, extensions, plugins } = props
  const type = props.values.type
  const modelsValue = props.values.models
  const mappingValue = props.values.model_mapping

  const names = useMemo(() => parseModelsString(modelsValue), [modelsValue])
  const mapping = useMemo(
    () => getModelMappingGuardrail(mappingValue, names),
    [mappingValue, names]
  )
  const redirectTargets = useMemo(
    () => extractRedirectModels(mappingValue || ''),
    [mappingValue]
  )
  const redirectSources = useMemo(
    () => extractMappingSourceModels(mappingValue || ''),
    [mappingValue]
  )
  const upstreamAliases = useMemo(() => {
    const aliases: Record<string, string> = {}
    for (const entry of mapping.entries) aliases[entry.target] ??= entry.source
    return aliases
  }, [mapping.entries])

  // Redirected models carry their upstream target as a hint so the picker
  // shows which names are aliases.
  const options = useMemo(() => {
    const targetBySource = new Map(
      mapping.entries.map((entry) => [entry.source, entry.target])
    )
    return [
      ...new Set([
        ...allModels,
        ...names,
        ...extensions.flatMap((plugin) => plugin.models),
      ]),
    ].map((model) => {
      const target = targetBySource.get(model)
      return {
        value: model,
        label: model,
        hint: target
          ? t('Redirects to {{model}}', { model: target })
          : undefined,
      }
    })
  }, [allModels, names, extensions, mapping.entries, t])

  const related = useMemo(
    () =>
      type === 1
        ? allModels.filter(
            (model) => model.startsWith('gpt-') || model.startsWith('text-')
          )
        : allModels,
    [allModels, type]
  )

  const replace = useCallback(
    (models: string[]) => form.setValue('models', formatModelsArray(models)),
    [form]
  )
  const select = useCallback(
    (models: string[]) => form.setValue('models', models.join(',')),
    [form]
  )

  const fillRelated = useCallback(() => {
    replace(related)
    toast.success(
      t('Filled {{count}} related model(s)', { count: related.length })
    )
  }, [related, replace, t])

  const clear = useCallback(() => {
    form.setValue('models', '')
    toast.success(t('Cleared all models'))
  }, [form, t])

  const copy = useCallback(async () => {
    await copyToClipboard(form.getValues('models'))
  }, [form, copyToClipboard])

  const addPreset = useCallback(
    (group: { name: string; items: string | string[] }) => {
      try {
        const items: unknown = Array.isArray(group.items)
          ? group.items
          : JSON.parse(group.items)
        if (!Array.isArray(items)) throw new Error('Invalid items format')
        replace([...names, ...items])
        toast.success(
          t('Added {{count}} models from "{{name}}"', {
            count: items.length,
            name: group.name,
          })
        )
      } catch {
        toast.error(t('Failed to parse group items'))
      }
    },
    [names, replace, t]
  )

  // Binding an upstream plugin publishes its models like the type-61 prefill;
  // unbinding removes the models that no remaining bound plugin declares.
  const changeUpstreamPlugins = useCallback(
    (keys: string[]) => {
      const declaredBy = (bound: readonly string[]) =>
        new Set(
          (plugins ?? [])
            .filter((plugin) => bound.includes(plugin.key))
            .flatMap((plugin) => plugin.models)
        )
      const previous = form.getValues('task_extend_plugin_keys') ?? []
      const added = declaredBy(keys.filter((key) => !previous.includes(key)))
      const kept = declaredBy(keys)
      const dropped = declaredBy(previous.filter((key) => !keys.includes(key)))
      const models = parseModelsString(form.getValues('models') || '').filter(
        (model) => kept.has(model) || !dropped.has(model)
      )
      for (const model of added) {
        if (!models.includes(model)) models.push(model)
      }
      form.setValue('task_extend_plugin_keys', keys, { shouldDirty: true })
      form.setValue('models', models.join(','), { shouldDirty: true })
    },
    [form, plugins]
  )

  return {
    names,
    options,
    related,
    mapping,
    redirectTargets,
    redirectSources,
    upstreamAliases,
    replace,
    select,
    fillRelated,
    clear,
    copy,
    addPreset,
    changeUpstreamPlugins,
  }
}
