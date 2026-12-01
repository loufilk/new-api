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
import type {
  StudioCanvasDocument,
  StudioCanvasNodeKind,
  StudioTemplate,
} from '../types'

type Step = { kind: StudioCanvasNodeKind; title: string; text: string }

/** A left-to-right chain: every step feeds the next one. */
function chain(id: string, ratio: string, steps: Step[]): StudioCanvasDocument {
  const nodes = steps.map((step, index) => ({
    id: `${id}-node-${index + 1}`,
    type: step.kind,
    position: { x: index * 360, y: 0 },
    data: {
      kind: step.kind,
      title: step.title,
      text: step.text,
      model: '',
      ratio: step.kind === 'video' && ratio === 'auto' ? '16:9' : ratio,
      resolution: step.kind === 'video' ? '720p' : '1k',
      duration: 5,
      audio: false,
    },
  }))
  const edges = nodes.slice(1).map((node, index) => ({
    id: `${id}-edge-${index + 1}`,
    source: nodes[index].id,
    target: node.id,
  }))
  return { nodes, edges }
}

type CanvasEntry = Pick<
  StudioTemplate,
  | 'id'
  | 'title'
  | 'description'
  | 'ratio'
  | 'cover'
  | 'recommended'
  | 'publishedAt'
> & { steps: Step[] }

const SELLING_POINTS = 'Your product name and selling points'
const PRODUCT_PHOTO = 'A photo of your product on a plain background'

const ENTRIES: CanvasEntry[] = [
  {
    id: 'canvas-ecommerce-main-to-video',
    title: 'Selling points to image to video',
    description:
      'Write the selling points, draw the main image, then animate it.',
    ratio: '1:1',
    cover: ['#fde68a', '#f97316'],
    recommended: 96,
    publishedAt: '2026-11-24',
    steps: [
      {
        kind: 'text',
        title: '商品卖点',
        text: '在这里写下商品名称、材质和三个核心卖点。',
      },
      {
        kind: 'image',
        title: '商品主图',
        text: '根据卖点生成一张纯色背景的商品主图，柔和影棚光，主体居中，边缘清晰。',
      },
      {
        kind: 'video',
        title: '主图动效',
        text: '让商品缓慢旋转半圈，光线在表面流动，镜头轻轻推近。',
      },
    ],
  },
  {
    id: 'canvas-ecommerce-scene-pair',
    title: 'One product, two scenes',
    description: 'Compare an indoor and an outdoor scene for the same product.',
    ratio: '4:3',
    cover: ['#bae6fd', '#0ea5e9'],
    recommended: 84,
    publishedAt: '2026-11-12',
    steps: [
      {
        kind: 'text',
        title: '商品描述',
        text: '描述商品的外观、颜色和使用人群。',
      },
      {
        kind: 'image',
        title: '室内场景',
        text: '把商品放在温暖的居家环境中，原木桌面，晨光，浅景深。',
      },
      {
        kind: 'image',
        title: '户外场景',
        text: '把同一件商品放到户外草地的野餐垫上，阳光明亮，色彩清新。',
      },
    ],
  },
  {
    id: 'canvas-ecommerce-detail-page',
    title: 'Detail page set',
    description:
      'A main image, a detail close-up and a short clip in one flow.',
    ratio: '3:4',
    cover: ['#ddd6fe', '#8b5cf6'],
    recommended: 75,
    publishedAt: '2026-10-30',
    steps: [
      {
        kind: 'text',
        title: '详情页文案',
        text: '写下详情页想突出的材质、工艺和使用场景。',
      },
      {
        kind: 'image',
        title: '首屏主图',
        text: '商品正面展示，浅灰渐变背景，上方留白用于标题。',
      },
      {
        kind: 'image',
        title: '细节特写',
        text: '商品局部微距，侧光突出材质纹理与做工。',
      },
      {
        kind: 'video',
        title: '细节短片',
        text: '镜头沿商品表面缓慢平移，展示纹理与光泽变化。',
      },
    ],
  },
  {
    id: 'canvas-ecommerce-quick-clip',
    title: 'Product image to short clip',
    description: 'Start from one product image and turn it into a clip.',
    ratio: '9:16',
    cover: ['#bbf7d0', '#16a34a'],
    recommended: 67,
    publishedAt: '2026-10-20',
    steps: [
      {
        kind: 'image',
        title: '商品图',
        text: '生成或上传一张竖版商品图，背景简洁，主体完整。',
      },
      {
        kind: 'video',
        title: '展示短片',
        text: '商品在画面中央轻轻浮动，背景有柔和的光斑流动，镜头缓慢拉远。',
      },
    ],
  },
]

export const CANVAS_TEMPLATES: StudioTemplate[] = ENTRIES.map((entry) => ({
  id: entry.id,
  kind: 'canvas',
  category: 'ecommerce',
  title: entry.title,
  description: entry.description,
  prompt: entry.steps.map((step) => `${step.title}：${step.text}`).join('\n'),
  suitedModel: 'gpt-image',
  ratio: entry.ratio,
  resolution: '1k',
  materials: [SELLING_POINTS, PRODUCT_PHOTO],
  cover: entry.cover,
  recommended: entry.recommended,
  publishedAt: entry.publishedAt,
  document: chain(entry.id, entry.ratio, entry.steps),
}))
