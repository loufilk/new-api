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
import * as z from 'zod'

import {
  formatJsonForTextarea,
  normalizeJsonString,
  validateJsonString,
} from '../utils'

/** How one setting that is stored as JSON text is shown as a form. */
export type JsonFormat<Content> = {
  /** Undefined when a form could not show everything the text says. */
  read: (text: string) => Content | undefined
  /** Keeps mistakes in the text, so that `problem` finds them. */
  write: (content: Content) => string
  /** What has to be corrected before saving, as a translation key. */
  problem: (text: string) => string | undefined
}

/** The text of such a setting in a form's schema. */
export const jsonSetting = (format: Pick<JsonFormat<unknown>, 'problem'>) =>
  z.string().superRefine((text, ctx) => {
    const message = format.problem(text)
    if (message) ctx.addIssue({ code: 'custom', message })
  })

/** What is stored. The server refuses an empty text for some settings. */
export function storedJson(text: string, empty: '{}' | '[]') {
  if (mustKeepOriginalJson(text)) return text.trim()
  const stored = normalizeJsonString(text)
  return stored === '' || stored === 'null' ? empty : stored
}

type JsonObject = Record<string, unknown>

const WRONG_STRUCTURE =
  'The code does not have the structure this setting needs.'
const INCOMPLETE_ROW = 'Fill in every row, or delete the ones you do not need.'
const REPEATED_MODEL = 'Each model can only be listed once.'

function isObject(value: unknown): value is JsonObject {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
}

/** `JSON.parse` silently keeps only the last of two equal names. */
function hasRepeatedNames(text: string) {
  const open: Array<Set<string> | null> = []
  for (const [token, name, colon] of text.matchAll(
    /("(?:[^"\\]|\\.)*")\s*(:)?|[[\]{}]/g
  )) {
    if (token === '{') open.push(new Set())
    else if (token === '[') open.push(null)
    else if (token === '}' || token === ']') open.pop()
    else if (colon) {
      const names = open.at(-1)
      const parsed = JSON.parse(name) as string
      if (names?.has(parsed)) return true
      names?.add(parsed)
    }
  }
  return false
}

// Parsing to a JS number can silently round an integer provided by a newer
// server. Strings containing digits are not numeric tokens.
function hasUnsafeNumber(text: string) {
  const tokens = /"(?:[^"\\]|\\.)*"|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g
  for (const [token] of text.matchAll(tokens)) {
    if (token.startsWith('"')) continue
    const n = Number(token)
    if (
      !Number.isFinite(n) ||
      (Number.isInteger(n) && !Number.isSafeInteger(n))
    ) {
      return true
    }
  }
  return false
}

function mustKeepOriginalJson(text: string) {
  try {
    return hasRepeatedNames(text) || hasUnsafeNumber(text)
  } catch {
    return true
  }
}

export function formatModelJson(text: string) {
  if (!text) return ''
  return mustKeepOriginalJson(text) ? text : formatJsonForTextarea(text)
}

/** An empty setting and `null` mean the same as `{}` or `[]`. */
function parse(text: string, empty: unknown): unknown {
  return text.trim() ? (JSON.parse(text) ?? empty) : empty
}

/** Reads the text with `convert`, which returns undefined for other shapes. */
function readWith<Content>(
  text: string,
  empty: unknown,
  convert: (value: unknown) => Content | undefined
): Content | undefined {
  try {
    const value = parse(text, empty)
    return mustKeepOriginalJson(text) ? undefined : convert(value)
  } catch {
    return undefined
  }
}

/** The same layout as `JSON.stringify(value, null, 2)`, with repeated names. */
function writeObject(entries: Array<[name: string, json: string]>) {
  if (entries.length === 0) return '{}'
  const lines = entries.map(([name, json]) =>
    `${JSON.stringify(name)}: ${json}`.replaceAll('\n', '\n  ')
  )
  return `{\n  ${lines.join(',\n  ')}\n}`
}

const writeJson = (value: unknown) => JSON.stringify(value, null, 2)

/** Checks an object whose names must be filled in and different. */
function objectProblem(
  text: string,
  repeated: string,
  check: (value: JsonObject) => string | undefined
) {
  const syntax = validateJsonString(text)
  if (!syntax.valid) return syntax.message
  const value = parse(text, {})
  if (!isObject(value)) return WRONG_STRUCTURE
  if (Object.keys(value).some((name) => !name.trim())) return INCOMPLETE_ROW
  return hasRepeatedNames(text) ? repeated : check(value)
}

// ---------------------------------------------------------------------------
// One value per model
// ---------------------------------------------------------------------------

/** The name of the entry for all models that are not listed. */
const DEFAULT_MODEL = 'default'

export type ModelValueRow = {
  id: number
  model: string
  value: string
  /** The row for all other models. It is always shown and has no name field. */
  isDefault?: boolean
}

export type ModelValues = ModelValueRow[]

export const nextRowId = (rows: Array<{ id: number }>) =>
  Math.max(-1, ...rows.map((row) => row.id)) + 1

function readModelValues(
  value: unknown,
  toText: (value: unknown) => string | undefined
): ModelValues | undefined {
  if (!isObject(value)) return undefined
  const rows: ModelValues = []
  for (const [model, entry] of Object.entries(value)) {
    const text = toText(entry)
    if (text === undefined) return undefined
    rows.push({
      id: rows.length,
      model,
      value: text,
      isDefault: model === DEFAULT_MODEL,
    })
  }
  if (!rows.some((row) => row.isDefault)) {
    rows.push({
      id: rows.length,
      model: DEFAULT_MODEL,
      value: '',
      isDefault: true,
    })
  }
  return rows
}

function writeModelValues(
  rows: ModelValues,
  toJson: (value: string) => string
) {
  return writeObject(
    rows
      .filter((row) =>
        row.isDefault ? row.value.trim() : row.model.trim() || row.value.trim()
      )
      .map((row) => [row.model.trim(), toJson(row.value.trim())])
  )
}

const isWholeNumber = (value: unknown) =>
  Number.isSafeInteger(value) && Number(value) >= 0

const isWholeNumberText = (text: string) =>
  /^\d+$/.test(text.trim()) && isWholeNumber(Number(text))

export const maxTokensFormat: JsonFormat<ModelValues> = {
  read: (text) =>
    readWith(text, {}, (value) =>
      readModelValues(value, (entry) => {
        if (typeof entry === 'number') return String(entry)
        // A number in quotes looks right in a form, but cannot be saved.
        return typeof entry === 'string' && !isWholeNumberText(entry)
          ? entry
          : undefined
      })
    ),
  write: (rows) =>
    writeModelValues(rows, (value) =>
      isWholeNumberText(value) ? String(Number(value)) : JSON.stringify(value)
    ),
  problem: (text) =>
    objectProblem(text, REPEATED_MODEL, (value) => {
      const entries = Object.values(value)
      if (entries.includes('')) return INCOMPLETE_ROW
      return entries.every(isWholeNumber)
        ? undefined
        : 'Enter whole numbers, 0 or more.'
    }),
}

export const GEMINI_VERSIONS = ['v1', 'v1beta', 'v1alpha']

export const geminiVersionsFormat: JsonFormat<ModelValues> = {
  read: (text) =>
    readWith(text, {}, (value) =>
      readModelValues(value, (entry) =>
        typeof entry === 'string' ? entry : undefined
      )
    ),
  write: (rows) => writeModelValues(rows, (value) => JSON.stringify(value)),
  problem: (text) =>
    objectProblem(text, REPEATED_MODEL, (value) => {
      const entries = Object.values(value)
      if (entries.includes('')) return INCOMPLETE_ROW
      return entries.every(
        (entry) => typeof entry === 'string' && GEMINI_VERSIONS.includes(entry)
      )
        ? undefined
        : 'The version must be v1, v1beta or v1alpha.'
    }),
}

// ---------------------------------------------------------------------------
// Request headers per model
// ---------------------------------------------------------------------------

export type ModelHeaderRow = {
  id: number
  model: string
  header: string
  /** Separated by commas, as in the request. */
  value: string
  /** How `value` was stored, kept as long as it is not edited. */
  stored?: { value: string; list: string[] }
}

const isTextList = (value: unknown): value is string[] =>
  Array.isArray(value) && value.every((item) => typeof item === 'string')

/** Any other name makes every request to the model fail. */
export const isHeaderName = (name: string) => /^[\w!#$%&'*+.^`|~-]+$/.test(name)

function validHeaderValue(value: string) {
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i)
    if ((code < 32 && code !== 9) || code === 127) return false
  }
  return true
}

const splitHeaderValue = (value: string) =>
  value
    .split(',')
    .map((item) => item.trim())
    .filter(Boolean)

export const modelHeadersFormat: JsonFormat<ModelHeaderRow[]> = {
  read: (text) =>
    readWith(text, {}, (value) => {
      if (!isObject(value)) return undefined
      const rows: ModelHeaderRow[] = []
      for (const [model, headers] of Object.entries(value)) {
        if (!isObject(headers) || Object.keys(headers).length === 0) {
          return undefined
        }
        for (const [header, list] of Object.entries(headers)) {
          if (!isTextList(list)) return undefined
          const joined = list.join(', ')
          rows.push({
            id: rows.length,
            model,
            header,
            value: joined,
            stored: { value: joined, list },
          })
        }
      }
      return rows
    }),
  write: (rows) => {
    const models = new Map<string, Array<[string, string]>>()
    for (const row of rows) {
      const model = row.model.trim()
      const header = row.header.trim()
      if (!model && !header && !row.value.trim()) continue
      const list =
        row.stored?.value === row.value
          ? row.stored.list
          : splitHeaderValue(row.value)
      const headers = models.get(model) ?? []
      headers.push([header, writeJson(list)])
      models.set(model, headers)
    }
    return writeObject(
      [...models].map(([model, headers]) => [model, writeObject(headers)])
    )
  },
  problem: (text) =>
    objectProblem(
      text,
      'Each header can only be listed once for a model.',
      (value) => {
        for (const headers of Object.values(value)) {
          if (!isObject(headers)) return WRONG_STRUCTURE
          const names = new Set<string>()
          for (const [header, list] of Object.entries(headers)) {
            if (names.has(header.toLowerCase())) {
              return 'Each header can only be listed once for a model.'
            }
            names.add(header.toLowerCase())
            if (!isTextList(list) || !list.every(validHeaderValue)) {
              return WRONG_STRUCTURE
            }
            if (!header || list.every((item) => !item.trim())) {
              return INCOMPLETE_ROW
            }
            if (!isHeaderName(header)) {
              return 'Header names cannot contain spaces or special characters.'
            }
          }
        }
        return undefined
      }
    ),
}

// ---------------------------------------------------------------------------
// Lists, one entry per line
// ---------------------------------------------------------------------------

const toLines = (value: unknown) =>
  isTextList(value) && value.every((item) => !item.includes('\n'))
    ? value.join('\n')
    : undefined

const fromLines = (lines: string) =>
  lines
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)

export const linesFormat: JsonFormat<string> = {
  read: (text) => readWith(text, [], toLines),
  write: (lines) => writeJson(fromLines(lines)),
  problem: (text) => {
    const syntax = validateJsonString(text)
    if (!syntax.valid) return syntax.message
    return isTextList(parse(text, [])) ? undefined : WRONG_STRUCTURE
  },
}

// ---------------------------------------------------------------------------
// Gemini safety levels
// ---------------------------------------------------------------------------

export const SAFETY_LEVELS = [
  { value: 'OFF', label: 'Filter off' },
  { value: 'BLOCK_NONE', label: 'Block nothing' },
  { value: 'BLOCK_ONLY_HIGH', label: 'Block high risk only' },
  { value: 'BLOCK_MEDIUM_AND_ABOVE', label: 'Block medium risk and above' },
  { value: 'BLOCK_LOW_AND_ABOVE', label: 'Block low risk and above' },
  { value: 'HARM_BLOCK_THRESHOLD_UNSPECIFIED', label: "Google's default" },
]

export const SAFETY_CATEGORIES = [
  { value: 'HARM_CATEGORY_HARASSMENT', label: 'Harassment' },
  { value: 'HARM_CATEGORY_HATE_SPEECH', label: 'Hate speech' },
  { value: 'HARM_CATEGORY_SEXUALLY_EXPLICIT', label: 'Sexual content' },
  { value: 'HARM_CATEGORY_DANGEROUS_CONTENT', label: 'Dangerous content' },
]

/** A category without a level keeps its place, so that undoing is exact. */
export type SafetyLevels = Array<{ category: string; level: string | null }>

export const safetyFormat: JsonFormat<SafetyLevels> = {
  read: (text) =>
    readWith(text, {}, (value) => {
      if (!isObject(value)) return undefined
      const levels = Object.entries(value)
      return levels.every(([, level]) => typeof level === 'string')
        ? levels.map(([category, level]) => ({
            category,
            level: level as string,
          }))
        : undefined
    }),
  write: (levels) =>
    writeObject(
      levels
        .filter((entry) => entry.level !== null)
        .map((entry) => [entry.category, JSON.stringify(entry.level)])
    ),
  problem: (text) =>
    objectProblem(text, WRONG_STRUCTURE, (value) =>
      Object.values(value).every(
        (level) =>
          level === '' || SAFETY_LEVELS.some((known) => known.value === level)
      )
        ? undefined
        : 'Choose a safety level from the list.'
    ),
}

export const safetyLevel = (levels: SafetyLevels, category: string) =>
  levels.find((entry) => entry.category === category)?.level || null

export function withSafetyLevel(
  levels: SafetyLevels,
  category: string,
  level: string | null
): SafetyLevels {
  return levels.some((entry) => entry.category === category)
    ? levels.map((entry) =>
        entry.category === category ? { category, level } : entry
      )
    : [...levels, { category, level }]
}

// ---------------------------------------------------------------------------
// Which chat requests are converted to the Responses format
// ---------------------------------------------------------------------------

export type ConversionRule = {
  enabled: boolean
  allChannels: boolean
  channelIds: number[]
  channelTypes: number[]
  /** Regular expressions, one per line. */
  models: string
  /** The rule as it was stored, with settings this page does not know. */
  stored: JsonObject
}

const readFlag = (value: unknown) =>
  value === undefined || typeof value === 'boolean' ? value === true : undefined

function readNumbers(value: unknown) {
  if (value === undefined || value === null) return []
  return Array.isArray(value) && value.every(Number.isSafeInteger)
    ? (value as number[])
    : undefined
}

function readConversionRule(value: unknown): ConversionRule | undefined {
  if (!isObject(value)) return undefined
  const enabled = readFlag(value.enabled)
  const allChannels = readFlag(value.all_channels)
  const channelIds = readNumbers(value.channel_ids)
  const channelTypes = readNumbers(value.channel_types)
  const models = toLines(value.model_patterns ?? [])
  if (
    enabled === undefined ||
    allChannels === undefined ||
    channelIds === undefined ||
    channelTypes === undefined ||
    models === undefined
  ) {
    return undefined
  }
  return {
    enabled,
    allChannels,
    channelIds,
    channelTypes,
    models,
    stored: value,
  }
}

export const conversionRuleFormat: JsonFormat<ConversionRule> = {
  read: (text) => readWith(text, {}, readConversionRule),
  write: (rule) => {
    const next = { ...rule.stored }
    const set = (name: string, value: boolean | unknown[]) => {
      const isUnset = Array.isArray(value) ? value.length === 0 : !value
      // Leaving out what was not there keeps an undone change invisible.
      if (!isUnset || (rule.stored[name] ?? undefined) !== undefined) {
        next[name] = value
      }
    }
    set('enabled', rule.enabled)
    set('all_channels', rule.allChannels)
    set('channel_ids', rule.channelIds)
    set('channel_types', rule.channelTypes)
    if (rule.models !== toLines(rule.stored.model_patterns ?? [])) {
      set('model_patterns', fromLines(rule.models))
    }
    return writeJson(next)
  },
  problem: (text) => {
    const syntax = validateJsonString(text)
    if (!syntax.valid) return syntax.message
    return !hasRepeatedNames(text) && readConversionRule(parse(text, {}))
      ? undefined
      : WRONG_STRUCTURE
  },
}
