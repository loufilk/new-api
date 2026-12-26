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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Plus, Trash2 } from 'lucide-react'
import { Reorder } from 'motion/react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { AutoGroupOrderItem } from '@/components/auto-group-order-item'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Combobox } from '@/components/ui/combobox'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import { renameSystemGroups } from '../api'
import {
  SettingsPageActionsPortal,
  SettingsPageFormActions,
} from '../components/settings-page-context'
import { isGroupConflict, refreshGroups, type GroupsData } from './api'
import {
  hasInvalidRules,
  parseRules,
  serializeRules,
  type GroupRulesDraft,
  type GroupRulesOptions,
} from './group-rules-model'

function replaceAt<T>(items: T[], index: number, item: T): T[] {
  return items.map((value, position) => (position === index ? item : value))
}

function removeAt<T>(items: T[], index: number): T[] {
  return items.filter((_, position) => position !== index)
}

export function GroupRules(props: {
  data: GroupsData
  options: GroupRulesOptions
  /** The tab stays mounted while hidden; only the open one owns the header. */
  active: boolean
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [loaded, setLoaded] = useState(props.options)
  const [draft, setDraft] = useState(() => parseRules(props.options))
  const current = serializeRules(draft)
  const saved = serializeRules(parseRules(loaded))
  const changedKeys = (
    Object.keys(current) as (keyof GroupRulesOptions)[]
  ).filter((key) => current[key] !== saved[key])
  const dirty = changedKeys.length > 0
  const invalid = hasInvalidRules(draft)

  // Follow the server while nothing is being edited. An open draft keeps the
  // values it started from, so saving it later is refused instead of
  // overwriting another administrator.
  const stale = JSON.stringify(props.options) !== JSON.stringify(loaded)
  if (stale && !dirty) {
    setLoaded(props.options)
    setDraft(parseRules(props.options))
  }

  const options = props.data.groups.map((group) => ({
    value: group.name,
    label:
      group.label && group.label !== group.name
        ? `${group.label} · ${group.name}`
        : group.name,
  }))
  const update = (patch: Partial<GroupRulesDraft>) =>
    setDraft((previous) => ({ ...previous, ...patch }))

  const save = useMutation({
    mutationFn: async () => {
      const response = await renameSystemGroups({
        renames: [],
        options: Object.fromEntries(
          changedKeys.map((key) => [key, current[key]])
        ),
        expected: Object.fromEntries(
          changedKeys.map((key) => [key, loaded[key]])
        ),
      })
      if (!response.success) throw createServerError(response)
      return response.data?.applied_options ?? {}
    },
    onSuccess: async (applied) => {
      const next = { ...loaded, ...current, ...applied }
      setLoaded(next)
      setDraft(parseRules(next))
      toast.success(t('Rules saved.'))
      await refreshGroups(client)
    },
    onError: (error) => {
      if (isGroupConflict(error)) {
        void client.invalidateQueries({ queryKey: ['system-options'] })
        toast.error(
          t(
            'Another administrator changed these rules. Discard your edits to load the latest, then change them again.'
          )
        )
        return
      }
      handleServerError(error, t('Failed to save the rules.'))
    },
  })

  return (
    <div className='space-y-6'>
      {props.active && dirty && (
        <SettingsPageActionsPortal>
          <Button
            size='sm'
            variant='outline'
            disabled={save.isPending}
            onClick={() => {
              setLoaded(props.options)
              setDraft(parseRules(props.options))
            }}
          >
            {t('Discard')}
          </Button>
        </SettingsPageActionsPortal>
      )}
      {props.active && (
        <SettingsPageFormActions
          saveLabel='Save rules'
          isSaving={save.isPending}
          isSaveDisabled={!dirty || invalid}
          onSave={() => save.mutate()}
        />
      )}
      {invalid && dirty && (
        <p role='alert' className='text-destructive text-sm'>
          {t(
            'Complete every rule, and keep only one rule for each pair of groups.'
          )}
        </p>
      )}

      <RuleCard
        title={t('Special rates between groups')}
        description={t(
          'An account in the first group pays this rate when its API key uses the second group.'
        )}
        onAdd={() =>
          update({
            rates: [
              ...draft.rates,
              { id: crypto.randomUUID(), user: '', group: '', ratio: '' },
            ],
          })
        }
        empty={draft.rates.length === 0}
      >
        {draft.rates.map((rule, index) => {
          const change = (patch: Partial<typeof rule>) =>
            update({
              rates: replaceAt(draft.rates, index, { ...rule, ...patch }),
            })
          return (
            <RuleRow
              key={rule.id}
              index={index}
              options={options}
              user={rule.user}
              group={rule.group}
              onUser={(user) => change({ user })}
              onGroup={(group) => change({ group })}
              onRemove={() => update({ rates: removeAt(draft.rates, index) })}
            >
              <Input
                className='w-24'
                inputMode='decimal'
                aria-label={t('Rate multiplier')}
                placeholder='0.8'
                value={rule.ratio}
                onChange={(event) => change({ ratio: event.target.value })}
              />
            </RuleRow>
          )
        })}
      </RuleCard>

      <RuleCard
        title={t('Visibility exceptions')}
        description={t(
          'Show or hide a group for accounts in another group. Groups for authorized accounts only are not affected.'
        )}
        onAdd={() =>
          update({
            visibility: [
              ...draft.visibility,
              {
                id: crypto.randomUUID(),
                user: '',
                group: '',
                visible: true,
                text: '',
              },
            ],
          })
        }
        empty={draft.visibility.length === 0}
      >
        {draft.visibility.map((rule, index) => {
          const change = (patch: Partial<typeof rule>) =>
            update({
              visibility: replaceAt(draft.visibility, index, {
                ...rule,
                ...patch,
              }),
            })
          return (
            <RuleRow
              key={rule.id}
              index={index}
              options={options}
              user={rule.user}
              group={rule.group}
              onUser={(user) => change({ user })}
              onGroup={(group) => change({ group })}
              onRemove={() =>
                update({ visibility: removeAt(draft.visibility, index) })
              }
            >
              <NativeSelect
                className='w-24'
                aria-label={t('Effect')}
                value={rule.visible ? 'show' : 'hide'}
                onChange={(event) =>
                  change({ visible: event.target.value === 'show' })
                }
              >
                <NativeSelectOption value='show'>
                  {t('Show')}
                </NativeSelectOption>
                <NativeSelectOption value='hide'>
                  {t('Hide')}
                </NativeSelectOption>
              </NativeSelect>
            </RuleRow>
          )
        })}
      </RuleCard>

      <Card>
        <CardHeader>
          <CardTitle>{t('Auto order')}</CardTitle>
          <CardDescription>
            {t(
              'Only older API keys set to Auto use this. They try the groups from top to bottom.'
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className='space-y-4'>
          <Reorder.Group
            as='ol'
            axis='y'
            values={draft.auto}
            onReorder={(auto) => update({ auto })}
            aria-label={t('Auto order')}
            className='flex max-w-xl flex-col gap-2'
          >
            {draft.auto.map((name, index) => (
              <AutoGroupOrderItem
                key={name}
                value={name}
                group={
                  options.find(({ value }) => value === name)?.label ?? name
                }
                index={index}
                count={draft.auto.length}
                onMove={(from, direction) => {
                  const to = direction === 'up' ? from - 1 : from + 1
                  if (to < 0 || to >= draft.auto.length) return
                  const auto = [...draft.auto]
                  ;[auto[from], auto[to]] = [auto[to], auto[from]]
                  update({ auto })
                }}
                onRemove={() =>
                  update({ auto: draft.auto.filter((item) => item !== name) })
                }
              />
            ))}
          </Reorder.Group>
          <div className='flex max-w-xl flex-wrap items-end gap-4'>
            <Combobox
              className='w-56'
              aria-label={t('Add group')}
              placeholder={t('Add group')}
              options={options.filter(
                ({ value }) => !draft.auto.includes(value)
              )}
              value={null}
              onValueChange={(name: string | null) => {
                if (name) update({ auto: [...draft.auto, name] })
              }}
            />
            <Field className='w-56'>
              <FieldLabel htmlFor='max-auto-groups'>
                {t('Maximum custom groups per token')}
              </FieldLabel>
              <Input
                id='max-auto-groups'
                type='number'
                min={1}
                step={1}
                value={draft.maxAuto}
                onChange={(event) => update({ maxAuto: event.target.value })}
              />
            </Field>
          </div>
        </CardContent>
      </Card>
    </div>
  )
}

function RuleCard(props: {
  title: string
  description: string
  empty: boolean
  onAdd: () => void
  children: React.ReactNode
}) {
  const { t } = useTranslation()
  return (
    <Card>
      <CardHeader>
        <CardTitle>{props.title}</CardTitle>
        <CardDescription>{props.description}</CardDescription>
      </CardHeader>
      <CardContent className='space-y-3'>
        {props.empty ? (
          <p className='text-muted-foreground text-sm'>{t('No rules.')}</p>
        ) : (
          <ul aria-label={props.title} className='space-y-2'>
            {props.children}
          </ul>
        )}
        <Button
          variant='outline'
          size='sm'
          aria-label={`${t('Add rule')}: ${props.title}`}
          onClick={props.onAdd}
        >
          <Plus aria-hidden='true' />
          {t('Add rule')}
        </Button>
      </CardContent>
    </Card>
  )
}

function RuleRow(props: {
  index: number
  options: { value: string; label: string }[]
  user: string
  group: string
  onUser: (name: string) => void
  onGroup: (name: string) => void
  onRemove: () => void
  children: React.ReactNode
}) {
  const { t } = useTranslation()
  const missing = [props.user, props.group].find(
    (name) => name && !props.options.some(({ value }) => value === name)
  )
  return (
    <li className='flex flex-wrap items-center gap-2 rounded-lg border p-2 sm:border-0 sm:p-0'>
      <Combobox
        className='w-full sm:w-56'
        aria-label={t('Account group')}
        placeholder={t('Account group')}
        options={props.options}
        value={props.user || null}
        onValueChange={(name) => props.onUser(name ?? '')}
      />
      <span aria-hidden='true' className='text-muted-foreground max-sm:hidden'>
        →
      </span>
      <Combobox
        className='w-full sm:w-56'
        aria-label={t('Group used')}
        placeholder={t('Group used')}
        options={props.options}
        value={props.group || null}
        onValueChange={(name) => props.onGroup(name ?? '')}
      />
      {props.children}
      {missing && (
        <span className='text-warning text-xs'>
          {t('Not configured: {{group}}', { group: missing })}
        </span>
      )}
      <Button
        variant='ghost'
        size='icon-sm'
        className='max-sm:ms-auto'
        aria-label={t('Delete rule {{number}}', { number: props.index + 1 })}
        onClick={props.onRemove}
      >
        <Trash2 aria-hidden='true' />
      </Button>
    </li>
  )
}
