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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useForm } from 'react-hook-form'
import { describe, expect, test } from 'vitest'

import { Form } from '@/components/ui/form'

import {
  CHANNEL_TYPE_NEW_API,
  CHANNEL_TYPE_SUB2API,
  CHANNEL_TYPE_TASK_PLUGIN,
} from '../../constants'
import { CHANNEL_TYPE_ADVANCED_CUSTOM } from '../../lib/advanced-custom'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  transformChannelToFormDefaults,
  transformFormDataToUpdatePayload,
  type ChannelFormValues,
} from '../../lib/channel-form'
import { channelSchema } from '../../types'
import { ChannelPassthroughSettings } from '../channel-passthrough-settings'

function Harness(props: {
  channelType?: number
  relaysRequests?: boolean
  values?: Partial<ChannelFormValues>
  onSave?: (values: ChannelFormValues) => void
}) {
  const channelType = props.channelType ?? 1
  const form = useForm<ChannelFormValues>({
    defaultValues: {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      type: channelType,
      ...props.values,
    },
  })
  return (
    <Form {...form}>
      <form onSubmit={form.handleSubmit((values) => props.onSave?.(values))}>
        <ChannelPassthroughSettings
          channelType={channelType}
          relaysRequests={props.relaysRequests ?? true}
          disabled={false}
          statuses={{ passthrough: 'idle', claudeRequests: 'idle' }}
        />
        <button type='submit'>Save</button>
      </form>
    </Form>
  )
}

const mode = (name: string) => screen.getByRole('radio', { name })
const CLAUDE_ERRORS = { name: "Keep the upstream's errors" }

describe('what a channel passes through', () => {
  test.each([
    [{}, 'Off'],
    [
      { header_override: '{"*": true, "X-Foo": "bar"}' },
      'Request headers only',
    ],
    [{ header_passthrough_enabled: true }, 'Request headers only'],
    [{ header_override: '{"X-Foo": "bar"}' }, 'Off'],
    [{ pass_through_body_enabled: true }, 'Request body only'],
    [
      { pass_through_body_enabled: true, header_override: '{"*": true}' },
      'Request headers and body',
    ],
  ])('stored settings %j show as "%s"', (values, name) => {
    render(<Harness values={values} />)
    expect(mode(name)).toBeChecked()
  })

  test('one choice switches headers and body together, keeps other header rules and explains the effects', async () => {
    const user = userEvent.setup()
    const saved: ChannelFormValues[] = []
    render(
      <Harness
        values={{ header_override: '{"X-Foo": "bar"}' }}
        onSave={(values) => saved.push(values)}
      />
    )
    expect(
      screen.queryByRole('list', { name: 'What changes' })
    ).not.toBeInTheDocument()

    await user.click(mode('Request headers and body'))
    const effects = screen.getByRole('list', { name: 'What changes' })
    expect(effects).toHaveTextContent('User-Agent and IP address')
    expect(effects).toHaveTextContent('Model redirect, system prompt')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(saved).toHaveLength(1))
    expect(saved[0].pass_through_body_enabled).toBe(true)
    expect(JSON.parse(saved[0].header_override ?? '')).toEqual({
      '*': true,
      'X-Foo': 'bar',
    })

    await user.click(mode('Off'))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(saved).toHaveLength(2))
    expect(saved[1].pass_through_body_enabled).toBe(false)
    expect(JSON.parse(saved[1].header_override ?? '')).toEqual({
      'X-Foo': 'bar',
    })
  })

  test('withheld header rules change through the flag and leave the hidden values alone', async () => {
    const user = userEvent.setup()
    const saved: ChannelFormValues[] = []
    render(
      <Harness
        values={{ header_override: '', header_passthrough_enabled: true }}
        onSave={(values) => saved.push(values)}
      />
    )
    await user.click(mode('Off'))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(saved).toHaveLength(1))
    expect(saved[0]).toMatchObject({
      header_override: '',
      header_passthrough_enabled: false,
    })
  })

  test('invalid header JSON locks the choice and says why', async () => {
    const user = userEvent.setup()
    render(<Harness values={{ header_override: '{"*": tru' }} />)
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Fix the Request Header Override JSON first'
    )
    await user.click(mode('Request headers and body'))
    expect(mode('Off')).toBeChecked()
  })

  test('an advanced custom channel warns that the body setting covers every route', () => {
    render(
      <Harness
        channelType={CHANNEL_TYPE_ADVANCED_CUSTOM}
        values={{ pass_through_body_enabled: true }}
      />
    )
    expect(
      screen.getByRole('list', { name: 'What changes' })
    ).toHaveTextContent('use the route-level switches instead')
  })

  test('a plugin channel without relay routes offers no pass-through unless one is still stored', () => {
    const { unmount } = render(
      <Harness channelType={CHANNEL_TYPE_TASK_PLUGIN} relaysRequests={false} />
    )
    expect(screen.queryByRole('radio')).not.toBeInTheDocument()
    unmount()
    render(
      <Harness
        channelType={CHANNEL_TYPE_TASK_PLUGIN}
        relaysRequests={false}
        values={{ pass_through_body_enabled: true }}
      />
    )
    expect(mode('Request body only')).toBeChecked()
  })
})

describe('request fields', () => {
  test('store is on by default and turning it off saves the removal', async () => {
    const user = userEvent.setup()
    const saved: ChannelFormValues[] = []
    render(<Harness onSave={(values) => saved.push(values)} />)
    const store = screen.getByRole('switch', { name: 'store' })
    expect(store).toBeChecked()
    expect(
      screen.getByRole('switch', { name: 'service_tier' })
    ).not.toBeChecked()
    await user.click(store)
    await user.click(screen.getByRole('switch', { name: 'service_tier' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(saved).toHaveLength(1))
    expect(saved[0]).toMatchObject({
      disable_store: true,
      allow_service_tier: true,
    })
  })

  test.each([
    [
      1,
      [
        'service_tier',
        'store',
        'safety_identifier',
        'include_obfuscation',
        'inference_geo',
      ],
    ],
    [14, ['service_tier', 'inference_geo', 'speed']],
    [43, []],
  ])('channel type %i offers %j', (channelType, names) => {
    render(<Harness channelType={channelType} />)
    const group = screen.queryByRole('group', { name: 'Fields to forward' })
    if (!names.length) {
      expect(group).not.toBeInTheDocument()
      return
    }
    if (!group) throw new Error('field group missing')
    expect(
      within(group)
        .getAllByRole('switch')
        .map((item) => item.closest('div')?.querySelector('code')?.textContent)
    ).toEqual(names)
  })

  test('the field switches disappear while the whole body passes through', async () => {
    const user = userEvent.setup()
    render(<Harness />)
    expect(screen.getByRole('switch', { name: 'store' })).toBeVisible()
    await user.click(mode('Request body only'))
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  })
})

describe('Claude-format requests', () => {
  test.each([14, CHANNEL_TYPE_SUB2API, CHANNEL_TYPE_NEW_API])(
    'type %i saves and reloads the upstream errors choice without touching pass-through',
    async (channelType) => {
      const user = userEvent.setup()
      const saved: ChannelFormValues[] = []
      render(
        <Harness
          channelType={channelType}
          onSave={(values) => saved.push(values)}
        />
      )
      await user.click(screen.getByRole('switch', CLAUDE_ERRORS))
      expect(mode('Off')).toBeChecked()
      await user.click(screen.getByRole('button', { name: 'Save' }))
      await waitFor(() => expect(saved).toHaveLength(1))
      const update = transformFormDataToUpdatePayload(saved[0], 42)
      expect(JSON.parse(update.setting ?? '{}')).toMatchObject({
        claude_native_passthrough: true,
        pass_through_body_enabled: false,
      })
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
    }
  )

  test('the beta query belongs to Anthropic channels and other providers have no Claude block', () => {
    const { unmount } = render(<Harness channelType={14} />)
    expect(
      screen.getByRole('switch', { name: 'Always add ?beta=true' })
    ).not.toBeChecked()
    unmount()
    render(<Harness channelType={1} />)
    expect(screen.queryByRole('switch', CLAUDE_ERRORS)).not.toBeInTheDocument()
  })
})
