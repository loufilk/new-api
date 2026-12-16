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
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterContextProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { beforeEach, describe, expect, test, vi } from 'vitest'

import { Form } from '@/components/ui/form'
import { api } from '@/lib/api'

import {
  CHANNEL_TYPE_NEW_API,
  CHANNEL_TYPE_SUB2API,
  CHANNEL_TYPE_TASK_PLUGIN,
} from '../../constants'
import { CHANNEL_TYPE_ADVANCED_CUSTOM } from '../../lib/advanced-custom'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  transformChannelToFormDefaults,
  transformFormDataToCreatePayload,
  transformFormDataToUpdatePayload,
  type ChannelFormValues,
} from '../../lib/channel-form'
import { channelSchema } from '../../types'
import { ChannelQuickOptions } from '../channel-quick-options'
import type { PassthroughKind } from '../dialogs/passthrough-warning-dialog'

type HarnessProps = {
  channelType?: number
  layout?: 'stacked' | 'inline'
  values?: Partial<ChannelFormValues>
  confirm: (kind: PassthroughKind) => Promise<boolean>
  onSave?: (values: ChannelFormValues) => void
}

function QuickOptionsHarness(props: HarnessProps) {
  const channelType = props.channelType ?? 1
  const [client] = useState(
    () => new QueryClient({ defaultOptions: { queries: { retry: false } } })
  )
  const [router] = useState(() =>
    createRouter({
      routeTree: createRootRoute(),
      history: createMemoryHistory({ initialEntries: ['/'] }),
    })
  )
  const form = useForm<ChannelFormValues>({
    defaultValues: {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      type: channelType,
      ...props.values,
    },
  })
  return (
    <QueryClientProvider client={client}>
      <RouterContextProvider router={router}>
        <Form {...form}>
          <form
            onSubmit={form.handleSubmit((values) => props.onSave?.(values))}
          >
            <ChannelQuickOptions
              channelType={channelType}
              sensitiveLocked={false}
              disabled={false}
              layout={props.layout}
              confirmEnablePassthrough={props.confirm}
            />
            <button type='submit'>Save</button>
          </form>
        </Form>
      </RouterContextProvider>
    </QueryClientProvider>
  )
}

const HEADERS_SWITCH = { name: 'Pass Through Request Headers' }
const BODY_SWITCH = { name: 'Pass Through Body' }
const CLAUDE_SWITCH = { name: 'Claude native passthrough' }

beforeEach(() => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: {} },
  })
})

describe('Claude native passthrough', () => {
  test.each([14, CHANNEL_TYPE_SUB2API, CHANNEL_TYPE_NEW_API])(
    'type %i saves and reloads the opt-in independently of body passthrough',
    async (channelType) => {
      const user = userEvent.setup()
      const saved: ChannelFormValues[] = []
      render(
        <QuickOptionsHarness
          channelType={channelType}
          onSave={(values) => saved.push(values)}
          confirm={() => Promise.resolve(true)}
        />
      )
      const toggle = screen.getByRole('switch', CLAUDE_SWITCH)
      expect(toggle).not.toBeChecked()
      await user.click(toggle)
      expect(toggle).toBeChecked()
      expect(screen.getByRole('switch', BODY_SWITCH)).not.toBeChecked()
      await user.click(screen.getByRole('button', { name: 'Save' }))
      await waitFor(() => expect(saved).toHaveLength(1))
      const update = transformFormDataToUpdatePayload(saved[0], 42)
      expect(JSON.parse(update.setting ?? '{}').claude_native_passthrough).toBe(
        true
      )
      const channel = channelSchema.parse({
        setting: update.setting,
        type: channelType,
        id: 42,
        name: 'Claude',
        key: '',
        status: 1,
        created_time: 0,
        test_time: 0,
        response_time: 0,
        balance_updated_time: 0,
      })
      expect(
        transformChannelToFormDefaults(channel).claude_native_passthrough
      ).toBe(true)
      await user.click(toggle)
      expect(toggle).not.toBeChecked()
    }
  )

  test('hides the switch on an OpenAI channel', () => {
    render(<QuickOptionsHarness confirm={() => Promise.resolve(true)} />)
    expect(screen.queryByRole('switch', CLAUDE_SWITCH)).not.toBeInTheDocument()
  })
})

describe('header passthrough quick option', () => {
  test('is checked when the header override contains the wildcard rule', () => {
    render(
      <QuickOptionsHarness
        values={{ header_override: '{"*": true, "X-Foo": "bar"}' }}
        confirm={() => Promise.resolve(true)}
      />
    )
    expect(screen.getByRole('switch', HEADERS_SWITCH)).toBeChecked()
  })

  test('is unchecked when the header override has no wildcard rule', () => {
    render(
      <QuickOptionsHarness
        values={{ header_override: '{"X-Foo": "bar"}' }}
        confirm={() => Promise.resolve(true)}
      />
    )
    expect(screen.getByRole('switch', HEADERS_SWITCH)).not.toBeChecked()
  })

  test('enabling asks for confirmation and merges the wildcard rule into existing overrides on approval', async () => {
    const user = userEvent.setup()
    const confirm = vi.fn(() => Promise.resolve(true))
    const saved: ChannelFormValues[] = []
    render(
      <QuickOptionsHarness
        values={{ header_override: '{"X-Foo": "bar"}' }}
        confirm={confirm}
        onSave={(values) => saved.push(values)}
      />
    )
    const toggle = screen.getByRole('switch', HEADERS_SWITCH)
    await user.click(toggle)
    expect(confirm).toHaveBeenCalledWith('headers')
    await waitFor(() => expect(toggle).toBeChecked())
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(saved).toHaveLength(1))
    expect(JSON.parse(saved[0].header_override ?? '')).toEqual({
      '*': true,
      'X-Foo': 'bar',
    })
  })

  test('declining the confirmation leaves the header override untouched', async () => {
    const user = userEvent.setup()
    const saved: ChannelFormValues[] = []
    render(
      <QuickOptionsHarness
        values={{ header_override: '' }}
        confirm={() => Promise.resolve(false)}
        onSave={(values) => saved.push(values)}
      />
    )
    const toggle = screen.getByRole('switch', HEADERS_SWITCH)
    await user.click(toggle)
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(saved).toHaveLength(1))
    expect(toggle).not.toBeChecked()
    expect(saved[0].header_override).toBe('')
  })

  test('disabling removes the wildcard rule immediately without asking', async () => {
    const user = userEvent.setup()
    const confirm = vi.fn(() => Promise.resolve(true))
    const saved: ChannelFormValues[] = []
    render(
      <QuickOptionsHarness
        values={{ header_override: '{"*": true}' }}
        confirm={confirm}
        onSave={(values) => saved.push(values)}
      />
    )
    const toggle = screen.getByRole('switch', HEADERS_SWITCH)
    expect(toggle).toBeChecked()
    await user.click(toggle)
    expect(confirm).not.toHaveBeenCalled()
    expect(toggle).not.toBeChecked()
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(saved).toHaveLength(1))
    expect(saved[0].header_override).toBe('')
  })

  test('invalid header override JSON disables the switch and explains why', async () => {
    const user = userEvent.setup()
    const confirm = vi.fn(() => Promise.resolve(true))
    render(
      <QuickOptionsHarness
        values={{ header_override: '{"*": tru' }}
        confirm={confirm}
      />
    )
    const toggle = screen.getByRole('switch', HEADERS_SWITCH)
    expect(toggle).toHaveAttribute('aria-disabled', 'true')
    expect(toggle).not.toBeChecked()
    expect(
      screen.getByText('Fix the Request Header Override JSON first')
    ).toBeVisible()
    await user.click(toggle)
    expect(confirm).not.toHaveBeenCalled()
  })

  test('inline layout surfaces the warning as the toggle tooltip', () => {
    render(
      <QuickOptionsHarness
        layout='inline'
        confirm={() => Promise.resolve(true)}
      />
    )
    const toggle = screen.getByRole('switch', HEADERS_SWITCH)
    expect(toggle.closest('[title]')).toHaveAttribute(
      'title',
      'Enable when the upstream needs client information from Codex or Claude Code headers; may expose client information'
    )
  })
})

describe('body passthrough quick option', () => {
  test.each([
    { channelType: 1, enabled: true },
    { channelType: CHANNEL_TYPE_ADVANCED_CUSTOM, enabled: true },
    { channelType: CHANNEL_TYPE_ADVANCED_CUSTOM, enabled: false },
    { channelType: CHANNEL_TYPE_ADVANCED_CUSTOM, enabled: undefined },
  ])(
    'channel type $channelType preserves body passthrough $enabled through create, update and reload',
    ({ channelType, enabled }) => {
      const channel = channelSchema.parse({
        id: 42,
        name: 'Body passthrough channel',
        type: channelType,
        key: '',
        status: 1,
        created_time: 0,
        test_time: 0,
        response_time: 0,
        balance_updated_time: 0,
        setting: JSON.stringify({ pass_through_body_enabled: enabled }),
      })
      const values = transformChannelToFormDefaults(channel)
      const payloads = [
        transformFormDataToCreatePayload(values).channel,
        transformFormDataToUpdatePayload(values, channel.id),
      ]
      for (const payload of payloads) {
        expect(
          JSON.parse(payload.setting ?? '{}').pass_through_body_enabled
        ).toBe(enabled === true)
        expect(
          transformChannelToFormDefaults({ ...channel, ...payload })
            .pass_through_body_enabled
        ).toBe(enabled === true)
      }
    }
  )

  test('enabling asks for confirmation and disabling does not', async () => {
    const user = userEvent.setup()
    const confirm = vi.fn(() => Promise.resolve(true))
    render(<QuickOptionsHarness confirm={confirm} />)
    const toggle = screen.getByRole('switch', BODY_SWITCH)
    expect(toggle).not.toBeChecked()
    await user.click(toggle)
    expect(confirm).toHaveBeenCalledWith('body')
    await waitFor(() => expect(toggle).toBeChecked())
    await user.click(toggle)
    expect(toggle).not.toBeChecked()
    expect(confirm).toHaveBeenCalledTimes(1)
  })

  test('declining the confirmation keeps body passthrough off', async () => {
    const user = userEvent.setup()
    const saved: ChannelFormValues[] = []
    render(
      <QuickOptionsHarness
        confirm={() => Promise.resolve(false)}
        onSave={(values) => saved.push(values)}
      />
    )
    const toggle = screen.getByRole('switch', BODY_SWITCH)
    await user.click(toggle)
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(saved).toHaveLength(1))
    expect(toggle).not.toBeChecked()
    expect(saved[0].pass_through_body_enabled).toBe(false)
  })

  test('shows the consequence warning as the switch description', () => {
    render(<QuickOptionsHarness confirm={() => Promise.resolve(true)} />)
    expect(
      screen.getByText(
        'Preserve upstream-specific fields when API formats match; bypasses model redirect, parameter override and format conversion'
      )
    ).toBeVisible()
  })
})

describe('verified empty-stream waiver quick option', () => {
  const NO_CHARGE_SWITCH = { name: "Don't charge for verified empty streams" }

  test('enabling warns first, waives the charge only after the user confirms and shows the switch in the warning color', async () => {
    const user = userEvent.setup()
    const saved: ChannelFormValues[] = []
    render(
      <QuickOptionsHarness
        confirm={() => Promise.resolve(true)}
        onSave={(values) => saved.push(values)}
      />
    )
    const toggle = screen.getByRole('switch', NO_CHARGE_SWITCH)
    await user.click(toggle)
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent(
      'Waive charges for verified empty streams?'
    )
    expect(dialog).toHaveTextContent('confirmed zero upstream event count')
    expect(dialog).toHaveTextContent(
      'Timeouts, cancellations and pending tasks are excluded.'
    )
    expect(dialog).toHaveTextContent(
      'The upstream may still bill; you cover the loss yourself'
    )
    expect(toggle).not.toBeChecked()
    await user.click(
      screen.getByRole('button', { name: 'OK, I understand the risk of loss' })
    )
    await waitFor(() => expect(toggle).toBeChecked())
    expect(toggle).toHaveClass('data-checked:bg-warning')
    expect(screen.getByRole('switch', BODY_SWITCH)).not.toHaveClass(
      'data-checked:bg-warning'
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(saved).toHaveLength(1))
    expect(saved[0].no_charge_empty_failure).toBe(true)
  })

  test('Bedrock explains the Claude-only scope in the confirmation', async () => {
    const user = userEvent.setup()
    render(
      <QuickOptionsHarness
        channelType={33}
        layout='inline'
        confirm={() => Promise.resolve(true)}
      />
    )
    await user.click(screen.getByRole('switch', NO_CHARGE_SWITCH))
    expect(await screen.findByRole('alertdialog')).toHaveTextContent(
      'On Amazon Bedrock, only Claude streams qualify, not Nova.'
    )
  })

  test.each([2, 36, 38, 55, CHANNEL_TYPE_TASK_PLUGIN, 999])(
    'a saved waiver on unsupported or unknown type %s is removable, not silently cleared or offered anew',
    async (channelType) => {
      const user = userEvent.setup()
      const onSave = vi.fn()
      render(
        <QuickOptionsHarness
          channelType={channelType}
          values={{ no_charge_empty_failure: true }}
          confirm={() => Promise.resolve(true)}
          onSave={onSave}
        />
      )
      const toggle = screen.getByRole('switch', NO_CHARGE_SWITCH)
      expect(toggle).toBeChecked()
      expect(toggle).toHaveAccessibleDescription(/support is unconfirmed/)
      await user.click(toggle)
      expect(
        screen.queryByRole('switch', NO_CHARGE_SWITCH)
      ).not.toBeInTheDocument()
      await user.click(screen.getByRole('button', { name: 'Save' }))
      await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1))
      expect(onSave.mock.calls[0][0].no_charge_empty_failure).toBe(false)
    }
  )

  test('cancelling the warning keeps charging these failures', async () => {
    const user = userEvent.setup()
    render(<QuickOptionsHarness confirm={() => Promise.resolve(true)} />)
    const toggle = screen.getByRole('switch', NO_CHARGE_SWITCH)
    await user.click(toggle)
    await screen.findByRole('alertdialog')
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    )
    expect(toggle).not.toBeChecked()
  })

  test.each([
    { path: '/v1/messages', offered: true },
    { path: '/v1beta/models/{model}:generateContent', offered: true },
    { path: '/v1/images/generations', offered: false },
    { path: '/v1/realtime', offered: false },
  ])(
    'advanced custom route $path: waiver offered = $offered',
    ({ path, offered }) => {
      render(
        <QuickOptionsHarness
          channelType={CHANNEL_TYPE_ADVANCED_CUSTOM}
          values={{
            advanced_custom: JSON.stringify({
              advanced_routes: [{ incoming_path: path, upstream_path: path }],
            }),
          }}
          confirm={() => Promise.resolve(true)}
        />
      )
      expect(Boolean(screen.queryByRole('switch', NO_CHARGE_SWITCH))).toBe(
        offered
      )
    }
  )

  test('turning the waiver off takes effect without a warning', async () => {
    const user = userEvent.setup()
    render(
      <QuickOptionsHarness
        confirm={() => Promise.resolve(true)}
        values={{ no_charge_empty_failure: true }}
      />
    )
    const toggle = screen.getByRole('switch', NO_CHARGE_SWITCH)
    expect(toggle).toBeChecked()
    await user.click(toggle)
    expect(toggle).not.toBeChecked()
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  test.each([true, false])(
    'waiver %s survives create, update and reload, and is omitted from settings when off',
    (enabled) => {
      const channel = channelSchema.parse({
        id: 43,
        name: 'Empty failure channel',
        type: 14,
        key: '',
        status: 1,
        created_time: 0,
        test_time: 0,
        response_time: 0,
        balance_updated_time: 0,
        setting: JSON.stringify(
          enabled ? { no_charge_empty_failure: true } : {}
        ),
      })
      const values = transformChannelToFormDefaults(channel)
      expect(values.no_charge_empty_failure).toBe(enabled)
      const payloads = [
        transformFormDataToCreatePayload(values).channel,
        transformFormDataToUpdatePayload(values, channel.id),
      ]
      for (const payload of payloads) {
        const setting = JSON.parse(payload.setting ?? '{}')
        expect(setting.no_charge_empty_failure).toBe(enabled ? true : undefined)
        expect(
          transformChannelToFormDefaults({ ...channel, ...payload })
            .no_charge_empty_failure
        ).toBe(enabled)
      }
    }
  )
})

test('task plugin channels hide both passthrough switches', () => {
  render(
    <QuickOptionsHarness
      channelType={CHANNEL_TYPE_TASK_PLUGIN}
      confirm={() => Promise.resolve(true)}
    />
  )
  expect(screen.queryByRole('switch', BODY_SWITCH)).not.toBeInTheDocument()
  expect(screen.queryByRole('switch', HEADERS_SWITCH)).not.toBeInTheDocument()
  expect(
    screen.queryByRole('switch', {
      name: "Don't charge for verified empty streams",
    })
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('switch', { name: 'Auto-disable channel' })
  ).toBeInTheDocument()
})

describe('responses websocket quick option', () => {
  const WEBSOCKET_SWITCH = { name: 'Responses WebSocket' }

  test.each([
    1,
    57,
    CHANNEL_TYPE_ADVANCED_CUSTOM,
    CHANNEL_TYPE_SUB2API,
    CHANNEL_TYPE_NEW_API,
  ])('is offered for channel type %s', (channelType) => {
    render(
      <QuickOptionsHarness
        channelType={channelType}
        confirm={() => Promise.resolve(true)}
      />
    )
    expect(screen.getByRole('switch', WEBSOCKET_SWITCH)).toBeInTheDocument()
  })

  test.each([14, CHANNEL_TYPE_TASK_PLUGIN])(
    'is hidden for channel type %s',
    (channelType) => {
      render(
        <QuickOptionsHarness
          channelType={channelType}
          confirm={() => Promise.resolve(true)}
        />
      )
      expect(
        screen.queryByRole('switch', WEBSOCKET_SWITCH)
      ).not.toBeInTheDocument()
    }
  )
})

test.each([
  { base_url: 'https://ark.cn-beijing.volces.com', available: true },
  { base_url: 'doubao-coding-plan', available: false },
])(
  'VolcEngine quick options honor the selected discovery endpoint $base_url',
  ({ base_url, available }) => {
    render(
      <QuickOptionsHarness
        channelType={45}
        values={{ base_url }}
        confirm={() => Promise.resolve(true)}
      />
    )
    const toggle = screen.queryByRole('switch', {
      name: 'Detect model updates',
    })
    if (available) expect(toggle).toBeVisible()
    else expect(toggle).not.toBeInTheDocument()
  }
)
