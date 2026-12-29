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
import { X } from 'lucide-react'
import { useId, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { GroupMultiplierBadge } from '@/components/group-badge'
import { LoadingState } from '@/components/loading-state'
import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { MarketGroupIcon } from '@/features/pricing/components/market-group-icon'

import {
  chooseLowestRates,
  toggleGroup,
  updateGroupRoute,
  type GroupCatalogue,
  type GroupRouteDraft,
  type MultiGroupDraft,
  type SharedModel,
} from '../lib/multi-group'
import type { KeyGroupCard } from './key-group-cards'

function GroupRouteRow(props: {
  route: GroupRouteDraft
  group?: KeyGroupCard
  models?: readonly string[]
  disabled?: boolean
  onChange: (route: GroupRouteDraft) => void
  onRemove: () => void
}) {
  const { t } = useTranslation()
  const { route, group } = props
  const label = group?.label ?? route.group
  const offered = new Set(props.models)
  const options = [
    ...(props.models ?? []).map((model) => ({ label: model, value: model })),
    ...route.models
      .filter((model) => !offered.has(model))
      .map((model) => ({
        label: model,
        value: model,
        hint: props.models && t('Unavailable for current routing scope'),
      })),
  ]
  return (
    <li className='space-y-2 px-3.5 py-3'>
      <div className='flex flex-wrap items-center gap-2'>
        <span className='flex min-w-0 flex-1 items-center gap-1.5 text-sm font-semibold'>
          {group && (
            <span className='inline-flex shrink-0' aria-hidden='true'>
              <MarketGroupIcon
                meta={{ icon: group.icon }}
                platform={group.platform}
                size={16}
              />
            </span>
          )}
          <span className='min-w-0 [overflow-wrap:anywhere]'>{label}</span>
          {typeof group?.ratio === 'number' && (
            <GroupMultiplierBadge
              ratio={group.ratio}
              label={`${group.ratio}×`}
              className='text-xs'
            />
          )}
        </span>
        <div className='order-last basis-full sm:order-none sm:basis-auto'>
          <NativeSelect
            size='sm'
            aria-label={t('Models from {{group}}', { group: label })}
            value={route.all ? 'all' : 'some'}
            disabled={props.disabled}
            onChange={(event) =>
              props.onChange({ ...route, all: event.target.value === 'all' })
            }
          >
            <NativeSelectOption value='all'>
              {t('All models')}
            </NativeSelectOption>
            <NativeSelectOption value='some'>
              {t('Only chosen models')}
            </NativeSelectOption>
          </NativeSelect>
        </div>
        <Button
          type='button'
          variant='ghost'
          size='icon-sm'
          aria-label={t('Remove {{group}}', { group: label })}
          disabled={props.disabled}
          onClick={props.onRemove}
        >
          <X aria-hidden />
        </Button>
      </div>
      {!group && (
        <p className='text-destructive text-xs'>
          {t('This group is unavailable. Remove it to save changes.')}
        </p>
      )}
      {!route.all && (
        <MultiSelect
          aria-label={t('Chosen models from {{group}}', { group: label })}
          options={options}
          selected={route.models}
          onChange={(models) => props.onChange({ ...route, models })}
          placeholder={t('Select models')}
          maxVisibleChips={12}
          disabled={props.disabled}
        />
      )}
    </li>
  )
}

function SharedModels(props: {
  shared: readonly SharedModel[]
  groups: ReadonlyMap<string, KeyGroupCard>
  disabled?: boolean
  onChoose: (model: string, group: string) => void
  onLowestRates: () => void
}) {
  const { t } = useTranslation()
  const headingId = useId()
  const optionLabel = (id: string): string => {
    const group = props.groups.get(id)
    if (!group) return id
    return typeof group.ratio === 'number'
      ? `${group.label} · ${group.ratio}×`
      : group.label
  }
  return (
    <section aria-labelledby={headingId} className='space-y-2 border-t p-3.5'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h4 id={headingId} className='text-sm font-semibold'>
          {t('Models offered by more than one group')}{' '}
          <span className='text-muted-foreground tabular-nums'>
            {props.shared.length}
          </span>
        </h4>
        <Button
          type='button'
          size='sm'
          variant='outline'
          className='h-auto min-h-8 whitespace-normal'
          disabled={props.disabled}
          onClick={props.onLowestRates}
        >
          {t('Use the lowest rate for all')}
        </Button>
      </div>
      <p className='text-muted-foreground text-xs'>
        {t(
          'Each of these models uses only the group you choose here, at that group’s rate. It never switches to another group by itself. To use one model at two rates, create a second key.'
        )}
      </p>
      <ul className='divide-border/70 max-h-72 divide-y overflow-y-auto overscroll-contain rounded-xl border'>
        {props.shared.map(({ model, owner, groups }) => (
          <li
            key={model}
            className='flex flex-wrap items-center justify-between gap-2 px-3 py-2'
          >
            <span className='min-w-0 flex-1 basis-40 font-mono text-xs [overflow-wrap:anywhere]'>
              {model}
            </span>
            <NativeSelect
              size='sm'
              className='max-w-full'
              aria-label={t('Group for {{model}}', { model })}
              value={owner}
              disabled={props.disabled}
              onChange={(event) => props.onChoose(model, event.target.value)}
            >
              {groups.map((group) => (
                <NativeSelectOption key={group} value={group}>
                  {optionLabel(group)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </li>
        ))}
      </ul>
    </section>
  )
}

/** Which models a key takes from each of its groups, without price overlaps. */
export function KeyGroupRoutes(props: {
  draft: MultiGroupDraft
  groups: readonly KeyGroupCard[]
  catalogue: GroupCatalogue
  shared: readonly SharedModel[]
  loading: boolean
  failed: boolean
  disabled?: boolean
  onChange: (draft: MultiGroupDraft) => void
  onRetry: () => void
}) {
  const { t } = useTranslation()
  const { draft } = props
  const groups = new Map(props.groups.map((group) => [group.id, group]))
  const rates = new Map(
    props.groups.flatMap(({ id, ratio }) =>
      typeof ratio === 'number' ? [[id, ratio] as const] : []
    )
  )

  let overlap: ReactNode = null
  if (props.failed) {
    overlap = (
      <div
        role='alert'
        className='flex flex-wrap items-center justify-between gap-2 border-t p-3.5 text-xs'
      >
        <p>{t('Could not load the models of these groups.')}</p>
        <Button
          type='button'
          size='xs'
          variant='outline'
          onClick={props.onRetry}
        >
          {t('Retry')}
        </Button>
      </div>
    )
  } else if (props.loading) {
    overlap = (
      <div className='border-t p-3.5'>
        <LoadingState inline size='sm' message={t('Loading...')} />
      </div>
    )
  } else if (props.shared.length > 0) {
    overlap = (
      <SharedModels
        shared={props.shared}
        groups={groups}
        disabled={props.disabled}
        onChoose={(model, group) =>
          props.onChange({
            ...draft,
            owners: new Map(draft.owners).set(model, group),
          })
        }
        onLowestRates={() =>
          props.onChange(chooseLowestRates(draft, props.shared, rates))
        }
      />
    )
  }

  return (
    <div className='min-w-0 rounded-2xl border'>
      {draft.routes.length < 2 && (
        <p className='text-muted-foreground px-3.5 py-3 text-xs' role='status'>
          {t('Add at least two groups from the list above.')}
        </p>
      )}
      {draft.routes.length > 0 && (
        <ol
          aria-label={t('Groups of this key')}
          className='divide-border/70 divide-y'
        >
          {draft.routes.map((route) => (
            <GroupRouteRow
              key={route.group}
              route={route}
              group={groups.get(route.group)}
              models={props.catalogue.get(route.group)}
              disabled={props.disabled}
              onChange={(next) => props.onChange(updateGroupRoute(draft, next))}
              onRemove={() => props.onChange(toggleGroup(draft, route.group))}
            />
          ))}
        </ol>
      )}
      {overlap}
      {draft.routes.length > 1 && (
        <p className='text-muted-foreground border-t px-3.5 py-3 text-xs'>
          {t(
            'If these groups later share a new model, the group added first answers it until you choose here.'
          )}
        </p>
      )}
    </div>
  )
}
