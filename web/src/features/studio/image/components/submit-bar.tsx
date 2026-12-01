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
import { Sparkles } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { StudioCostLabel } from '../../components/cost-label'

type SubmitBarProps = {
  /** Display price, or null when the model is billed by usage. */
  cost: string | null
  onSubmit: () => void
  /** Inputs are being prepared (mask, enlarged picture). */
  preparing?: boolean
}

/** Estimated cost, shown before generating, next to the Generate button. */
export function SubmitBar(props: SubmitBarProps) {
  const { t } = useTranslation()
  return (
    <div className='flex flex-wrap items-center justify-end gap-3 border-t pt-4'>
      <StudioCostLabel
        cost={props.cost}
        className='text-muted-foreground text-sm'
        tourStep='cost'
      />
      <Button type='button' disabled={props.preparing} onClick={props.onSubmit}>
        <Sparkles aria-hidden='true' />
        {t('Generate')}
      </Button>
    </div>
  )
}
