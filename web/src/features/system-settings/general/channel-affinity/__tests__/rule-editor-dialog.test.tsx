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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'

import { RuleEditorDialog } from '../rule-editor-dialog'
import type { AffinityRule } from '../types'

function savedRule(): AffinityRule {
  return {
    id: 42,
    name: 'saved-rule',
    model_regex: ['^model$'],
    path_regex: ['/v1/chat/completions'],
    key_sources: [
      { type: 'gjson', path: 'metadata.first' },
      { type: 'gjson', path: 'metadata.second' },
    ],
    ttl_seconds: 0,
    skip_retry_on_failure: false,
    include_using_group: true,
    include_model_name: false,
    include_rule_name: true,
    param_override_template: { operations: [] },
  }
}

it('reloads saved fields on reopen and closes advanced settings for a fresh rule', () => {
  const saved = savedRule()
  const base = { onOpenChange: vi.fn(), onSave: vi.fn() }
  const view = render(<RuleEditorDialog {...base} open rule={saved} />)
  expect(screen.getByRole('textbox', { name: /^Name(?: \*)?$/ })).toHaveValue(
    'saved-rule'
  )
  fireEvent.change(screen.getByRole('textbox', { name: /^Name(?: \*)?$/ }), {
    target: { value: 'unsaved-name' },
  })
  view.rerender(<RuleEditorDialog {...base} open={false} rule={saved} />)
  view.rerender(<RuleEditorDialog {...base} open rule={saved} />)
  expect(screen.getByRole('textbox', { name: /^Name(?: \*)?$/ })).toHaveValue(
    'saved-rule'
  )
  view.rerender(<RuleEditorDialog {...base} open={false} rule={null} />)
  view.rerender(<RuleEditorDialog {...base} open rule={null} />)
  expect(screen.getByRole('textbox', { name: /^Name(?: \*)?$/ })).toHaveValue(
    ''
  )
  expect(
    screen.getByRole('button', { name: /Advanced Settings/ })
  ).toHaveAttribute('aria-expanded', 'false')
  expect(
    screen.getByRole('combobox', { name: 'Session behavior' })
  ).toHaveValue('inherit')
})

it('loads a newly selected template while preserving drafts during unrelated parent refreshes', () => {
  const base = { onOpenChange: vi.fn(), onSave: vi.fn() }
  const view = render(
    <RuleEditorDialog {...base} open rule={null} templateKey='codexCli' />
  )
  expect(screen.getByRole('textbox', { name: /^Name(?: \*)?$/ })).toHaveValue(
    'codex cli trace'
  )
  view.rerender(
    <RuleEditorDialog {...base} open rule={null} templateKey='claudeCli' />
  )
  expect(screen.getByRole('textbox', { name: /^Name(?: \*)?$/ })).toHaveValue(
    'claude cli trace'
  )
  fireEvent.change(screen.getByRole('textbox', { name: /^Name(?: \*)?$/ }), {
    target: { value: 'custom-template-name' },
  })
  view.rerender(
    <RuleEditorDialog
      {...base}
      open
      rule={null}
      templateKey='claudeCli'
      globalSessionMode='strict'
    />
  )
  expect(screen.getByRole('textbox', { name: /^Name(?: \*)?$/ })).toHaveValue(
    'custom-template-name'
  )
  expect(
    screen.getByRole('combobox', { name: 'Session behavior' })
  ).toHaveValue('strict')
})

it('preserves edited sources after deletion and insertion and saves switches and JSON with the rule ID', async () => {
  const onSave = vi.fn()
  const onOpenChange = vi.fn()
  render(
    <RuleEditorDialog
      open
      onOpenChange={onOpenChange}
      onSave={onSave}
      rule={savedRule()}
    />
  )
  const user = userEvent.setup()
  const sources = screen.getAllByPlaceholderText('metadata.conversation_id')
  fireEvent.change(sources[1], { target: { value: 'metadata.retained' } })
  await user.click(screen.getAllByRole('button', { name: 'Delete' })[0])
  await user.click(screen.getByRole('button', { name: 'Add' }))
  const after = screen.getAllByPlaceholderText('metadata.conversation_id')
  expect(after[0]).toHaveValue('metadata.retained')
  fireEvent.change(after[1], { target: { value: 'metadata.added' } })
  await user.click(screen.getByRole('switch', { name: 'Include Group' }))
  await user.click(screen.getByRole('switch', { name: 'Include Model' }))
  const override = {
    operations: [{ mode: 'pass_headers', value: ['X-Trace'] }],
  }
  fireEvent.input(
    screen.getByRole('textbox', { name: 'Parameter Override Template (JSON)' }),
    {
      target: { value: JSON.stringify(override) },
    }
  )
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(onSave).toHaveBeenCalledOnce())
  expect(onSave).toHaveBeenCalledWith(
    expect.objectContaining({
      id: 42,
      name: 'saved-rule',
      key_sources: [
        { type: 'gjson', key: '', path: 'metadata.retained' },
        { type: 'gjson', key: '', path: 'metadata.added' },
      ],
      include_using_group: false,
      include_model_name: true,
      include_rule_name: true,
      param_override_template: override,
    })
  )
  expect(onOpenChange).toHaveBeenCalledWith(false)
})
