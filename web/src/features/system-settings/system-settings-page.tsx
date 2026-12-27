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
import { getRouteApi, useNavigate } from '@tanstack/react-router'
import {
  lazy,
  Suspense,
  useRef,
  useState,
  type ComponentType,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'

import { LoadingState } from '@/components/loading-state'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { SettingsPageFrame } from './components/settings-page'
import {
  SettingsPageProvider,
  useSettingsActionsContainer,
} from './components/settings-page-context'
import { SettingsRevealProvider } from './components/settings-save'
import { useSettingTarget } from './components/use-setting-target'
import { findSettingsPage, type SettingsPage } from './pages'

const route = getRouteApi('/_authenticated/system-settings/$area/$section')

const AREAS: Record<string, ComponentType<{ section: string }>> = {
  auth: lazy(() => import('./auth').then((m) => ({ default: m.AuthSettings }))),
  billing: lazy(() =>
    import('./billing').then((m) => ({ default: m.BillingSettings }))
  ),
  content: lazy(() =>
    import('./content').then((m) => ({ default: m.ContentSettings }))
  ),
  models: lazy(() =>
    import('./models').then((m) => ({ default: m.ModelSettings }))
  ),
  operations: lazy(() =>
    import('./operations').then((m) => ({ default: m.OperationsSettings }))
  ),
  'request-policies': lazy(() =>
    import('./request-policies').then((m) => ({ default: m.RequestPolicies }))
  ),
  security: lazy(() =>
    import('./security').then((m) => ({ default: m.SecuritySettings }))
  ),
  site: lazy(() => import('./site').then((m) => ({ default: m.SiteSettings }))),
}

function keepsForms(from: string, to: string) {
  const page = findSettingsPage(from)
  return page !== undefined && page === findSettingsPage(to)
}

export function SystemSettingsPage() {
  const { area, section } = route.useParams()
  const address = `${area}/${section}`
  const page = findSettingsPage(address)
  if (!page) return null
  return <SettingsTabs key={page.id} page={page} active={address} />
}

function SettingsTabs(props: { page: SettingsPage; active: string }) {
  const { page, active } = props
  const { t } = useTranslation()
  const navigate = useNavigate()
  // An opened tab stays mounted, so its unsaved edits survive a look at
  // another tab and one Save covers the whole page.
  const [opened, setOpened] = useState([active])
  if (!opened.includes(active)) setOpened([...opened, active])

  const open = async (address: string) => {
    const [area, section] = address.split('/')
    await navigate({
      to: '/system-settings/$area/$section',
      params: { area, section },
    })
  }

  return (
    <SettingsPageFrame title={t(page.titleKey)} keepsForms={keepsForms}>
      <Tabs
        value={active}
        onValueChange={(address: string) => void open(address)}
        className='min-h-0 flex-1 gap-5'
      >
        {page.blocks.length > 1 && (
          <TabsList className='max-w-full flex-wrap justify-start group-data-horizontal/tabs:h-auto'>
            {page.blocks.map((block) => (
              <TabsTrigger key={block.address} value={block.address}>
                {t(block.titleKey)}
              </TabsTrigger>
            ))}
          </TabsList>
        )}
        {page.blocks
          .filter((block) => opened.includes(block.address))
          .map((block) => (
            <TabsContent
              key={block.address}
              value={block.address}
              keepMounted
              className='flex min-w-0 flex-col gap-4 data-hidden:hidden'
            >
              <SettingsBlock
                address={block.address}
                active={block.address === active}
                onReveal={() => open(block.address)}
              />
            </TabsContent>
          ))}
      </Tabs>
    </SettingsPageFrame>
  )
}

function SettingsBlock(props: {
  address: string
  active: boolean
  onReveal: () => Promise<void>
}) {
  const [area, section] = props.address.split('/')
  const Area = AREAS[area]
  const contentRef = useRef<HTMLDivElement>(null)
  useSettingTarget(contentRef, props.active)

  const reveal = async () => {
    await props.onReveal()
    contentRef.current
      ?.querySelector<HTMLElement>('[aria-invalid="true"]')
      ?.focus()
  }

  return (
    <SettingsRevealProvider onReveal={() => void reveal()}>
      <HeaderActions active={props.active}>
        <div ref={contentRef} className='flex min-w-0 flex-col gap-4'>
          <Suspense fallback={<LoadingState />}>
            <Area section={section} />
          </Suspense>
        </div>
      </HeaderActions>
    </SettingsRevealProvider>
  )
}

/** Only the open tab puts its buttons in the page header. */
function HeaderActions(props: { active: boolean; children: ReactNode }) {
  const container = useSettingsActionsContainer()
  return (
    <SettingsPageProvider actionsContainer={props.active ? container : null}>
      {props.children}
    </SettingsPageProvider>
  )
}
