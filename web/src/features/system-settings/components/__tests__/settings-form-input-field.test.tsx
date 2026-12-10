import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useForm } from 'react-hook-form'
import { afterEach, expect, test, vi } from 'vitest'

import { Button } from '@/components/ui/button'
import { Form } from '@/components/ui/form'
import { Input } from '@/components/ui/input'

import { SettingsFormField, SettingsFormInputField } from '../settings-form-layout'

afterEach(cleanup)

type Values = { value?: string }

function Fixture(props: {
  shared: boolean
  initial: string | undefined
  disabled?: boolean
  submit: (values: Values) => void
}) {
  const form = useForm<Values>({
    defaultValues: { value: props.initial },
    disabled: props.disabled,
  })
  const fieldProps = {
    control: form.control,
    name: 'value' as const,
    label: 'Setting',
    description: 'Help text',
    itemClassName: 'max-w-md',
  }
  return (
    <Form {...form}>
      <form onSubmit={form.handleSubmit(props.submit)}>
        {props.shared ? (
          <SettingsFormInputField
            {...fieldProps}
            placeholder='Example'
            autoComplete='off'
          />
        ) : (
          <SettingsFormField
            {...fieldProps}
            render={({ field }) => (
              <Input placeholder='Example' autoComplete='off' {...field} />
            )}
          />
        )}
        <Button type='button' onClick={() => form.setFocus('value')}>
          Focus
        </Button>
        <Button
          type='button'
          onClick={() => form.setError('value', { message: 'Invalid value' })}
        >
          Flag
        </Button>
        <Button
          type='button'
          onClick={() => form.reset({ value: 'Reloaded' })}
        >
          Reload
        </Button>
        <Button type='submit'>Save</Button>
      </form>
    </Form>
  )
}

test.each([
  [false, undefined],
  [true, undefined],
  [false, ''],
  [true, ''],
  [false, '0'],
  [true, '0'],
] as const)(
  'edits, clears and reloads the same string field (%s, %s)',
  async (shared, initial) => {
    const user = userEvent.setup()
    const submit = vi.fn()
    render(<Fixture shared={shared} initial={initial} submit={submit} />)
    const input = screen.getByRole('textbox', { name: 'Setting' })
    expect(input).toHaveValue(initial ?? '')
    expect(input).toHaveAttribute('name', 'value')
    expect(input).toHaveAttribute('placeholder', 'Example')
    expect(input).toHaveAttribute('autocomplete', 'off')
    expect(input).toHaveAccessibleDescription('Help text')
    expect(input.closest('[data-slot=form-item]')).toHaveClass('max-w-md')
    expect(screen.getByText('Setting')).toHaveAttribute('for', input.id)
    await user.clear(input)
    await user.type(input, 'Edited')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(submit.mock.calls[0]?.[0]).toEqual({ value: 'Edited' })
    )
    await user.clear(input)
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(submit.mock.calls[1]?.[0]).toEqual({ value: '' })
    )
    await user.click(screen.getByRole('button', { name: 'Reload' }))
    expect(input).toHaveValue('Reloaded')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(submit.mock.calls[2]?.[0]).toEqual({ value: 'Reloaded' })
    )
  }
)

test.each([false, true])(
  'keeps focus and error text linked to the same input (%s)',
  async (shared) => {
    const user = userEvent.setup()
    render(<Fixture shared={shared} initial='seed' submit={vi.fn()} />)
    const input = screen.getByRole('textbox', { name: 'Setting' })
    await user.click(screen.getByText('Setting'))
    expect(input).toHaveFocus()
    await user.tab()
    expect(input).not.toHaveFocus()
    await user.click(screen.getByRole('button', { name: 'Focus' }))
    expect(input).toHaveFocus()
    await user.click(screen.getByRole('button', { name: 'Flag' }))
    await waitFor(() => expect(input).toHaveAttribute('aria-invalid', 'true'))
    expect(input).toHaveAccessibleDescription('Help text Invalid value')
    await user.click(screen.getByRole('button', { name: 'Reload' }))
    expect(input).toHaveAttribute('aria-invalid', 'false')
    expect(input).toHaveAccessibleDescription('Help text')
  }
)

test.each([false, true])(
  'keeps a disabled field non-editable and out of the payload (%s)',
  async (shared) => {
    const user = userEvent.setup()
    const submit = vi.fn()
    render(<Fixture shared={shared} initial='seed' disabled submit={submit} />)
    await waitFor(() =>
      expect(screen.getByRole('textbox', { name: 'Setting' })).toBeDisabled()
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(submit).toHaveBeenCalledTimes(1))
    expect(submit.mock.calls[0][0].value).toBeUndefined()
  }
)
