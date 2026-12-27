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
import { render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { ModelCard } from '../components/model-card'
import { ModelPerfBadge } from '../components/model-perf-badge'
import type { PricingModel } from '../types'

const model: PricingModel = {
  id: 1,
  model_name:
    'provider/long-model-name-with-version-and-context-window-20261024',
  description: 'A readable model description.',
  quota_type: 0,
  model_ratio: 1,
  completion_ratio: 3,
  enable_groups: ['default'],
  output_modalities: ['text'],
}

describe('pricing readability layout', () => {
  it('shows the complete long model name without a line clamp', () => {
    render(<ModelCard model={model} onClick={vi.fn()} />)
    const heading = screen.getByRole('heading', { name: model.model_name })
    expect(heading).toHaveClass('font-mono', '[overflow-wrap:anywhere]')
    expect(heading).not.toHaveClass('line-clamp-2', 'truncate')
    expect(heading).toHaveAttribute('title', model.model_name)
  })

  it('limits a long description to three lines so the cards of a row stay level', () => {
    render(<ModelCard model={model} onClick={vi.fn()} />)
    expect(screen.getByText('A readable model description.')).toHaveClass(
      'line-clamp-3',
      'text-sm',
      'leading-6'
    )
  })

  it('wraps prices as whole items instead of clipping them', () => {
    render(<ModelCard model={model} onClick={vi.fn()} tokenUnit='M' />)
    const pricing = screen.getByRole('group', { name: 'Pricing' })
    expect(pricing).toHaveClass('flex-wrap')
    const units = within(pricing).getAllByText('/1M')
    expect(units).toHaveLength(2)
    for (const unit of units) {
      expect(unit.parentElement).toHaveClass('[overflow-wrap:anywhere]')
    }
  })

  it('keeps a dynamic price range and a long custom unit wrappable', () => {
    render(
      <ModelCard
        model={{
          ...model,
          billing_mode: 'tiered_expr',
          billing_expr:
            'u("mode") == "pro" ? tier("pro", u("count") * 987654321.12) : tier("std", u("count") * 123456789.12)',
          billing_usage_schema: {
            count: {
              type: 'number',
              unit: 'count',
              unitLabel: { en: 'custom-billable-output-with-a-long-unit-name' },
            },
            mode: { enum: ['std', 'pro'] },
          },
        }}
        onClick={vi.fn()}
      />
    )
    const unit = screen.getByText(
      '/custom-billable-output-with-a-long-unit-name'
    )
    expect(unit.parentElement).toHaveClass(
      'min-w-0',
      '[overflow-wrap:anywhere]'
    )
    expect(unit.parentElement).toHaveTextContent(' – ')
  })

  it('allows performance details to wrap rather than overflowing a narrow panel', () => {
    render(<ModelPerfBadge perf={undefined} />)
    const performance = screen.getByLabelText('Performance')
    expect(performance).toHaveClass('flex-wrap')
    expect(performance).toContainElement(
      screen.getByText('24 hourly buckets, including the current hour')
    )
  })
})
