import { fireEvent, render, waitFor } from '@testing-library/react'
import { expect, test, vi } from 'vitest'

import { ClaudeSettingsCard } from '../claude-settings-card'
import { GeminiSettingsCard } from '../gemini-settings-card'

const { save } = vi.hoisted(() => ({ save: vi.fn() }))
vi.mock('../../hooks/use-update-option', () => ({
  useUpdateOption: () => ({ mutateAsync: save, isPending: false }),
}))
vi.mock('@/components/json-code-editor', () => ({
  JsonCodeEditor: (props: {
    name: string
    value: string
    onChange: (text: string) => void
  }) => (
    <textarea
      name={props.name}
      value={props.value}
      onChange={(event) => props.onChange(event.target.value)}
    />
  ),
}))

test.each(['claude', 'gemini'] as const)(
  '%s retains the edited ratio and refreshes untouched JSON',
  async (provider) => {
    save.mockReset()
    const card = (json: string) =>
      provider === 'claude' ? (
        <ClaudeSettingsCard
          defaultValues={{
            claude: {
              model_headers_settings: json,
              default_max_tokens: '{}',
              thinking_adapter_enabled: true,
              thinking_adapter_budget_tokens_percentage: 0.4,
            },
          }}
        />
      ) : (
        <GeminiSettingsCard
          defaultValues={{
            gemini: {
              safety_settings: json,
              version_settings: '{}',
              supported_imagine_models: '[]',
              thinking_adapter_enabled: true,
              thinking_adapter_budget_tokens_percentage: 0.4,
              function_call_thought_signature_enabled: true,
              remove_function_response_id_enabled: true,
            },
          }}
        />
      )
    const view = render(card('{}'))
    const key = provider + '.thinking_adapter_budget_tokens_percentage'
    const ratio = view.container.querySelector<HTMLInputElement>(
      `input[name="${key}"]`
    )!
    fireEvent.change(ratio, { target: { value: '0.65' } })
    view.rerender(card('{}'))
    expect(ratio.value).toBe('0.65')
    view.rerender(card('{"refresh":1}'))
    expect(ratio.value).toBe('0.65')
    const refreshed = view.container.querySelector('textarea')!
    expect(JSON.parse(refreshed.value)).toEqual({ refresh: 1 })
    fireEvent.change(refreshed, { target: { value: '{ "refresh" : 1 }' } })
    fireEvent.submit(ratio.closest('form')!)
    await waitFor(() =>
      expect(save).toHaveBeenCalledExactlyOnceWith({ key, value: 0.65 })
    )
  }
)
