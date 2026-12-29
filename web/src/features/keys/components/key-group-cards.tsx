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
import { ArrowLeft, Check, Search } from 'lucide-react'
import {
  useId,
  useRef,
  useState,
  type ComponentType,
  type MouseEvent,
} from 'react'
import { useTranslation } from 'react-i18next'

import { GroupMultiplierBadge } from '@/components/group-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { GroupNoticeText } from '@/features/channel-status/group-notice'
import {
  GROUP_STATE_META,
  type GroupState,
} from '@/features/channel-status/group-state'
import { GroupStateBadge } from '@/features/channel-status/group-state-badge'
import type { CustomerGroupNotice } from '@/features/channel-status/notice'
import { GroupCatalogBadges } from '@/features/pricing/components/group-catalog-badges'
import { MarketGroupIcon } from '@/features/pricing/components/market-group-icon'
import {
  MARKET_PLATFORMS,
  type MarketPlatform,
} from '@/features/pricing/lib/market-groups'
import { useMediaQuery } from '@/hooks/use-media-query'
import { toIntlLocale } from '@/i18n/languages'
import { cn } from '@/lib/utils'

export type KeyGroupCard = {
  id: string
  label: string
  description: string
  platform: MarketPlatform
  sortOrder: number
  ratio: number | string
  badges?: string[]
  exclusive?: boolean
  icon?: string
}

export type KeyGroupStatus = {
  state: GroupState
  successRate: number | null
  notice?: CustomerGroupNotice
}

export type KeyGroupPreviewDetails = ComponentType<{ groupId: string }>

type SortOrder = 'default' | 'ascending' | 'descending'

function numericRate(group: KeyGroupCard): number | undefined {
  return typeof group.ratio === 'number' && Number.isFinite(group.ratio)
    ? group.ratio
    : undefined
}

function compareGroups(
  a: KeyGroupCard,
  b: KeyGroupCard,
  sort: SortOrder
): number {
  const byName = a.label.localeCompare(b.label) || a.id.localeCompare(b.id)
  if (sort === 'default') return a.sortOrder - b.sortOrder || byName
  const aRatio = numericRate(a)
  const bRatio = numericRate(b)
  if (aRatio === undefined || bRatio === undefined) {
    return Number(aRatio === undefined) - Number(bRatio === undefined) || byName
  }
  return (sort === 'ascending' ? aRatio - bRatio : bRatio - aRatio) || byName
}

function GroupIdentity(props: { group: KeyGroupCard; nameId?: string }) {
  return (
    <span className='flex min-w-0 items-start gap-1.5'>
      <span className='mt-0.5 inline-flex shrink-0' aria-hidden='true'>
        <MarketGroupIcon
          meta={{ icon: props.group.icon }}
          platform={props.group.platform}
          size={16}
        />
      </span>
      <span
        id={props.nameId}
        className='min-w-0 font-semibold [overflow-wrap:anywhere]'
      >
        {props.group.label}
      </span>
    </span>
  )
}

function GroupBadges(props: { group: KeyGroupCard; id?: string }) {
  const { t } = useTranslation()
  if (!props.group.exclusive && !props.group.badges?.length) return null
  return (
    <span id={props.id} className='flex min-w-0 flex-wrap items-center gap-1.5'>
      {props.group.exclusive && (
        <Badge variant='secondary' className='h-auto rounded px-1.5 py-0.5'>
          {t('Exclusive')}
        </Badge>
      )}
      <GroupCatalogBadges values={props.group.badges} />
    </span>
  )
}

const ACTIVE_PILL = 'bg-foreground text-background hover:bg-foreground/90'

const NOT_USABLE = new Set<GroupState>(['offline', 'down'])

/**
 * The group the operator recommends, or else a working one on the same
 * platform, as close in price as possible.
 */
function alternativeGroup(
  group: KeyGroupCard,
  groups: KeyGroupCard[],
  statuses: Record<string, KeyGroupStatus> | undefined
): KeyGroupCard | undefined {
  const suggested = statuses?.[group.id]?.notice?.suggest_group
  const recommended = groups.find(
    (item) => item.id !== group.id && item.id === suggested
  )
  if (recommended) return recommended
  const target = numericRate(group) ?? 0
  return groups
    .filter(
      (item) =>
        item.id !== group.id &&
        item.platform === group.platform &&
        statuses?.[item.id]?.state === 'healthy'
    )
    .sort(
      (a, b) =>
        Math.abs((numericRate(a) ?? 0) - target) -
        Math.abs((numericRate(b) ?? 0) - target)
    )[0]
}

function GroupProblem(props: {
  status: KeyGroupStatus
  alternative?: KeyGroupCard
  onChoose: (group: KeyGroupCard) => void
}) {
  const { t } = useTranslation()
  const alternative = props.alternative
  const { state, notice } = props.status
  return (
    <div
      role='status'
      className={cn(
        'space-y-2 rounded-xl p-3 text-sm',
        NOT_USABLE.has(state) ? 'bg-destructive/8' : 'bg-muted'
      )}
    >
      {notice && <GroupNoticeText notice={notice} />}
      {state === 'offline' && (
        <p>
          {t(
            'This group has no working channel, so a key using it cannot make any call.'
          )}
        </p>
      )}
      {state === 'down' && (
        <p>
          {t(
            'Most requests to this group have failed in the last few hours. You can still pick it, but expect errors.'
          )}
        </p>
      )}
      {alternative && (
        <Button
          type='button'
          size='sm'
          variant='outline'
          className='h-auto min-h-8 rounded-full px-3 whitespace-normal'
          onClick={() => props.onChoose(alternative)}
        >
          {t('Look at {{group}} instead', { group: alternative.label })}
        </Button>
      )}
    </div>
  )
}

export function KeyGroupCards(props: {
  groups: KeyGroupCard[]
  /** Chosen group IDs, in the order they were added. */
  selected: readonly string[]
  /** With `multiple`, reports the group to add or remove. */
  onChange: (id: string) => void
  multiple?: boolean
  /** No further group can be added. */
  full?: boolean
  disabled?: boolean
  previewDetails?: KeyGroupPreviewDetails
  statuses?: Record<string, KeyGroupStatus>
}) {
  const { t, i18n } = useTranslation()
  const id = useId()
  const [platform, setPlatform] = useState<MarketPlatform | ''>('')
  const [search, setSearch] = useState('')
  const [sort, setSort] = useState<SortOrder>('default')
  // Preview can read analytics but never selects a billing group or writes a Key.
  const [previewId, setPreviewId] = useState<string>()
  const isNarrow = useMediaQuery('(max-width: 1023px)')
  const inspectorTitle = useRef<HTMLHeadingElement>(null)
  const returnFocus = useRef<HTMLButtonElement>(null)
  const preview = props.groups.find((group) => group.id === previewId)
  const selectedLabels = props.selected.flatMap(
    (value) => props.groups.find((group) => group.id === value)?.label ?? []
  )
  const previewSelected = !!preview && props.selected.includes(preview.id)
  const counts = new Map<MarketPlatform, number>()
  for (const group of props.groups) {
    counts.set(group.platform, (counts.get(group.platform) ?? 0) + 1)
  }
  const platforms = (Object.keys(MARKET_PLATFORMS) as MarketPlatform[]).filter(
    (item) => counts.has(item)
  )
  const platformName = (value: MarketPlatform): string =>
    value === 'other' ? t('Other') : MARKET_PLATFORMS[value]
  const filter = search.trim().toLocaleLowerCase()
  const matches = props.groups
    .filter(
      (group) =>
        (!platform || platform === group.platform) &&
        [
          group.id,
          group.label,
          group.description,
          group.platform,
          platformName(group.platform),
        ].some((part) => part.toLocaleLowerCase().includes(filter))
    )
    .sort((a, b) => compareGroups(a, b, sort))
  const PreviewDetails = props.previewDetails
  const percent = new Intl.NumberFormat(
    toIntlLocale(i18n.resolvedLanguage || i18n.language),
    { style: 'percent', maximumFractionDigits: 1 }
  )
  const previewStatus = preview ? props.statuses?.[preview.id] : undefined
  const previewState = previewStatus?.state
  const previewAlternative =
    preview &&
    previewStatus &&
    (NOT_USABLE.has(previewStatus.state) ||
      previewStatus.notice?.level === 'down' ||
      previewStatus.notice?.suggest_group)
      ? alternativeGroup(preview, props.groups, props.statuses)
      : undefined
  const ratio = preview ? numericRate(preview) : undefined

  let selectLabel = t('Use this group')
  if (props.multiple) {
    selectLabel = previewSelected ? t('Remove this group') : t('Add this group')
  }

  function openPreview(
    event: MouseEvent<HTMLButtonElement>,
    group: KeyGroupCard
  ) {
    returnFocus.current = event.currentTarget
    setPreviewId(group.id)
    if (isNarrow) requestAnimationFrame(() => inspectorTitle.current?.focus())
  }

  function backToGroups() {
    setPreviewId(undefined)
    requestAnimationFrame(() => returnFocus.current?.focus())
  }

  return (
    <fieldset className='min-w-0' disabled={props.disabled}>
      <legend className='pb-2 text-sm font-semibold'>
        {props.multiple ? t('Choose groups') : t('Primary group')}
      </legend>
      {selectedLabels.length > 0 && (
        <p
          role='status'
          className='text-primary mb-2 flex min-w-0 items-start gap-1.5 text-xs font-medium'
        >
          <Check className='size-3.5 shrink-0' aria-hidden />
          <span className='min-w-0 [overflow-wrap:anywhere]'>
            {t('Selected: {{group}}', { group: selectedLabels.join(' · ') })}
          </span>
        </p>
      )}

      <div className='grid min-w-0 gap-3 lg:grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)]'>
        <div
          role='group'
          aria-label={t('Platform')}
          className={cn(
            'flex min-w-0 flex-wrap items-center gap-1.5 lg:col-span-2',
            preview && 'hidden lg:flex'
          )}
        >
          <Button
            type='button'
            variant='secondary'
            size='sm'
            className={cn('rounded-full px-3', !platform && ACTIVE_PILL)}
            aria-pressed={!platform}
            aria-label={`${t('All')} ${props.groups.length}`}
            onClick={() => setPlatform('')}
          >
            {t('All')}{' '}
            <span className='tabular-nums opacity-60'>
              {props.groups.length}
            </span>
          </Button>
          {platforms.map((item) => (
            <Button
              key={item}
              type='button'
              variant='secondary'
              size='sm'
              className={cn(
                'rounded-full px-3',
                platform === item && ACTIVE_PILL
              )}
              aria-pressed={platform === item}
              aria-label={`${platformName(item)} ${counts.get(item)}`}
              onClick={() => setPlatform(item)}
            >
              <span className='inline-flex min-w-0 items-center gap-1.5'>
                <span className='inline-flex shrink-0' aria-hidden='true'>
                  <MarketGroupIcon platform={item} size={14} />
                </span>
                {platformName(item)}
              </span>
              <span className='tabular-nums opacity-60'>
                {counts.get(item)}
              </span>
            </Button>
          ))}
        </div>

        <div
          className={cn('min-w-0 space-y-2.5', preview && 'hidden lg:block')}
        >
          <div className='flex flex-wrap items-center gap-2'>
            <div className='relative min-w-36 flex-1'>
              <Search
                className='text-muted-foreground pointer-events-none absolute top-1/2 left-2 size-4 -translate-y-1/2'
                aria-hidden
              />
              <Input
                className='pl-8'
                aria-label={t('Search by group name, description, or platform')}
                placeholder={t(
                  'Search by group name, description, or platform'
                )}
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter') event.preventDefault()
                }}
              />
            </div>
            <NativeSelect
              className='max-w-full'
              size='sm'
              aria-label={t('Sort groups')}
              value={sort}
              onChange={(event) => {
                const value = event.target.value
                setSort(
                  value === 'ascending' || value === 'descending'
                    ? value
                    : 'default'
                )
              }}
            >
              <NativeSelectOption value='default'>
                {t('Default')}
              </NativeSelectOption>
              <NativeSelectOption value='ascending'>
                {t('Multiplier: Low to High')}
              </NativeSelectOption>
              <NativeSelectOption value='descending'>
                {t('Multiplier: High to Low')}
              </NativeSelectOption>
            </NativeSelect>
          </div>
          <div
            role='group'
            aria-label={t('Groups')}
            className='divide-border/70 grid min-w-0 divide-y rounded-2xl border lg:max-h-[clamp(14rem,42dvh,30rem)] lg:overflow-y-auto lg:overscroll-contain'
          >
            {matches.map((group) => {
              const cardId = `${id}-${encodeURIComponent(group.id)}`
              const rate = numericRate(group)
              const descriptions = [`${cardId}-desc`]
              const status = props.statuses?.[group.id]
              if (rate !== undefined) descriptions.push(`${cardId}-rate`)
              if (status) descriptions.push(`${cardId}-status`)
              if (status?.notice) descriptions.push(`${cardId}-notice`)
              if (group.exclusive || group.badges?.length) {
                descriptions.push(`${cardId}-badges`)
              }
              return (
                <Button
                  key={group.id}
                  type='button'
                  variant='ghost'
                  aria-labelledby={`${cardId}-name`}
                  aria-describedby={descriptions.join(' ')}
                  aria-pressed={preview?.id === group.id}
                  className={cn(
                    'h-auto min-h-11 w-full min-w-0 justify-between gap-3 rounded-none border-0 px-3.5 py-3 text-start whitespace-normal focus-visible:ring-inset',
                    preview?.id === group.id &&
                      'bg-primary/8 hover:bg-primary/8',
                    status?.state === 'offline' && 'text-muted-foreground'
                  )}
                  onClick={(event) => openPreview(event, group)}
                >
                  <span className='min-w-0 space-y-1'>
                    <GroupIdentity group={group} nameId={`${cardId}-name`} />
                    <span
                      id={`${cardId}-desc`}
                      className='text-muted-foreground block min-w-0 text-xs font-normal [overflow-wrap:anywhere]'
                    >
                      {group.description}
                    </span>
                    {status?.notice && (
                      <GroupNoticeText
                        id={`${cardId}-notice`}
                        notice={status.notice}
                        className='text-xs'
                      />
                    )}
                    <GroupBadges group={group} id={`${cardId}-badges`} />
                  </span>
                  <span className='flex shrink-0 items-center gap-2.5'>
                    {status && (
                      <span
                        id={`${cardId}-status`}
                        className={cn(
                          'flex items-center gap-1.5 text-xs font-medium tabular-nums',
                          GROUP_STATE_META[status.state].text
                        )}
                      >
                        <span
                          aria-hidden
                          className={cn(
                            'size-2 rounded-full',
                            GROUP_STATE_META[status.state].dot
                          )}
                        />
                        {status.state === 'healthy' &&
                        status.successRate != null
                          ? percent.format(status.successRate / 100)
                          : t(GROUP_STATE_META[status.state].label)}
                      </span>
                    )}
                    {rate !== undefined && (
                      <span id={`${cardId}-rate`}>
                        <GroupMultiplierBadge
                          ratio={rate}
                          label={`${rate}×`}
                          className='text-xs'
                        />
                      </span>
                    )}
                    {props.selected.includes(group.id) && (
                      <Check
                        className='text-primary size-4 shrink-0'
                        aria-hidden
                      />
                    )}
                  </span>
                </Button>
              )
            })}
            {matches.length === 0 && (
              <p className='text-muted-foreground p-3 text-center text-sm'>
                {t('No group found.')}
              </p>
            )}
          </div>
        </div>

        <section
          aria-labelledby={`${id}-preview-heading`}
          className={cn(
            'bg-muted/50 min-w-0 space-y-3 self-start rounded-2xl p-4',
            !preview && 'hidden lg:block'
          )}
        >
          {!!preview && (
            <Button
              type='button'
              size='sm'
              variant='ghost'
              className='px-0 lg:hidden'
              onClick={backToGroups}
            >
              <ArrowLeft aria-hidden className='size-4' />
              {t('Back to group list')}
            </Button>
          )}
          <h3
            id={`${id}-preview-heading`}
            ref={inspectorTitle}
            tabIndex={-1}
            className='text-sm font-semibold'
          >
            {t('Group preview')}
          </h3>
          {preview ? (
            <>
              <GroupIdentity group={preview} />
              <GroupBadges group={preview} />
              {preview.description && (
                <p className='text-muted-foreground text-xs [overflow-wrap:anywhere]'>
                  {preview.description}
                </p>
              )}
              {ratio !== undefined && (
                <div className='flex flex-wrap items-center gap-2 text-xs'>
                  {t('Effective rate')}
                  <GroupMultiplierBadge ratio={ratio} label={`${ratio}×`} />
                </div>
              )}
              {previewState && <GroupStateBadge state={previewState} />}
              {previewStatus &&
                (NOT_USABLE.has(previewStatus.state) ||
                  previewStatus.notice) && (
                  <GroupProblem
                    status={previewStatus}
                    alternative={previewAlternative}
                    onChoose={(group) => setPreviewId(group.id)}
                  />
                )}
              <Button
                type='button'
                className='h-auto min-h-9 w-full rounded-xl whitespace-normal'
                variant={
                  props.multiple && previewSelected ? 'outline' : 'default'
                }
                disabled={
                  previewSelected
                    ? !props.multiple
                    : previewState === 'offline' || props.full
                }
                onClick={() => props.onChange(preview.id)}
              >
                {selectLabel}
              </Button>
              {props.multiple && props.full && !previewSelected && (
                <p className='text-muted-foreground text-xs'>
                  {t('A key can use at most {{max}} groups', {
                    max: props.selected.length,
                  })}
                </p>
              )}
              {PreviewDetails && <PreviewDetails groupId={preview.id} />}
            </>
          ) : (
            <p className='text-muted-foreground text-xs'>
              {t('Select a group to preview its details.')}
            </p>
          )}
        </section>
      </div>
    </fieldset>
  )
}
