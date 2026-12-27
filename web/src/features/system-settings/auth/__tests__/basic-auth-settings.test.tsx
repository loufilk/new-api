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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import {
  SettingsPageFixture,
  saveBar,
} from '../../__tests__/settings-page-fixture'
import { BasicAuthSection } from '../basic-auth-section'

const defaults = {
  PasswordLoginEnabled: true,
  PasswordRegisterEnabled: true,
  EmailVerificationEnabled: false,
  RegisterEnabled: true,
  EmailDomainRestrictionEnabled: false,
  EmailAliasRestrictionEnabled: false,
  EmailDomainWhitelist: 'example.com,company.com',
}

it('shows the allowed email domains only while the restriction is on, and saves them first', async () => {
  const saved: unknown[] = []
  vi.spyOn(api, 'put').mockImplementation(async (_url, option) => {
    saved.push(option)
    return { data: { success: true, message: '' } }
  })
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <SettingsPageFixture>
        <BasicAuthSection defaultValues={defaults} />
      </SettingsPageFixture>
    </QueryClientProvider>
  )
  const domains = () =>
    screen.queryByRole('textbox', { name: 'Email Domain Whitelist' })
  expect(domains()).not.toBeInTheDocument()

  await user.click(
    screen.getByRole('switch', { name: 'Email Domain Restriction' })
  )
  expect(domains()).toHaveValue('example.com\ncompany.com')
  await user.type(domains() as HTMLElement, '\nnew.example')
  await user.click(
    within(saveBar() as HTMLElement).getByRole('button', { name: 'Save' })
  )

  // Turned on first, it would lock out the new domain for a moment.
  await waitFor(() =>
    expect(saved).toEqual([
      {
        key: 'EmailDomainWhitelist',
        value: 'example.com,company.com,new.example',
      },
      { key: 'EmailDomainRestrictionEnabled', value: true },
    ])
  )
})
