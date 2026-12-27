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

/**
 * The server refuses to turn some features on before the values they need are
 * stored. A switch that goes on is therefore saved after everything else, and
 * one that goes off before it.
 */
export function inSaveOrder<T>(
  updates: readonly T[],
  valueOf: (update: T) => unknown
): T[] {
  const isSwitch = (update: T) => typeof valueOf(update) === 'boolean'
  return [
    ...updates.filter((update) => valueOf(update) === false),
    ...updates.filter((update) => !isSwitch(update)),
    ...updates.filter((update) => valueOf(update) === true),
  ]
}
