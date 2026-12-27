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
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { cn } from '@/lib/utils'

import { useSampleKey } from '../lib/sample-key'

export function ApiCodeBlock({
  code,
  label,
  className,
}: {
  code: string
  label: string
  className?: string
}) {
  const { t } = useTranslation()
  const sampleKey = useSampleKey()
  const shown = sampleKey.show(code)

  return (
    <div
      className={cn(
        'bg-card shadow-surface overflow-hidden rounded-2xl',
        className
      )}
    >
      <div className='border-border/60 flex items-center justify-between border-b px-4 py-2'>
        <span className='text-muted-foreground text-xs font-medium'>
          {label}
        </span>
        <CopyButton
          value={sampleKey.reveal(shown)}
          size='sm'
          className='h-8 px-2.5 text-xs'
          aria-label={t('Copy code')}
        >
          {t('Copy')}
        </CopyButton>
      </div>
      <pre className='max-h-[28rem] overflow-auto p-4 text-[13px] leading-6'>
        <code>{shown}</code>
      </pre>
    </div>
  )
}
