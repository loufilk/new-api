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
import type { StudioTemplate } from '../types'

type VideoEntry = Pick<
  StudioTemplate,
  | 'id'
  | 'category'
  | 'title'
  | 'description'
  | 'prompt'
  | 'ratio'
  | 'duration'
  | 'materials'
  | 'cover'
  | 'recommended'
  | 'publishedAt'
>

const PRODUCT_PHOTO = 'A photo of your product on a plain background'
const SELLING_POINTS = 'Your product name and selling points'
const EVENT_COPY = 'The headline, date and place of your event'
const CHARACTER_IMAGE = 'An image of your character'

const ENTRIES: VideoEntry[] = [
  {
    id: 'video-ecommerce-turntable',
    category: 'ecommerce',
    title: 'Product turntable',
    description: 'The product rotates slowly under studio light.',
    prompt:
      '商品在纯色影棚背景中缓慢旋转一周，镜头固定，柔和的轮廓光随转动在表面滑过，突出外形与材质，画面干净，无文字。',
    ratio: '1:1',
    duration: 5,
    materials: [PRODUCT_PHOTO],
    cover: ['#e2e8f0', '#64748b'],
    recommended: 97,
    publishedAt: '2026-11-24',
  },
  {
    id: 'video-ecommerce-unboxing',
    category: 'ecommerce',
    title: 'Unboxing reveal',
    description: 'A box opens and the product rises into view.',
    prompt:
      '俯拍视角，一只手打开桌面上的包装盒，盒内透出柔光，商品缓缓升起并停在画面中央，镜头轻轻推近，背景是整洁的浅色桌面。',
    ratio: '9:16',
    duration: 5,
    materials: [PRODUCT_PHOTO],
    cover: ['#fde68a', '#d97706'],
    recommended: 85,
    publishedAt: '2026-11-13',
  },
  {
    id: 'video-ecommerce-in-use',
    category: 'ecommerce',
    title: 'Product in use',
    description: 'A short everyday moment with the product.',
    prompt:
      '清晨的厨房里，一个人拿起商品自然地使用，阳光从窗边洒入，镜头从侧面缓慢跟拍，最后停在商品特写上，画面温暖真实。',
    ratio: '16:9',
    duration: 10,
    materials: [PRODUCT_PHOTO, SELLING_POINTS],
    cover: ['#fed7aa', '#c2410c'],
    recommended: 72,
    publishedAt: '2026-10-31',
  },
  {
    id: 'video-ecommerce-splash',
    category: 'ecommerce',
    title: 'Fresh splash close-up',
    description: 'Water and light make the product look fresh.',
    prompt:
      '慢动作特写：清澈的水花从两侧泼向商品并在其周围散开，水珠在逆光中闪烁，背景为清爽的浅蓝色，镜头缓慢环绕半圈。',
    ratio: '9:16',
    duration: 5,
    materials: [PRODUCT_PHOTO],
    cover: ['#a5f3fc', '#0891b2'],
    recommended: 64,
    publishedAt: '2026-10-21',
  },
  {
    id: 'video-marketing-brand-opener',
    category: 'marketing',
    title: 'Brand opener',
    description: 'Flowing light gathers into a clean title space.',
    prompt:
      '深色背景中，几道彩色光带从画面四周流向中心并汇聚成一片明亮的光晕，随后光晕扩散，露出干净的留白区域用于放置品牌标志，节奏舒缓有力。',
    ratio: '16:9',
    duration: 5,
    materials: [],
    cover: ['#c7d2fe', '#3730a3'],
    recommended: 94,
    publishedAt: '2026-11-22',
  },
  {
    id: 'video-marketing-sale-countdown',
    category: 'marketing',
    title: 'Sale teaser',
    description: 'Gift boxes and confetti build up excitement.',
    prompt:
      '明亮的橙色场景里，礼盒一个接一个从上方落下并堆叠，彩带与纸屑随之飘落，镜头从近处缓慢拉远，最后画面上方留出空白放置促销信息。',
    ratio: '9:16',
    duration: 5,
    materials: [SELLING_POINTS],
    cover: ['#fdba74', '#ea580c'],
    recommended: 83,
    publishedAt: '2026-11-16',
  },
  {
    id: 'video-marketing-store-tour',
    category: 'marketing',
    title: 'Store walk-through',
    description: 'A smooth glide through a welcoming shop.',
    prompt:
      '镜头从店门口平稳推进，穿过摆放整齐的货架和柔和的暖色灯光，经过正在微笑交谈的店员，最后停在店内最醒目的陈列台前。',
    ratio: '16:9',
    duration: 10,
    materials: [],
    cover: ['#d9f99d', '#4d7c0f'],
    recommended: 70,
    publishedAt: '2026-10-27',
  },
  {
    id: 'video-marketing-event-recap',
    category: 'marketing',
    title: 'Event atmosphere clip',
    description: 'Lights, crowd and stage in one sweeping move.',
    prompt:
      '活动现场，镜头从观众席后方升起并越过人群，舞台灯光随音乐节奏变换颜色，彩色光束扫过全场，最后镜头定格在舞台中央的大屏幕。',
    ratio: '16:9',
    duration: 5,
    materials: [EVENT_COPY],
    cover: ['#f5d0fe', '#a21caf'],
    recommended: 59,
    publishedAt: '2026-10-19',
  },
  {
    id: 'video-drama-emotional-closeup',
    category: 'drama',
    title: 'Emotional close-up',
    description: 'A slow push in on a character holding back tears.',
    prompt:
      '人物面部特写，眼眶逐渐泛红却努力克制，窗外的雨滴在玻璃上滑落并在脸上投下流动的光影，镜头极缓慢地推近，氛围压抑而细腻。',
    ratio: '9:16',
    duration: 5,
    materials: [CHARACTER_IMAGE],
    cover: ['#bfdbfe', '#1d4ed8'],
    recommended: 92,
    publishedAt: '2026-11-20',
  },
  {
    id: 'video-drama-chase',
    category: 'drama',
    title: 'Alley chase',
    description: 'A handheld pursuit through narrow night streets.',
    prompt:
      '夜晚的窄巷里，主角奔跑着转过街角，镜头在身后手持跟拍并轻微晃动，路灯在积水中拉出长长的倒影，远处传来的车灯一闪而过，节奏紧张。',
    ratio: '16:9',
    duration: 5,
    materials: [CHARACTER_IMAGE],
    cover: ['#a5b4fc', '#312e81'],
    recommended: 81,
    publishedAt: '2026-11-09',
  },
  {
    id: 'video-drama-reunion',
    category: 'drama',
    title: 'Station reunion',
    description: 'Two people find each other on a crowded platform.',
    prompt:
      '傍晚的站台，人群来往，两位主角隔着人流看见彼此并停下脚步，镜头围绕二人缓慢旋转，周围的行人渐渐虚化，暖色夕阳洒在他们身上。',
    ratio: '16:9',
    duration: 10,
    materials: [CHARACTER_IMAGE],
    cover: ['#fecdd3', '#be123c'],
    recommended: 69,
    publishedAt: '2026-10-23',
  },
  {
    id: 'video-drama-comic-panel',
    category: 'drama',
    title: 'Comic panel in motion',
    description: 'Brings a still comic panel to life.',
    prompt:
      '让参考图中的漫画画面动起来：角色的头发与衣角被风吹动，眼睛缓慢眨动，背景的云层平移，镜头轻微推近，保持原有的线条与上色风格不变。',
    ratio: '9:16',
    duration: 5,
    materials: [CHARACTER_IMAGE],
    cover: ['#ddd6fe', '#6d28d9'],
    recommended: 62,
    publishedAt: '2026-10-17',
  },
]

export const VIDEO_TEMPLATES: StudioTemplate[] = ENTRIES.map((entry) => ({
  ...entry,
  kind: 'video',
  suitedModel: 'sora',
  resolution: '720p',
}))
