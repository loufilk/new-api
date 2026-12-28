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

import { usageLogSchema } from '../../data/schema'
import { explainFailure } from '../failure-reason'

test('the server classification wins over an ambiguous upstream balance code', () => {
  const log = usageLogSchema.parse({
    id: 1,
    user_id: 2,
    created_at: 3,
    type: 5,
    content: '',
    error_kind: 'upstream',
  })
  expect(log.error_kind).toBe('upstream')
  expect(
    explainFailure(
      { status_code: 403, error_code: 'insufficient_user_quota' },
      log.content,
      log.error_kind
    )?.link
  ).toBe('groups')
  expect(explainFailure(null, '', 'balance')?.link).toBe('wallet')
  expect(explainFailure(null, '', 'key_quota')?.link).toBe('keys')
  expect(explainFailure(null, '', 'context')?.title).toBe(
    'Too long for this model'
  )
  expect(explainFailure({ status_code: 408 }, '', 'unknown')?.title).toBe(
    'Timed out'
  )
  expect(explainFailure({ status_code: 429 }, '')?.link).toBe('groups')
})

test('all known server reasons are handled without showing provider diagnostics', () => {
  for (const kind of [
    'balance',
    'key_quota',
    'key',
    'key_restricted',
    'model',
    'rate_limit',
    'context',
    'content',
    'request',
    'thinking_signature',
    'upstream',
    'timeout',
    'canceled',
    'other',
  ]) {
    const reason = explainFailure(
      { status_code: 402, error_code: 'insufficient_user_quota' },
      'balance of internal-provider',
      kind
    )
    expect(reason?.advice).toBeTruthy()
    expect(JSON.stringify(reason)).not.toContain('internal-provider')
    if (kind !== 'balance') expect(reason?.link).not.toBe('wallet')
  }
})

test('an invalid thinking history gives a recovery step without repeating the diagnostic', () => {
  const reason = explainFailure(
    { status_code: 400 },
    'internal-provider sample',
    'thinking_signature'
  )
  expect(reason?.title).toBe('Thinking history could not be verified')
  expect(reason?.advice).toContain('original thinking blocks')
  expect(reason?.link).toBeUndefined()
  expect(JSON.stringify(reason)).not.toContain('internal-provider')
})
