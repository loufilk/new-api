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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { checkIsActive } from '@/components/layout/lib/url-utils'
import { chuanapiSidebarNavigationExtension } from '@/extensions/chuanapi/navigation'
import { invalidateModelPricing } from '@/features/model-pricing/api'
import {
  parseSidebarModulesAdmin,
  serializeSidebarModulesAdmin,
} from '@/features/system-settings/maintenance/config'
import {
  MODEL_PRICING_ISSUES_QUERY_KEY,
  type ModelPricingIssue,
} from '@/features/system-settings/models/pricing-issues'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { useSidebarConfig } from '../use-sidebar-config'
import { useSidebarData } from '../use-sidebar-data'
import { useSidebarView } from '../use-sidebar-view'

beforeEach(() => {
  vi.stubGlobal('localStorage', {
    getItem: () => null,
    setItem: () => undefined,
    removeItem: () => undefined,
  })
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  useAuthStore.getState().auth.reset()
})

function agentSidebarWrapper(props: { children: ReactNode }) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(['status'], {})
  return (
    <QueryClientProvider client={client}>{props.children}</QueryClientProvider>
  )
}

it.each([
  ['/dashboard/models', '/dashboard/models'],
  ['/dashboard/flow', '/dashboard/models'],
  ['/dashboard/users', '/dashboard/models'],
  ['/dashboard/overview', '/dashboard/overview'],
  ['/model-management/vendors', '/model-management/metadata'],
  ['/model-management/deployments', '/model-management/metadata'],
])('%s highlights exactly one sidebar entry', (href, expected) => {
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'operator',
    role: ROLE.SUPER_ADMIN,
  })
  const view = renderHook(() => useSidebarData(), {
    wrapper: agentSidebarWrapper,
  })
  const active = view.result.current.navGroups
    .flatMap((group) => group.items)
    .filter((item) => checkIsActive(href, item))
  expect(active.map((item) => 'url' in item && item.url)).toEqual([expected])
})

it('root uses one agent management entry while only agents see the sales workspace', () => {
  for (const role of [ROLE.SUPER_ADMIN, ROLE.ADMIN, ROLE.USER]) {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'operator',
      role,
      permissions: { agent_history: role !== ROLE.USER },
    })
    const view = renderHook(() => useSidebarData(), {
      wrapper: agentSidebarWrapper,
    })
    expect(
      view.result.current.navGroups.find((group) => group.id === 'agent')
    ).toBeUndefined()
    const adminGroup = view.result.current.navGroups.find(
      (group) => group.id === 'admin'
    )
    expect(
      adminGroup?.items.filter(
        (item) => 'url' in item && item.url === '/agent-platform/finance'
      )
    ).toHaveLength(1)
    view.unmount()
  }
  useAuthStore.getState().auth.setUser({
    id: 2,
    username: 'agent',
    role: ROLE.USER,
    permissions: { agent_history: true },
  })
  const view = renderHook(() => useSidebarData(), {
    wrapper: agentSidebarWrapper,
  })
  expect(
    view.result.current.navGroups.find((group) => group.id === 'agent')?.items
  ).toHaveLength(3)
})

function sidebarFor(
  admin?: object,
  user?: object,
  canConfigure = true,
  capabilities?: {
    customer_invoice_center_visible: boolean
    account_pool_enabled: boolean
  }
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(['status'], {
    SidebarModulesAdmin: admin ? JSON.stringify(admin) : '',
    ...capabilities,
  })
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'alice',
    role: 1,
    permissions: { sidebar_settings: canConfigure },
    sidebar_modules: user ? JSON.stringify(user) : '',
  })
  function Wrapper(props: { children: ReactNode }) {
    return (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    )
  }
  const result = renderHook(
    () => {
      const data = useSidebarData()
      // The unbranded core does not register the supplier extension in this suite.
      const sidebar = capabilities
        ? chuanapiSidebarNavigationExtension.apply(data, {
            isAuthenticated: true,
            user: useAuthStore.getState().auth.user,
          })
        : data
      return useSidebarConfig(sidebar.navGroups)
    },
    { wrapper: Wrapper }
  )
  return result
}

describe('security sidebar visibility', () => {
  it('old configurations show one Account entry for Profile and Security and keep API Keys', () => {
    const { result } = sidebarFor(
      { personal: { enabled: true, personal: true, topup: true } },
      { personal: { enabled: true, personal: true } }
    )
    expect(
      result.current
        .find((group) => group.id === 'personal')
        ?.items.flatMap((item) => ('url' in item ? [item.url] : []))
    ).toEqual(['/wallet', '/affiliate', '/support', '/profile'])
    expect(
      result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'API Keys')
    ).toBe(true)
  })
  it.each([
    [{ personal: { enabled: true, security: false } }, undefined],
    [{ personal: { enabled: false } }, { personal: { security: true } }],
    [undefined, { personal: { enabled: true, security: false } }],
    [undefined, { personal: { enabled: false } }],
  ])(
    'admin or user disablement never leads to Security & Access (%j, %j)',
    (admin, user) => {
      const { result } = sidebarFor(admin, user)
      expect(
        result.current
          .flatMap((group) => group.items)
          .some((item) => 'url' in item && item.url === '/security')
      ).toBe(false)
    }
  )
  it('users without sidebar configuration permission retain the admin view', () => {
    const { result } = sidebarFor(
      undefined,
      { personal: { personal: false, security: false } },
      false
    )
    expect(
      result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'Account')
    ).toBe(true)
  })
})

describe('DIY sidebar entries respect their existing parent section', () => {
  const capabilities = {
    customer_invoice_center_visible: true,
    account_pool_enabled: true,
  }
  const personalLinks = [
    '/wallet',
    '/invoice',
    '/support',
    '/affiliate',
    '/account-pool',
    '/partner-applications',
  ]
  it.each([
    [
      { personal: { enabled: false }, admin: { enabled: false } },
      { personal: { enabled: true } },
    ],
    [undefined, { personal: { enabled: false }, admin: { enabled: false } }],
  ])(
    'hides the entire section, including extension links, but not unrelated groups',
    (admin, user) => {
      const { result } = sidebarFor(admin, user, true, capabilities)
      expect(result.current.some((group) => group.id === 'personal')).toBe(
        false
      )
      expect(result.current.some((group) => group.id === 'admin')).toBe(false)
      expect(result.current.some((group) => group.id === 'chat')).toBe(true)
    }
  )

  it.each([
    [undefined, undefined, true],
    [{ personal: { enabled: true, security: false } }, undefined, true],
    [undefined, { personal: { enabled: false } }, false],
  ])(
    'keeps default-visible or capability-approved links when their section remains visible',
    (admin, user, canConfigure) => {
      const { result } = sidebarFor(admin, user, canConfigure, capabilities)
      const urls = result.current
        .find((group) => group.id === 'personal')
        ?.items.map((item) => item.url)
      expect(urls).toEqual(expect.arrayContaining(personalLinks))
    }
  )

  it('does not bypass invoice, account-pool or supplier management capability gates', () => {
    const { result } = sidebarFor(undefined, undefined, true, {
      customer_invoice_center_visible: false,
      account_pool_enabled: false,
    })
    const urls = result.current.flatMap((group) =>
      group.items.map((item) => item.url)
    )
    expect(urls).not.toContain('/invoice')
    expect(urls).not.toContain('/account-pool')
    expect(urls).not.toContain('/partner-application-management')
    expect(urls).toContain('/partner-applications')
  })
})

describe('audit log sidebar entry', () => {
  it('admin settings default Audit Logs to visible and preserve its independent toggle when saved', () => {
    const config = parseSidebarModulesAdmin(
      '{"console":{"enabled":true,"log":true}}'
    )
    expect(config.console.audit).toBe(true)
    config.console.audit = false
    const saved = parseSidebarModulesAdmin(serializeSidebarModulesAdmin(config))
    const { result } = sidebarFor(saved)
    const titles = result.current
      .flatMap((group) => group.items)
      .map((item) => item.title)
    expect(titles).not.toContain('Audit Logs')
    expect(titles).toContain('Usage Logs')
  })

  it('legacy configurations reach Audit Logs through the Usage Logs entry', () => {
    const { result } = sidebarFor(
      { console: { enabled: true, log: true } },
      { console: { enabled: true, log: true } }
    )
    const items =
      result.current.find((group) => group.id === 'general')?.items ?? []
    const selected = items.filter((item) =>
      checkIsActive('/usage-logs/audit', item)
    )
    expect(selected.map((item) => item.title)).toEqual(['Usage Logs'])
  })

  it.each([
    [{ console: { enabled: true, audit: false } }, undefined],
    [{ console: { enabled: false } }, { console: { audit: true } }],
    [undefined, { console: { enabled: true, audit: false } }],
    [undefined, { console: { enabled: false } }],
  ])(
    'admin and personal visibility rules can hide Audit Logs (%j, %j)',
    (admin, user) => {
      const { result } = sidebarFor(admin, user)
      expect(
        result.current
          .flatMap((group) => group.items)
          .some((item) => item.title === 'Audit Logs')
      ).toBe(false)
    }
  )

  it('hiding Usage Logs keeps one entry that opens the other log pages', () => {
    const { result } = sidebarFor({ console: { enabled: true, log: false } })
    const urls = result.current
      .flatMap((group) => group.items)
      .map((item) => ('url' in item ? item.url : undefined))
    expect(urls).not.toContain('/usage-logs/common')
    expect(urls).toContain('/usage-logs/task')
  })
})

describe('model pricing badge', () => {
  function issue(modelName: string, pluginKey: string): ModelPricingIssue {
    return {
      model_name: modelName,
      plugin_key: pluginKey,
      plugin_name: pluginKey,
      reason: 'unconfigured',
    }
  }

  /** Lists the sidebar entries of the current view that carry a badge. */
  function BadgedEntries() {
    const { navGroups } = useSidebarView()
    const entries = navGroups
      .flatMap((group) => group.items)
      .flatMap((item) => [item, ...(item.items ?? [])])
      .filter((item) => item.badge)
    return (
      <ul aria-label='Badged entries'>
        {entries.map((item) => (
          <li key={item.title}>{`${item.title}: ${item.badge}`}</li>
        ))}
      </ul>
    )
  }

  async function renderSidebar(
    path: string,
    role: number,
    issues: () => ModelPricingIssue[]
  ) {
    const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
      data: {
        success: true,
        data: url === '/api/option/model_pricing/issues' ? issues() : {},
      },
    }))
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    client.setQueryData(['status'], { SidebarModulesAdmin: '' })
    useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role })
    const router = createRouter({
      routeTree: createRootRoute({ component: BadgedEntries }),
      history: createMemoryHistory({ initialEntries: [path] }),
    })
    await router.load()
    render(
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    )
    return { client, get }
  }

  function badgedEntries() {
    return screen
      .getByRole('list', { name: 'Badged entries' })
      .querySelectorAll('li')
  }

  it('counts each task model once on the System Settings entry of the main sidebar', async () => {
    await renderSidebar('/dashboard/overview', ROLE.SUPER_ADMIN, () => [
      issue('kling-v3', 'kling'),
      issue('shared-video', 'alpha'),
      issue('shared-video', 'beta'),
    ])

    expect(await screen.findByText('System Settings: 2')).toBeInTheDocument()
    expect(badgedEntries()).toHaveLength(1)
  })

  it('inside System Settings shows the count on Billing & Payment and Model Pricing', async () => {
    await renderSidebar('/system-settings/site', ROLE.SUPER_ADMIN, () => [
      issue('kling-v3', 'kling'),
    ])

    expect(await screen.findByText('Model Pricing: 1')).toBeInTheDocument()
    expect(screen.getByText('Billing & Payment: 1')).toBeInTheDocument()
    expect(badgedEntries()).toHaveLength(2)
  })

  it('follows plugin changes and saved prices without a page reload', async () => {
    let issues = [issue('kling-v3', 'kling')]
    const { client } = await renderSidebar(
      '/dashboard/overview',
      ROLE.SUPER_ADMIN,
      () => issues
    )
    await screen.findByText('System Settings: 1')

    // A plugin action refreshes the count it may have changed.
    issues = [issue('kling-v3', 'kling'), issue('vidu-q3', 'vidu')]
    await act(() =>
      client.invalidateQueries({ queryKey: MODEL_PRICING_ISSUES_QUERY_KEY })
    )
    expect(await screen.findByText('System Settings: 2')).toBeInTheDocument()

    // Every pricing save runs this invalidation.
    issues = []
    await act(() => invalidateModelPricing(client))
    await waitFor(() => expect(badgedEntries()).toHaveLength(0))
  })

  it('never asks for the count below the super administrator role', async () => {
    const { get } = await renderSidebar(
      '/dashboard/overview',
      ROLE.ADMIN,
      () => [issue('kling-v3', 'kling')]
    )

    expect(
      await screen.findByRole('list', { name: 'Badged entries' })
    ).toBeInTheDocument()
    expect(get).not.toHaveBeenCalledWith('/api/option/model_pricing/issues')
    expect(badgedEntries()).toHaveLength(0)
  })
})
