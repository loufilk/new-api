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
import { useId, useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { SettingsPageProvider } from './settings-page-context'

type SettingsSubsectionProps = {
  titleKey: string
  children: ReactNode
}

/**
 * A second group of settings on the same page. It has its own title row, and
 * the Save button of the form inside lands there instead of in the page header.
 */
export function SettingsSubsection(props: SettingsSubsectionProps) {
  const { t } = useTranslation()
  const titleId = useId()
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  const [titleStatus, setTitleStatus] = useState<HTMLSpanElement | null>(null)

  return (
    <section
      aria-labelledby={titleId}
      className='mt-4 flex flex-col gap-4 border-t pt-6'
    >
      <div className='flex min-h-8 flex-wrap items-center justify-between gap-2'>
        <h2
          id={titleId}
          className='inline-flex min-w-0 items-center gap-2 text-base font-semibold'
        >
          {t(props.titleKey)}
          <span ref={setTitleStatus} className='inline-flex shrink-0' />
        </h2>
        <div
          ref={setActions}
          className='flex flex-wrap items-center justify-end gap-2'
        />
      </div>
      <SettingsPageProvider
        actionsContainer={actions}
        titleStatusContainer={titleStatus}
      >
        {props.children}
      </SettingsPageProvider>
    </section>
  )
}

type StableDefaultsProps<T> = {
  values: T
  children: (values: T) => ReactNode
}

/**
 * Forms reset when their defaults object changes. Passing the same object
 * while its content is unchanged keeps unsaved edits in one form when another
 * form on the page is saved.
 */
export function StableDefaults<T>(props: StableDefaultsProps<T>) {
  const serialized = JSON.stringify(props.values)
  const values = useMemo(() => JSON.parse(serialized) as T, [serialized])
  return props.children(values)
}
