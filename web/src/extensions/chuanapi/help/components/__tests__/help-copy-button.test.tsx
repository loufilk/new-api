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
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { toast, Toaster } from 'sonner'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { ApiCodeBlock } from '../api-code-block'
import { CopyButton } from '../help-copy-button'

const sample = "  例子 <tag> & 'quoted'\n  ./a\\b\n"
const failure = 'Failed to copy to clipboard'
const original = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
const legacy = Object.getOwnPropertyDescriptor(document, 'execCommand')
const writeText = vi.fn<(text: string) => Promise<void | boolean>>()
const exec = vi.fn<(command: string) => boolean>()

beforeEach(() => {
  writeText.mockReset().mockResolvedValue(undefined)
  exec.mockReset().mockReturnValue(false)
  Object.defineProperty(navigator, 'clipboard', {
    configurable: true,
    value: { writeText },
  })
  Object.defineProperty(document, 'execCommand', {
    configurable: true,
    value: exec,
  })
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  if (original) Object.defineProperty(navigator, 'clipboard', original)
  else Reflect.deleteProperty(navigator, 'clipboard')
  if (legacy) Object.defineProperty(document, 'execCommand', legacy)
  else Reflect.deleteProperty(document, 'execCommand')
})

async function click(button: HTMLElement) {
  await act(async () => {
    fireEvent.click(button)
  })
}

function pending() {
  let settle: (ok: boolean) => void
  writeText.mockReturnValueOnce(
    new Promise<void>((resolve, reject) => {
      settle = (ok) => {
        if (ok) resolve()
        else reject(new Error('blocked'))
      }
    })
  )
  return async (ok: boolean) => {
    await act(async () => {
      settle(ok)
    })
  }
}

test('Enter copies the exact code once, with no read, fallback or success toast', async () => {
  const success = vi.spyOn(toast, 'success')
  const readText = vi.fn()
  Object.defineProperty(navigator, 'clipboard', {
    value: { writeText, readText },
  })
  render(<ApiCodeBlock code={sample} label='Example' />)
  const button = screen.getByRole('button', { name: 'Copy code' })
  expect(writeText).not.toHaveBeenCalled()
  button.focus()
  await userEvent.keyboard('{Enter}')
  expect(writeText).toHaveBeenCalledExactlyOnceWith(sample)
  expect(exec).not.toHaveBeenCalled()
  expect(success).not.toHaveBeenCalled()
  expect(readText).not.toHaveBeenCalled()
  expect(button).toHaveAccessibleName('Copied')
  expect(button).toHaveFocus()
})

test.each(['absent', 'getter', 'reject', 'false'])(
  'the %s modern path permits an exact legacy copy',
  async (mode) => {
    if (mode === 'absent') {
      Object.defineProperty(navigator, 'clipboard', { value: undefined })
    }
    if (mode === 'getter') {
      Object.defineProperty(navigator, 'clipboard', {
        get() {
          throw new Error('blocked')
        },
      })
    }
    if (mode === 'reject') writeText.mockRejectedValueOnce(new Error('blocked'))
    if (mode === 'false') writeText.mockResolvedValueOnce(false)
    let selected = false
    exec.mockImplementationOnce(() => {
      const field = document.activeElement
      selected =
        field instanceof HTMLTextAreaElement &&
        field.readOnly &&
        field.value === sample &&
        field.selectionStart === 0 &&
        field.selectionEnd === sample.length
      return true
    })
    render(<CopyButton value={sample} />)
    const button = screen.getByRole('button')
    button.focus()
    await click(button)
    expect(exec).toHaveBeenCalledExactlyOnceWith('copy')
    expect(selected).toBe(true)
    expect(button).toHaveAccessibleName('Copied')
    expect(button).toHaveFocus()
    expect(document.querySelector('textarea')).toBeNull()
  }
)

test.each([
  ['en', 'Copy code', failure],
  ['zh', '复制代码', '复制到剪贴板失败'],
])(
  'Space gives a visible live error in %s without stealing focus',
  async (lng, label, message) => {
    const i18n = createInstance()
    await i18n.init({
      lng,
      initAsync: false,
      resources: {
        [lng]: { translation: { 'Copy code': label, [failure]: message } },
      },
    })
    const error = vi.spyOn(toast, 'error')
    writeText.mockRejectedValueOnce(new Error('blocked'))
    render(
      <I18nextProvider i18n={i18n}>
        <ApiCodeBlock code={sample} label='Example' />
        <Toaster closeButton duration={5000} position='top-center' richColors />
      </I18nextProvider>
    )
    const button = screen.getByRole('button', { name: label })
    button.focus()
    await userEvent.keyboard(' ')
    const notice = await screen.findByText(message)
    expect(notice).toBeVisible()
    expect(notice.closest('[aria-live="polite"]')).not.toBeNull()
    expect(error).toHaveBeenCalledExactlyOnceWith(message)
    expect(writeText).toHaveBeenCalledExactlyOnceWith(sample)
    expect(exec).toHaveBeenCalledExactlyOnceWith('copy')
    expect(button).toHaveAccessibleName(label)
    expect(button).toHaveFocus()
    expect(document.querySelector('textarea')).toBeNull()
  }
)

test.each(['throw', 'missing', 'select'])(
  'legacy %s clears a previous success and restores focus',
  async (mode) => {
    const error = vi.spyOn(toast, 'error')
    render(<CopyButton value={sample} />)
    const button = screen.getByRole('button')
    button.focus()
    await click(button)
    expect(button).toHaveAccessibleName('Copied')
    writeText.mockImplementationOnce(() => {
      throw new Error('blocked')
    })
    if (mode === 'throw') {
      exec.mockImplementationOnce(() => {
        throw new Error('unavailable')
      })
    }
    if (mode === 'missing') {
      Object.defineProperty(document, 'execCommand', { value: undefined })
    }
    if (mode === 'select') {
      vi.spyOn(HTMLTextAreaElement.prototype, 'select').mockImplementationOnce(
        () => {
          throw new Error('unavailable')
        }
      )
    }
    await click(button)
    expect(error).toHaveBeenCalledExactlyOnceWith(failure)
    expect(button).toHaveAccessibleName('Copy to clipboard')
    expect(button).toHaveFocus()
    expect(document.querySelector('textarea')).toBeNull()
  }
)

test('a retry dismisses only its own error; its timer cannot clear a later check', async () => {
  vi.useFakeTimers()
  vi.spyOn(toast, 'error').mockReturnValue('docs-test')
  const dismiss = vi.spyOn(toast, 'dismiss').mockReturnValue('docs-test')
  render(<CopyButton value={sample} />)
  const button = screen.getByRole('button')
  writeText.mockRejectedValueOnce(new Error('blocked'))
  await click(button)
  await click(button)
  expect(dismiss).toHaveBeenCalledExactlyOnceWith('docs-test')
  act(() => {
    vi.advanceTimersByTime(1200)
  })
  await click(button)
  act(() => {
    vi.advanceTimersByTime(800)
  })
  expect(button).toHaveAccessibleName('Copied')
  act(() => {
    vi.advanceTimersByTime(1200)
  })
  expect(button).toHaveAccessibleName('Copy to clipboard')
})

test.each([false, true])(
  'late result %s cannot replace a newer help copy or run a fallback',
  async (ok) => {
    const error = vi.spyOn(toast, 'error')
    const finish = pending()
    render(
      <>
        <CopyButton value={sample} />
        <CopyButton value='Next' />
      </>
    )
    const [first, second] = screen.getAllByRole('button')
    await click(first)
    await click(second)
    await finish(ok)
    expect(writeText).toHaveBeenLastCalledWith('Next')
    expect(exec).not.toHaveBeenCalled()
    expect(error).not.toHaveBeenCalled()
    expect(first).toHaveAccessibleName('Copy to clipboard')
    expect(second).toHaveAccessibleName('Copied')
  }
)

test.each([false, true])(
  'value changes and unmount invalidate a pending result %s',
  async (ok) => {
    const error = vi.spyOn(toast, 'error')
    const view = render(<CopyButton value={sample} />)
    const button = screen.getByRole('button')
    const first = pending()
    await click(button)
    view.rerender(<CopyButton value='New' />)
    await first(ok)
    expect(button).toHaveAccessibleName('Copy to clipboard')
    const last = pending()
    await click(button)
    view.unmount()
    await last(ok)
    expect(error).not.toHaveBeenCalled()
    expect(exec).not.toHaveBeenCalled()
  }
)

test('do not move focus back or attempt a fallback after the user moves on', async () => {
  const finish = pending()
  const error = vi.spyOn(toast, 'error')
  render(
    <>
      <CopyButton value={sample} />
      <input aria-label='Next' />
    </>
  )
  const button = screen.getByRole('button')
  button.focus()
  await click(button)
  const input = screen.getByRole('textbox')
  input.focus()
  await finish(false)
  expect(input).toHaveFocus()
  expect(exec).not.toHaveBeenCalled()
  expect(error).toHaveBeenCalledExactlyOnceWith(failure)
})

test('a delayed success from the same button cannot undo a later failure', async () => {
  const error = vi.spyOn(toast, 'error')
  const finish = pending()
  render(<CopyButton value={sample} />)
  const button = screen.getByRole('button')
  await click(button)
  writeText.mockRejectedValueOnce(new Error('blocked'))
  await click(button)
  await finish(true)
  expect(error).toHaveBeenCalledExactlyOnceWith(failure)
  expect(exec).toHaveBeenCalledExactlyOnceWith('copy')
  expect(button).toHaveAccessibleName('Copy to clipboard')
})

test('a focus restoration exception cannot turn a confirmed copy into an error', async () => {
  const error = vi.spyOn(toast, 'error')
  writeText.mockRejectedValueOnce(new Error('blocked'))
  exec.mockReturnValueOnce(true)
  render(<CopyButton value={sample} />)
  const button = screen.getByRole('button')
  button.focus()
  vi.spyOn(button, 'focus').mockImplementationOnce(() => {
    throw new Error('unavailable')
  })
  await click(button)
  expect(button).toHaveAccessibleName('Copied')
  expect(error).not.toHaveBeenCalled()
  expect(document.querySelector('textarea')).toBeNull()
})
