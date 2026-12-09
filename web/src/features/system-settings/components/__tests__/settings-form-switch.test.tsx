import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useForm } from 'react-hook-form'
import { expect, test, vi } from 'vitest'

import { Form, FormField } from '@/components/ui/form'

import { SettingsFormSwitch } from '../settings-form-layout'

test('the labeled form switch toggles and submits its boolean field', async () => {
  const submit = vi.fn()
  function Settings() {
    const form = useForm({ defaultValues: { enabled: false } })
    return (
      <Form {...form}>
        <form onSubmit={form.handleSubmit(submit)}>
          <FormField
            control={form.control}
            name='enabled'
            render={({ field }) => (
              <SettingsFormSwitch field={field} label='Allow updates'>
                Apply this setting to new requests.
              </SettingsFormSwitch>
            )}
          />
          <button type='submit'>Save</button>
        </form>
      </Form>
    )
  }
  render(<Settings />)
  const control = screen.getByRole('switch', { name: 'Allow updates' })
  expect(control).toHaveAccessibleDescription(
    'Apply this setting to new requests.'
  )
  expect(control).not.toBeChecked()
  fireEvent.click(screen.getByText('Allow updates'))
  expect(control).toBeChecked()
  fireEvent.click(screen.getByText('Save'))
  await waitFor(() =>
    expect(submit.mock.calls[0]?.[0]).toEqual({ enabled: true })
  )
})
