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
import { Save, Settings2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  CONSUMPTION_DISTRIBUTION_CHART_OPTIONS,
  MODEL_ANALYTICS_CHART_OPTIONS,
  TIME_GRANULARITY_OPTIONS,
  TIME_RANGE_PRESETS,
} from '@/features/dashboard/constants'
import type {
  ConsumptionDistributionChartType,
  DashboardChartPreferences,
  ModelAnalyticsChartTab,
} from '@/features/dashboard/types'
import type { TimeGranularity } from '@/lib/time'

type ChartOption<T> =
  | { days: T & number; label: string }
  | { value: T & string; label: string }
  | { value: T & string; labelKey: string }

interface ModelsChartPreferencesProps {
  preferences: DashboardChartPreferences
  onPreferencesChange: (preferences: DashboardChartPreferences) => void
}

export function ModelsChartPreferences(props: ModelsChartPreferencesProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [draft, setDraft] = useState<DashboardChartPreferences>(
    props.preferences
  )

  const handleOpenChange = (nextOpen: boolean) => {
    if (nextOpen) setDraft(props.preferences)
    setOpen(nextOpen)
  }

  const handleSave = () => {
    props.onPreferencesChange(draft)
    setOpen(false)
  }

  const selectedValue = (field: keyof DashboardChartPreferences) =>
    field === 'defaultTimeRangeDays' ? String(draft[field]) : draft[field]

  function renderPreference<K extends keyof DashboardChartPreferences>(
    field: K,
    config: {
      id: string
      label: string
      options: readonly ChartOption<DashboardChartPreferences[K]>[]
      placeholder: () => string
      parse: (value: string | null) => DashboardChartPreferences[K]
    }
  ) {
    const { id, label, options, placeholder, parse } = config
    const keyOf = (item: (typeof options)[number]) =>
      'days' in item ? item.days : item.value
    const labelOf = (item: (typeof options)[number]) =>
      t('label' in item ? item.label : item.labelKey)

    return (
      <div className='grid gap-1.5'>
        <Label htmlFor={id}>{label}</Label>
        <Select
          items={options.map((item) => ({
            value: String(keyOf(item)),
            label: labelOf(item),
          }))}
          value={selectedValue(field)}
          onValueChange={(value) =>
            setDraft((prev) => ({ ...prev, [field]: parse(value) }))
          }
        >
          <SelectTrigger id={id}>
            <SelectValue placeholder={placeholder()} />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            <SelectGroup>
              {options.map((item) => (
                <SelectItem key={keyOf(item)} value={String(keyOf(item))}>
                  {labelOf(item)}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </div>
    )
  }

  return (
    <Dialog
      open={open}
      onOpenChange={handleOpenChange}
      trigger={
        <Button variant='outline' size='sm'>
          <Settings2 className='mr-2 h-4 w-4' />
          {t('Preferences')}
        </Button>
      }
      title={t('Model Analytics Defaults')}
      description={t('Set default ranges and charts for model analytics.')}
      contentClassName='sm:max-w-md'
      contentHeight='auto'
      bodyClassName='grid gap-3'
      footer={
        <Button onClick={handleSave} type='button'>
          <Save className='mr-2 h-4 w-4' />
          {t('Save Preferences')}
        </Button>
      }
    >
      {renderPreference('defaultTimeRangeDays', {
        id: 'default-time-range',
        label: t('Default range'),
        options: TIME_RANGE_PRESETS,
        placeholder: () => t('Select default range'),
        parse: Number,
      })}
      {renderPreference('defaultTimeGranularity', {
        id: 'default-time-granularity',
        label: t('Default time granularity'),
        options: TIME_GRANULARITY_OPTIONS,
        placeholder: () => t('Select time granularity'),
        parse: (value) => value as TimeGranularity,
      })}
      {renderPreference('consumptionDistributionChart', {
        id: 'consumption-distribution-chart',
        label: t('Default consumption chart'),
        options: CONSUMPTION_DISTRIBUTION_CHART_OPTIONS,
        placeholder: () => t('Select default chart'),
        parse: (value) => value as ConsumptionDistributionChartType,
      })}
      {renderPreference('modelAnalyticsChart', {
        id: 'model-analytics-chart',
        label: t('Default model call chart'),
        options: MODEL_ANALYTICS_CHART_OPTIONS,
        placeholder: () => t('Select default chart'),
        parse: (value) => value as ModelAnalyticsChartTab,
      })}
    </Dialog>
  )
}
