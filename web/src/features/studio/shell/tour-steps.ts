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
export type TourStep = {
  /** `data-tour` value of the element to point at. */
  target: string
  /** Page the element lives on. */
  route?: '/studio' | '/studio/image'
  title: string
  body: string
}

export const DESKTOP_TOUR: TourStep[] = [
  {
    target: 'nav',
    title: 'Navigation',
    body: 'Every area of the studio is one click away in the left navigation.',
  },
  {
    target: 'nav-image',
    title: 'Start creating',
    body: 'Start from Image or Video.',
  },
  {
    target: 'composer',
    route: '/studio/image',
    title: 'Describe what you want',
    body: 'Write the prompt, add reference images, then choose a model and its parameters here.',
  },
  {
    target: 'cost',
    route: '/studio/image',
    title: 'Check the estimated cost',
    body: 'The estimated cost is shown before you generate.',
  },
  {
    target: 'tasks',
    title: 'Follow your tasks',
    body: 'Progress and failed tasks are listed under Tasks in the top right.',
  },
  {
    target: 'balance',
    title: 'Balance and assets',
    body: 'The balance is shared with the Wanchuan main site, and results are saved to Assets.',
  },
]

export const MOBILE_TOUR: TourStep[] = [
  {
    target: 'nav-mobile',
    title: 'Navigation',
    body: 'Switch between areas with the bar at the bottom.',
  },
  {
    target: 'nav-image',
    title: 'Start creating',
    body: 'Start from Image or Video.',
  },
  {
    target: 'tasks',
    title: 'Follow your tasks',
    body: 'Progress and failed tasks are listed under Tasks in the top right.',
  },
  {
    target: 'nav-assets',
    title: 'Assets',
    body: 'Results are saved to Assets.',
  },
]
