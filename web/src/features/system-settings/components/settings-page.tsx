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
import { useState, type ReactNode } from 'react'

import { SectionPageLayout } from '@/components/layout'

import { SettingsPageProvider } from './settings-page-context'
import { SettingsSaveProvider } from './settings-save'

type SettingsPageFrameProps = {
  title: ReactNode
  /** Whether forms stay open, and keep their edits, between two addresses. */
  keepsForms?: (from: string, to: string) => boolean
  children: ReactNode
}

export function SettingsPageFrame(props: SettingsPageFrameProps) {
  const [actionsContainer, setActionsContainer] =
    useState<HTMLDivElement | null>(null)

  return (
    <SettingsPageProvider actionsContainer={actionsContainer}>
      <SectionPageLayout>
        <SectionPageLayout.Title>{props.title}</SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          <div
            ref={setActionsContainer}
            className='flex flex-wrap items-center justify-end gap-2'
          />
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <SettingsSaveProvider keepsForms={props.keepsForms}>
            <div className='flex h-full min-h-0 w-full flex-col gap-4'>
              {props.children}
            </div>
          </SettingsSaveProvider>
        </SectionPageLayout.Content>
      </SectionPageLayout>
    </SettingsPageProvider>
  )
}
