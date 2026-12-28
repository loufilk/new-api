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
import type { LogOtherData } from '../types'

export type FailureLink = 'groups' | 'keys' | 'models' | 'wallet'

export type FailureReason = {
  title: string
  advice: string
  link?: FailureLink
}

const REASONS = {
  too_long: {
    title: 'Too long for this model',
    advice:
      'Shorten the conversation or the attachments, or switch to a model with a larger context.',
  },
  busy: {
    title: 'Too many requests at once',
    advice: 'Wait a moment and try again, or use a group with more capacity.',
    link: 'groups',
  },
  balance: {
    title: 'Balance used up',
    advice: 'Top up, then send it again.',
    link: 'wallet',
  },
  key: {
    title: 'API key unavailable',
    advice:
      'Check that the key is enabled, has not expired and is allowed to make this request.',
    link: 'keys',
  },
  restricted: {
    title: 'API key restrictions',
    advice: 'Check the permitted models and IP addresses for this key.',
    link: 'keys',
  },
  other: {
    title: 'Request failed',
    advice: 'Please try again later.',
  },
  canceled: {
    title: 'Cancelled',
    advice:
      'The client stopped this request. Retry if you still need a response.',
  },
  key_limit: {
    title: 'This key reached its limit',
    advice: 'Raise the limit of this key, or use another one.',
    link: 'keys',
  },
  blocked: {
    title: 'Blocked by content rules',
    advice: 'Reword the request. The same text will be blocked again.',
  },
  no_line: {
    title: 'No working line for this model',
    advice:
      'This group has no line for the model right now. Switch to another group.',
    link: 'groups',
  },
  model: {
    title: 'Model not available in this group',
    advice: 'Check the model name, or pick a group that offers it.',
    link: 'models',
  },
  timeout: {
    title: 'Timed out',
    advice:
      'The model took too long to answer. Try again, or send a shorter request.',
  },
  overloaded: {
    title: 'The model is overloaded',
    advice: 'Wait a minute and try again, or switch to another group.',
    link: 'groups',
  },
  empty: {
    title: 'The model returned nothing',
    advice: 'Try again. If it keeps happening, switch to another group.',
    link: 'groups',
  },
  thinking_signature: {
    title: 'Thinking history could not be verified',
    advice:
      'Start a new conversation, or resend the original thinking blocks and their signatures unchanged.',
  },
  bad_request: {
    title: 'The request was not accepted',
    advice:
      'Check the settings your tool sends and whether the conversation is too long. The same request will fail again.',
  },
  refused: {
    title: 'The request was refused',
    advice: 'Try another group. If it keeps happening, send us the request ID.',
    link: 'groups',
  },
  line: {
    title: 'Problem on our side',
    advice:
      'Your key is fine. Try again or switch to another group. If it keeps happening, send us the request ID.',
    link: 'groups',
  },
} satisfies Record<string, FailureReason>

type ReasonId = keyof typeof REASONS

const BY_KIND: Record<string, ReasonId> = {
  balance: 'balance',
  key_quota: 'key_limit',
  key: 'key',
  key_restricted: 'restricted',
  other: 'other',
  model: 'model',
  rate_limit: 'busy',
  context: 'too_long',
  content: 'blocked',
  request: 'bad_request',
  thinking_signature: 'thinking_signature',
  upstream: 'line',
  timeout: 'timeout',
  canceled: 'canceled',
}

const BY_CODE: Record<string, ReasonId> = {
  context_length_exceeded: 'too_long',
  string_above_max_length: 'too_long',
  request_too_large: 'too_long',
  rate_limit_exceeded: 'busy',
  rate_limit_error: 'busy',
  too_many_requests: 'busy',
  billing_account_admission_limit: 'busy',
  insufficient_user_quota: 'balance',
  pre_consume_token_quota_failed: 'key_limit',
  sensitive_words_detected: 'blocked',
  prompt_blocked: 'blocked',
  content_filter: 'blocked',
  content_policy_violation: 'blocked',
  get_channel_failed: 'no_line',
  'channel:no_available_key': 'no_line',
  model_not_found: 'model',
  unsupported_model: 'model',
  model_not_available: 'model',
  timeout_error: 'timeout',
  task_timeout: 'timeout',
  'channel:response_time_exceeded': 'timeout',
  overloaded: 'overloaded',
  model_overloaded: 'overloaded',
  empty_response: 'empty',
  // These describe the account behind the group, not the customer's own key.
  insufficient_quota: 'line',
  billing_hard_limit_reached: 'line',
  invalid_api_key: 'line',
}

const BY_STATUS: Record<number, ReasonId> = {
  401: 'line',
  402: 'line',
  403: 'refused',
  404: 'model',
  408: 'timeout',
  413: 'too_long',
  429: 'busy',
  503: 'overloaded',
  504: 'timeout',
  524: 'timeout',
  529: 'overloaded',
}

function reasonId(
  status: number,
  code: string | undefined,
  empty: boolean
): ReasonId | null {
  if (empty) return 'empty'
  if (code && Object.hasOwn(BY_CODE, code)) return BY_CODE[code]
  if (Object.hasOwn(BY_STATUS, status)) return BY_STATUS[status]
  if (status >= 500) return 'line'
  if (status >= 400) return 'bad_request'
  return null
}

/** Why a request failed and what the customer can do, or null when unknown. */
export function explainFailure(
  other: LogOtherData | null,
  content?: string,
  errorKind?: string
): FailureReason | null {
  if (errorKind && Object.hasOwn(BY_KIND, errorKind)) {
    if (errorKind === 'upstream' && other?.empty_failure) return REASONS.empty
    return REASONS[BY_KIND[errorKind]]
  }
  const fromContent = Number(/status_code=(\d{3})/.exec(content ?? '')?.[1])
  const id = reasonId(
    other?.status_code || fromContent || 0,
    other?.error_code,
    other?.empty_failure === true
  )
  return id ? REASONS[id] : null
}
