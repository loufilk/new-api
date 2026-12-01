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
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StudioPageHeader } from '../components/page-header'
import { HomeAnnouncement } from '../home/components/announcement'
import { ContinueCreating } from '../home/components/continue-creating'
import { QuickStart } from '../home/components/quick-start'
import { RecommendedTemplates } from '../home/components/recommended-templates'

/** Quick entry only: it never generates and never shows progress. */
export function StudioHomePage() {
  const { t } = useTranslation()
  const [text, setText] = useState('')
  const inputId = useId()
  const focusInput = () =>
    document.querySelector<HTMLElement>(`#${CSS.escape(inputId)}`)?.focus()

  return (
    <div className='mx-auto flex w-full max-w-5xl min-w-0 flex-col gap-5 p-3 sm:p-6'>
      <StudioPageHeader section='home' title={t('Studio home')} />
      <HomeAnnouncement />
      <QuickStart text={text} onTextChange={setText} inputId={inputId} />
      <ContinueCreating
        onUseExample={(prompt) => {
          setText(prompt)
          focusInput()
        }}
        onStartCreating={focusInput}
      />
      <RecommendedTemplates />
    </div>
  )
}
