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
'use client'

import { memo, useMemo, useState, type ReactNode } from 'react'
import { getMarkdown, parseMarkdownToStructure } from 'stream-markdown-parser'

import { cn } from '@/lib/utils'

import { getMarkdownContent, parseResponseContent } from './response-content'
import {
  beginRun,
  createFadeState,
  endRun,
  FADE_HYDRATION_THRESHOLD,
  type FadeState,
} from './response-fade'
import { renderChildren, renderFootnotes } from './response-renderer'
import type { ResponseProps } from './response-types'

const DEFAULT_PARSER_ID = 'new-api-response'
const MAX_PARSED_MARKDOWN_CHARS = 20_000
type MarkdownInstance = ReturnType<typeof getMarkdown>

const markdownByParserId = new Map<string, MarkdownInstance>()

function getCachedMarkdown(parserId: string): MarkdownInstance {
  const cached = markdownByParserId.get(parserId)
  if (cached != null) {
    return cached
  }
  const markdown = getMarkdown(parserId)
  markdownByParserId.set(parserId, markdown)
  return markdown
}

function renderResponse(
  content: string,
  parsedContent: ReturnType<typeof parseResponseContent>,
  shouldAnimate: boolean,
  previous: FadeState
) {
  const fadeState: FadeState = {
    ...previous,
    active: new Map(previous.active),
    pending: null,
  }
  let renderedContent: ReactNode
  let footnotes: ReactNode
  if (parsedContent.bodyNodes.length > 0) {
    if (shouldAnimate) {
      const suppress =
        fadeState.firstRun && content.length > FADE_HYDRATION_THRESHOLD
      const run = beginRun(fadeState, suppress)
      renderedContent = renderChildren(parsedContent.bodyNodes, run)
      footnotes = renderFootnotes(parsedContent.footnotes, run)
      endRun(run)
    } else {
      renderedContent = renderChildren(parsedContent.bodyNodes)
      footnotes = renderFootnotes(parsedContent.footnotes)
    }
  } else {
    renderedContent = content
    footnotes = renderFootnotes(parsedContent.footnotes)
  }
  return {
    content,
    parsedContent,
    shouldAnimate,
    renderedContent,
    footnotes,
    fadeState,
  }
}

export const Response = memo((props: ResponseProps) => {
  const content = getMarkdownContent(props.children)
  const isFinal = props.final ?? true
  const shouldAnimate = !isFinal
  const parserId = props.parserId ?? DEFAULT_PARSER_ID
  const markdown = getCachedMarkdown(parserId)
  const shouldParseMarkdown = content.length <= MAX_PARSED_MARKDOWN_CHARS

  const nodes = useMemo(() => {
    if (!shouldParseMarkdown) {
      return []
    }

    return parseMarkdownToStructure(content, markdown, {
      final: isFinal,
      validateLink: markdown.options.validateLink,
    })
  }, [content, isFinal, markdown, shouldParseMarkdown])
  const parsedContent = useMemo(() => parseResponseContent(nodes), [nodes])

  const [rendered, setRendered] = useState(() =>
    renderResponse(content, parsedContent, shouldAnimate, createFadeState())
  )
  if (
    rendered.content !== content ||
    rendered.parsedContent !== parsedContent ||
    rendered.shouldAnimate !== shouldAnimate
  ) {
    setRendered(
      renderResponse(content, parsedContent, shouldAnimate, rendered.fadeState)
    )
  }

  return (
    <div
      className={cn(
        'size-full min-w-0 text-pretty [&>*:first-child]:mt-0 [&>*:last-child]:mb-0',
        props.className
      )}
    >
      {rendered.renderedContent}
      {rendered.footnotes}
    </div>
  )
})

Response.displayName = 'Response'
