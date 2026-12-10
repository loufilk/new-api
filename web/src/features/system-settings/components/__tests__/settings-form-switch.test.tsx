import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useForm } from 'react-hook-form'
import { expect, test, vi } from 'vitest'

import { Form } from '@/components/ui/form'

import { SettingsFormSwitch } from '../settings-form-layout'

test('the labeled form switch toggles and submits its boolean field', async () => {
  const submit = vi.fn()
  function Settings() {
    const form = useForm({ defaultValues: { enabled: false } })
    return (
      <Form {...form}>
        <form onSubmit={form.handleSubmit(submit)}>
          <SettingsFormSwitch
            control={form.control}
            name='enabled'
            label='Allow updates'
          >
            Apply this setting to new requests.
          </SettingsFormSwitch>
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

test.each([false, true])(
  'only renders a validation message when requested (%s)',
  (showMessage) => {
    function Settings() {
      const form = useForm({ defaultValues: { enabled: false } })
      return (
        <Form {...form}>
          <SettingsFormSwitch
            control={form.control}
            name='enabled'
            label='Allow updates'
            showMessage={showMessage}
          >
            Apply this setting to new requests.
          </SettingsFormSwitch>
          <button
            type='button'
            onClick={() =>
              form.setError('enabled', { message: 'Invalid setting' })
            }
          >
            Flag invalid
          </button>
        </Form>
      )
    }
    render(<Settings />)
    fireEvent.click(screen.getByRole('button', { name: 'Flag invalid' }))
    const control = screen.getByRole('switch', { name: 'Allow updates' })
    expect(control).toHaveAttribute('aria-invalid', 'true')
    if (showMessage) {
      expect(control).toHaveAccessibleDescription(
        'Apply this setting to new requests. Invalid setting'
      )
    } else {
      expect(screen.queryByText('Invalid setting')).not.toBeInTheDocument()
    }
  }
)
