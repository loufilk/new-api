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
import { act, render, screen, cleanup } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { LanguagePreferencesCard } from '../components/language-preferences-card'

it('a language save completed after an account switch cannot restore the old account', async () => {
  const instance = createInstance()
  await instance
    .use(initReactI18next)
    .init({ lng: 'en', resources: { en: {}, ja: {} }, fallbackLng: 'en' })
  const { auth } = useAuthStore.getState()
  const first = { id: 7, username: 'first', role: 1 } as NonNullable<
    typeof auth.user
  >
  auth.setUser(first)
  const save = vi.spyOn(api, 'put').mockImplementationOnce(async () => {
    auth.setUser({ ...first, id: 8, username: 'second' })
    return { data: { success: true } }
  })
  const update = vi.fn()
  try {
    render(
      <I18nextProvider i18n={instance}>
        <LanguagePreferencesCard profile={null} onProfileUpdate={update} />
      </I18nextProvider>
    )
    const user = userEvent.setup()
    await user.click(screen.getByRole('combobox'))
    await user.click(await screen.findByRole('option', { name: '日本語' }))
    expect(save).toHaveBeenCalledTimes(1)
    expect(useAuthStore.getState().auth.user?.id).toBe(8)
    expect(update).not.toHaveBeenCalled()
  } finally {
    cleanup()
    save.mockRestore()
    act(() => auth.setUser(auth.user))
  }
})
