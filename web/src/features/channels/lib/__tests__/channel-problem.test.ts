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
import { expect, test } from 'vitest'

import { channelSchema } from '../../types'
import {
  transformChannelToFormDefaults,
  transformFormDataToUpdatePayload,
  channelFormSchema,
} from '../channel-form'
import { channelProblem, withChannelFailures } from '../channel-problem'

function channel(values: object) {
  return channelSchema.parse({
    id: 1,
    name: 'Channel',
    type: 1,
    key: '',
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance: 0,
    balance_updated_time: 0,
    ...values,
  })
}
const stopped = (status_reason: string) =>
  channel({ status: 3, other_info: JSON.stringify({ status_reason }) })

test('a balance that was never queried is not reported as empty', () => {
  expect(channelProblem(channel({}))).toBeNull()
  expect(channelProblem(channel({ balance_updated_time: 5 }))).toBe('no_credit')
  expect(
    channelProblem(channel({ balance_updated_time: 5, balance: 2 }))
  ).toBeNull()
})

test.each([
  ['status_code=402, insufficient balance', 'no_credit'],
  ['预扣费额度失败，用户剩余额度: 0', 'no_credit'],
  ['status_code=401, Incorrect API key provided: invalid key', 'bad_key'],
  ['status_code=503, upstream overloaded', null],
])('an automatic shutdown for "%s" is explained as %s', (reason, problem) => {
  expect(channelProblem(stopped(reason))).toBe(problem)
})

test('damaged extra information never breaks the list', () => {
  expect(channelProblem(channel({ status: 3, other_info: '{oops' }))).toBeNull()
})

test('an enabled channel reports an upstream funding incident without a balance probe', () => {
  expect(channelProblem(channel({ upstream_balance_exhausted: true }))).toBe(
    'no_credit'
  )
  expect(
    channelProblem(channel({ upstream_balance_exhausted: false }))
  ).toBeNull()
})

test('only matched recent funding incidents are added to the list without changing the balance', () => {
  const rows = [
    channel({ id: 1 }),
    channel({ id: 2, balance: 9, balance_updated_time: 10 }),
    channel({ id: 3 }),
  ]
  const incidents = {
    metrics_available: true,
    channels: [1, 2, 99].map((channel_id) => ({
      channel_id,
      upstream_balance_exhausted: true,
      last_failure_at: 8,
    })),
  }
  const result = withChannelFailures(rows, incidents)
  expect(result.map(channelProblem)).toEqual(['no_credit', null, null])
  expect(rows.map(channelProblem)).toEqual([null, null, null])
  expect(result[0].balance_updated_time).toBe(0)
  expect(
    withChannelFailures(rows, { ...incidents, metrics_available: false })
  ).toEqual(rows)
})

test.each([0, 14, undefined])(
  'edits preserve the read version %s even if the list refreshes',
  (version) => {
    const row = channel({ version, group: 'default', models: 'qa-model' })
    const values = channelFormSchema.parse(transformChannelToFormDefaults(row))
    row.version = 32
    const payload = transformFormDataToUpdatePayload(
      { ...values, name: 'Changed' },
      row.id
    )
    if (version === undefined) {
      expect(payload).not.toHaveProperty('expected_version')
    } else expect(payload).toHaveProperty('expected_version', version)
  }
)
