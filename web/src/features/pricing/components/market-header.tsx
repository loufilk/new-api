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

export function MarketHeader(props: { modelCount: number }) {
  const { t } = useTranslation()
  return (
    <header className='flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2'>
      <h1 className='text-xl font-semibold tracking-[-0.02em] sm:text-2xl'>
        {t('Model Square')}
      </h1>
      <p
        role='img'
        aria-label={t('{{count}} models', { count: props.modelCount })}
        className='flex items-center gap-1'
      >
        {[...String(props.modelCount)].map((digit, index) => (
          <span
            // The position is the identity of a digit.
            // eslint-disable-next-line react/no-array-index-key
            key={index}
            aria-hidden
            className='bg-muted flex h-9 w-7 items-center justify-center rounded-md font-mono text-lg font-semibold tabular-nums'
          >
            {digit}
          </span>
        ))}
      </p>
    </header>
  )
}
