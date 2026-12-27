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
import { zodResolver } from '@hookform/resolvers/zod'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useForm } from 'react-hook-form'
import { describe, expect, it, vi } from 'vitest'
import * as z from 'zod'

import {
  saveBar,
  SettingsPageFixture,
} from '../../__tests__/settings-page-fixture'
import { SettingsSaveForm } from '../settings-save'
import { SettingsWhenOn } from '../settings-when-on'

const schema = z.object({
  enabled: z.boolean(),
  limit: z.string().regex(/^\d+$/),
})

function Limits(props: {
  enabled: boolean
  limit?: string
  alsoWhen?: boolean
  onSave?: (values: z.infer<typeof schema>) => void
}) {
  const form = useForm({
    resolver: zodResolver(schema),
    defaultValues: { enabled: props.enabled, limit: props.limit ?? '5' },
  })
  return (
    <SettingsSaveForm form={form} onSubmit={(values) => props.onSave?.(values)}>
      <label>
        Limit requests
        <input type='checkbox' {...form.register('enabled')} />
      </label>
      <SettingsWhenOn
        control={form.control}
        name='enabled'
        fields={['limit']}
        alsoWhen={props.alsoWhen}
      >
        <label>
          Requests
          <input {...form.register('limit')} />
        </label>
      </SettingsWhenOn>
    </SettingsSaveForm>
  )
}

const toggle = () => screen.getByRole('checkbox')
const field = () => screen.queryByRole('textbox', { name: 'Requests' })
const show = (props: Parameters<typeof Limits>[0]) => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <SettingsPageFixture>
        <Limits {...props} />
      </SettingsPageFixture>
    </QueryClientProvider>
  )
  return userEvent.setup()
}

describe('settings of a feature that is off', () => {
  it('are hidden, and come back with the value they had', async () => {
    const user = show({ enabled: true })
    await user.clear(screen.getByRole('textbox'))
    await user.type(screen.getByRole('textbox'), '12')
    await user.click(toggle())
    expect(field()).not.toBeInTheDocument()
    await user.click(toggle())
    expect(field()).toHaveValue('12')
  })

  it('are saved together with the switch', async () => {
    const onSave = vi.fn()
    const user = show({ enabled: true, onSave })
    await user.type(screen.getByRole('textbox'), '0')
    await user.click(toggle())
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith({ enabled: false, limit: '50' })
    )
  })

  it('show when they block saving, and stay while they are corrected', async () => {
    const onSave = vi.fn()
    const user = show({ enabled: true, onSave })
    await user.clear(screen.getByRole('textbox'))
    await user.click(toggle())
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(field()).toBeInTheDocument())
    expect(onSave).not.toHaveBeenCalled()

    // The first digit already makes the value valid.
    await user.type(screen.getByRole('textbox'), '34')
    expect(field()).toHaveValue('34')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith({ enabled: false, limit: '34' })
    )
    await waitFor(() => expect(saveBar()).not.toBeInTheDocument())
    expect(field()).not.toBeInTheDocument()
  })

  it('show when the form says that one of them blocks the switch', () => {
    show({ enabled: false, alsoWhen: true })
    expect(field()).toHaveValue('5')
  })
})
