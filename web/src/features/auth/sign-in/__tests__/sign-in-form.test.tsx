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
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'

import { STATUS_QUERY_KEY } from '@/lib/status-query'

import { UserAuthForm } from '../components/user-auth-form'

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => vi.fn(),
  Link: (props: { children: ReactNode; to: string }) => (
    <a href={props.to}>{props.children}</a>
  ),
}))

vi.mock('@/lib/passkey', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/passkey')>()),
  isPasskeySupported: () => Promise.resolve(true),
}))

afterEach(cleanup)

function renderForm(status: Record<string, unknown>) {
  const client = new QueryClient({
    defaultOptions: { queries: { enabled: false, retry: false } },
  })
  client.setQueryData(STATUS_QUERY_KEY, status)
  return render(
    <QueryClientProvider client={client}>
      <UserAuthForm />
    </QueryClientProvider>
  )
}

it('offers each sign-in method once, after the password form', async () => {
  const user = userEvent.setup()
  renderForm({
    passkey_login: true,
    github_oauth: true,
    github_client_id: 'client',
    user_agreement_enabled: true,
  })

  const passkey = await screen.findByRole('button', { name: /Passkey/ })
  const github = screen.getByRole('button', { name: /GitHub/ })
  const signIn = screen.getByRole('button', { name: 'Sign in' })
  for (const button of [passkey, github]) {
    expect(
      signIn.compareDocumentPosition(button) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
    expect(button).toBeDisabled()
  }

  await user.click(screen.getByRole('checkbox'))
  expect(passkey).toBeEnabled()
  expect(github).toBeEnabled()
})

it('asks for no consent when the site has no legal terms', async () => {
  renderForm({ passkey_login: true })

  expect(screen.queryByRole('checkbox')).toBeNull()
  await vi.waitFor(() =>
    expect(screen.getByRole('button', { name: /Passkey/ })).toBeEnabled()
  )
})
