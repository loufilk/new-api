import { beforeEach, describe, expect, test, vi } from 'vitest'

import { getPricing } from '@/features/pricing/api'
import { api } from '@/lib/api'

import { loadStudioCatalog } from '../catalog'

vi.mock('@/features/pricing/api', () => ({ getPricing: vi.fn() }))
vi.mock('@/lib/api', () => ({ api: { get: vi.fn() } }))

function pricingModel(
  name: string,
  endpoints: string[],
  price?: number
): Record<string, unknown> {
  return {
    model_name: name,
    supported_endpoint_types: endpoints,
    quota_type: price === undefined ? 0 : 1,
    model_price: price,
    description: `${name} description`,
    vendor_name: 'vendor',
  }
}

function account(
  groups: { name: string; ratio: number }[],
  modelsByGroup: Record<string, string[]>
) {
  vi.mocked(api.get).mockResolvedValue({
    data: { success: true, data: { groups, models_by_group: modelsByGroup } },
  })
}

beforeEach(() => {
  vi.mocked(getPricing).mockResolvedValue({
    success: true,
    data: [
      pricingModel('gpt-image-2', ['image-generation'], 0.04),
      pricingModel('wan-video', ['openai-video']),
      pricingModel('gpt-mini', ['openai']),
      pricingModel('gpt-large', ['openai']),
      pricingModel('hidden-image', ['image-generation'], 1),
    ],
  } as never)
})

describe('studio model catalog', () => {
  test('lists the image and video models the account groups can route, read with the session', async () => {
    account(
      [
        { name: 'default', ratio: 1 },
        { name: 'video', ratio: 2.5 },
      ],
      { default: ['gpt-image-2', 'gpt-large'], video: ['wan-video'] }
    )

    const catalog = await loadStudioCatalog('default')

    expect(api.get).toHaveBeenCalledWith(
      '/api/user/playground/bootstrap',
      expect.anything()
    )
    expect(catalog.models).toEqual([
      expect.objectContaining({
        name: 'gpt-image-2',
        kind: 'image',
        group: 'default',
        requestPriceUSD: 0.04,
      }),
      expect.objectContaining({
        name: 'wan-video',
        kind: 'video',
        group: 'video',
        requestPriceUSD: null,
      }),
    ])
  })

  test("prefers the account's own group, then the cheapest group that routes the model", async () => {
    account(
      [
        { name: 'premium', ratio: 3 },
        { name: 'budget', ratio: 0.5 },
        { name: 'default', ratio: 1 },
      ],
      {
        premium: ['gpt-image-2'],
        budget: ['gpt-image-2'],
        default: [],
      }
    )

    const cheapest = await loadStudioCatalog('default')
    expect(cheapest.models[0]).toMatchObject({
      group: 'budget',
      requestPriceUSD: 0.02,
    })

    const own = await loadStudioCatalog('premium')
    expect(own.models[0]).toMatchObject({
      group: 'premium',
      requestPriceUSD: 0.12,
    })
  })

  test('picks a small chat model for the prompt assistant, or none', async () => {
    account([{ name: 'default', ratio: 1 }], {
      default: ['gpt-large', 'gpt-mini'],
    })
    expect((await loadStudioCatalog('default')).assistant).toEqual({
      model: 'gpt-mini',
      group: 'default',
    })

    account([{ name: 'default', ratio: 1 }], { default: ['gpt-image-2'] })
    expect((await loadStudioCatalog('default')).assistant).toBeNull()
  })

  test('a media model that also lists the chat endpoint is never the prompt assistant', async () => {
    vi.mocked(getPricing).mockResolvedValue({
      success: true,
      data: [
        pricingModel('minimax-h3', ['openai', 'openai-video']),
        pricingModel('nano-banana-2', ['openai', 'image-generation']),
        pricingModel('gpt-5.6-luna', ['openai']),
      ],
    } as never)
    account([{ name: 'default', ratio: 1 }], {
      default: ['minimax-h3', 'nano-banana-2', 'gpt-5.6-luna'],
    })

    const catalog = await loadStudioCatalog('default')

    expect(catalog.assistant).toEqual({
      model: 'gpt-5.6-luna',
      group: 'default',
    })
    expect(catalog.models.map((model) => model.name)).toEqual([
      'minimax-h3',
      'nano-banana-2',
    ])
  })

  test('an account without usable groups gets an empty catalog', async () => {
    account([], {})
    expect(await loadStudioCatalog('default')).toEqual({
      models: [],
      assistant: null,
    })
  })
})
