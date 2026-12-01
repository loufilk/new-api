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
/** The value when it is offered (or nothing is), else the first offered one. */
export function snapChoice<T>(value: T, options: T[]): T {
  if (options.length === 0 || options.includes(value)) return value
  return options[0]
}

/** Stored model when usable, else the first favourite, else the first model. */
export function pickStudioModel<M extends { name: string }>(
  models: M[],
  stored: string,
  favorites: string[]
): M | null {
  return (
    models.find((model) => model.name === stored) ??
    models.find((model) => favorites.includes(model.name)) ??
    models[0] ??
    null
  )
}
