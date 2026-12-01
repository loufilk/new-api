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
/** Token written into the prompt for the n-th attached reference (1-based). */
export function mentionToken(position: number): string {
  return `@Image ${position}`
}

/**
 * Start of the `@` the user is typing at the caret, or null when the caret is
 * not inside a reference mention.
 */
export function findMentionStart(text: string, caret: number): number | null {
  const match = /@[^\s@]*$/.exec(text.slice(0, caret))
  return match ? match.index : null
}

/** Replace the `@...` being typed with the token of the picked reference. */
export function insertMention(
  text: string,
  start: number,
  caret: number,
  position: number
): { text: string; caret: number } {
  const inserted = `${mentionToken(position)} `
  return {
    text: text.slice(0, start) + inserted + text.slice(caret),
    caret: start + inserted.length,
  }
}
